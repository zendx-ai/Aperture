package workspace

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"aperture/internal/persona"
	"aperture/internal/store"
)

const (
	archiveFormat        = "aperture-portable-archive"
	archiveSchema        = "aperture-stream-v1"
	archiveMagic         = "APSTRM01"
	archiveIterations    = 600_000
	archiveChunkSize     = 64 * 1024
	archiveMaxUploadSize = 2 << 30 // 2 GiB
	archiveMaxExtract    = 8 << 30 // 8 GiB
	archiveMaxFiles      = 100_000
)

type ArchiveManifest struct {
	Format             string            `json:"format"`
	Version            int               `json:"version"`
	Schema             string            `json:"schema"`
	CreatedAt          string            `json:"createdAt"`
	Platform           string            `json:"platform"`
	Architecture       string            `json:"architecture"`
	Engine             domain.EngineKind `json:"engine"`
	EngineVersion      *string           `json:"engineVersion,omitempty"`
	IncludesProxy      bool              `json:"includesProxy"`
	IncludesProxyCreds bool              `json:"includesProxyCredentials"`
	IncludesCookies    bool              `json:"includesCookies"`
	KDF                string            `json:"kdf"`
	Iterations         int               `json:"iterations"`
	ChunkBytes         int               `json:"chunkBytes"`
	Exclusions         []string          `json:"exclusions"`
}

type archivePayloadMeta struct {
	PortableEngine   *domain.PortableProfileEngine `json:"portableEngine,omitempty"`
	PersonaDocument  json.RawMessage               `json:"personaDocument,omitempty"`
	Format           string                        `json:"format"`
	Version          int                           `json:"version"`
	Profile          domain.Profile                `json:"profile"`
	Proxy            *domain.Proxy                 `json:"proxy,omitempty"`
	ProxyCredentials *domain.ProxySecret           `json:"proxyCredentials,omitempty"`
	Files            []savedFile                   `json:"files"`
}

type PreparedArchiveExport struct {
	portableEngine   *domain.PortableProfileEngine
	personaDocument  json.RawMessage
	w                *Workspace
	profile          domain.Profile
	profileDir       string
	proxy            *domain.Proxy
	proxyCredentials *domain.ProxySecret
	files            []savedFile
	cookies          []domain.Cookie
	manifest         ArchiveManifest
	passphrase       string
	release          func()
	releaseOnce      sync.Once
}

// Close releases the profile reservation held for this export.
func (p *PreparedArchiveExport) Close() {
	if p == nil {
		return
	}
	p.releaseOnce.Do(func() {
		if p.release != nil {
			p.release()
		}
	})
}

var portableArchiveExclusions = []string{
	"OS keychain entries and Safe Storage keys",
	"Hardware-bound passkeys, device certificates, and TPM/Secure Enclave tokens",
	"Encrypted SQLite cookies requiring the source machine keychain (portable decrypted cookies snapshot included in payload)",
	"Live running tabs, process state, and browser cache locks (Singleton*)",
}

func (w *Workspace) PrepareArchiveExport(ctx context.Context, profileID, passphrase string, includeProxyCreds bool, principal domain.Principal) (*PreparedArchiveExport, error) {
	if includeProxyCreds && principal.Kind != "human" {
		return nil, fail("human_required", "Exporting proxy credentials in a portable archive requires a person.", 403)
	}
	if len(passphrase) < 8 || len(passphrase) > 1024 {
		return nil, fail("validation_error", "Archive passphrase must be 8 to 1024 characters.", 400)
	}

	w.lifecycleMu.Lock()
	profile, err := w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	if profile.Purging {
		w.lifecycleMu.Unlock()
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if err := w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	disposable := profile.Disposable
	trashed := profile.TrashedAt != nil
	w.lifecycleMu.Unlock()

	var cookies []domain.Cookie
	if !disposable && !trashed {
		err = w.withMaintenanceSession(ctx, profileID, principal, func(sid string) error {
			read, e := w.runtime.Cookies(ctx, sid)
			if e != nil {
				return e
			}
			cookies = read
			return nil
		})
		if err != nil && !hasErrorCode(err, "not_implemented") {
			return nil, asError(err)
		}
	}

	// Reserve the profile while hashing and streaming so concurrent mutations cannot skew the archive,
	// and release lifecycleMu before hashing so other workspace operations stay unblocked.
	w.lifecycleMu.Lock()
	profile, err = w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	if profile.Purging {
		w.lifecycleMu.Unlock()
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if err := w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	release := w.reserveProfile(profileID)
	var proxyPtr *domain.Proxy
	var proxyCreds *domain.ProxySecret
	if profile.ProxyID != nil && *profile.ProxyID != "" {
		px, sec, pxErr := w.readProxySecret(*profile.ProxyID)
		if pxErr != nil {
			release()
			w.lifecycleMu.Unlock()
			return nil, pxErr
		}
		proxyPtr = &px
		if includeProxyCreds {
			proxyCreds = &sec
		}
	}
	profileDir := filepath.Join(w.dataDir, "profiles", profile.ID)
	w.lifecycleMu.Unlock()

	files, err := listFiles(profileDir)
	if err != nil {
		release()
		return nil, err
	}
	files = filterPortableArchiveFiles(files)

	var portableEngine *domain.PortableProfileEngine
	if profile.Engine == "chromium" {
		portableEngine, err = w.runtime.DescribePortableProfileEngine(profileDir)
		if err != nil && !errors.Is(err, domain.ErrNotImplemented) {
			release()
			return nil, asError(err)
		}
		if errors.Is(err, domain.ErrNotImplemented) {
			portableEngine = nil
		}
	}
	var personaRaw json.RawMessage
	if profile.Persona != nil && profile.Persona.Ref != nil {
		doc, docErr := persona.NewStore(w.dataDir).Load(profile.Persona.Ref.ID, profile.Persona.Ref.Revision)
		if docErr != nil {
			release()
			return nil, fail("persona_unavailable", "Referenced persona document could not be loaded for archive export.", 409)
		}
		if encoded, mErr := json.Marshal(doc); mErr == nil {
			personaRaw = encoded
		}
	}
	engineVer := w.lastEngineVersion(profile.ID)
	manifest := ArchiveManifest{
		Format:             archiveFormat,
		Version:            1,
		Schema:             archiveSchema,
		CreatedAt:          now(),
		Platform:           runtime.GOOS,
		Architecture:       runtime.GOARCH,
		Engine:             profile.Engine,
		EngineVersion:      engineVer,
		IncludesProxy:      proxyPtr != nil,
		IncludesProxyCreds: proxyCreds != nil,
		IncludesCookies:    len(cookies) > 0,
		KDF:                "pbkdf2-sha256",
		Iterations:         archiveIterations,
		ChunkBytes:         archiveChunkSize,
		Exclusions:         append([]string{}, portableArchiveExclusions...),
	}
	return &PreparedArchiveExport{
		portableEngine:   portableEngine,
		personaDocument:  personaRaw,
		w:                w,
		profile:          profile,
		profileDir:       profileDir,
		proxy:            proxyPtr,
		proxyCredentials: proxyCreds,
		files:            files,
		cookies:          cookies,
		manifest:         manifest,
		passphrase:       passphrase,
		release:          release,
	}, nil
}

func filterPortableArchiveFiles(in []savedFile) []savedFile {
	out := make([]savedFile, 0, len(in))
	for _, f := range in {
		if isExcludedArchiveRelativePath(f.Path) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func isExcludedArchiveRelativePath(rel string) bool {
	base := filepath.Base(filepath.FromSlash(rel))
	return strings.HasPrefix(base, ".aperture-") || strings.HasPrefix(base, "Singleton")
}

// PrepareArchiveWriter prepares and validates an encrypted archive export and returns a streaming writer.
func (w *Workspace) PrepareArchiveWriter(ctx context.Context, profileID, passphrase string, includeProxyCreds bool, principal domain.Principal) (func(io.Writer) error, error) {
	p, err := w.PrepareArchiveExport(ctx, profileID, passphrase, includeProxyCreds, principal)
	if err != nil {
		return nil, err
	}
	return p.WriteArchive, nil
}

// WriteArchive streams the encrypted ZIP directly to dst without holding large payloads in memory.
func (p *PreparedArchiveExport) WriteArchive(dst io.Writer) error {
	defer p.Close()
	zw := zip.NewWriter(dst)

	manifestBytes, err := json.MarshalIndent(p.manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		return err
	}
	mfWriter, err := zw.Create("manifest.json")
	if err != nil {
		_ = zw.Close()
		return err
	}
	if _, err := mfWriter.Write(manifestBytes); err != nil {
		_ = zw.Close()
		return err
	}

	encWriter, err := zw.Create("payload.enc")
	if err != nil {
		_ = zw.Close()
		return err
	}

	pr, pw := io.Pipe()
	tarErrCh := make(chan error, 1)
	go func() {
		tarErrCh <- p.writeInnerTar(pw)
	}()

	encErr := ArchiveStreamEncrypt(p.passphrase, manifestBytes, pr, encWriter)
	if encErr != nil {
		_ = pr.CloseWithError(encErr)
	}
	tarErr := <-tarErrCh
	if encErr != nil {
		_ = zw.Close()
		return encErr
	}
	if tarErr != nil {
		_ = zw.Close()
		return tarErr
	}
	return zw.Close()
}

func (p *PreparedArchiveExport) writeInnerTar(pw *io.PipeWriter) error {
	tw := tar.NewWriter(pw)
	meta := archivePayloadMeta{
		PortableEngine:   p.portableEngine,
		PersonaDocument:  p.personaDocument,
		Format:           archiveFormat,
		Version:          1,
		Profile:          p.profile,
		Proxy:            p.proxy,
		ProxyCredentials: p.proxyCredentials,
		Files:            p.files,
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		_ = pw.CloseWithError(err)
		return err
	}
	if err := writeTarBytes(tw, "meta.json", metaBytes); err != nil {
		_ = pw.CloseWithError(err)
		return err
	}
	if p.cookies != nil {
		cookieBytes, err := json.Marshal(p.cookies)
		if err != nil {
			_ = pw.CloseWithError(err)
			return err
		}
		if err := writeTarBytes(tw, "cookies.json", cookieBytes); err != nil {
			_ = pw.CloseWithError(err)
			return err
		}
	}
	for _, f := range p.files {
		src := filepath.Join(p.profileDir, filepath.FromSlash(f.Path))
		file, err := os.Open(src)
		if err != nil {
			_ = pw.CloseWithError(err)
			return err
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			_ = pw.CloseWithError(err)
			return err
		}
		hdr := &tar.Header{
			Name: "files/" + f.Path,
			Mode: 0600,
			Size: info.Size(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			file.Close()
			_ = pw.CloseWithError(err)
			return err
		}
		n, copyErr := io.Copy(tw, io.LimitReader(file, info.Size()))
		file.Close()
		if copyErr != nil || n != info.Size() {
			if copyErr == nil {
				copyErr = io.ErrUnexpectedEOF
			}
			_ = pw.CloseWithError(copyErr)
			return copyErr
		}
	}
	if err := tw.Close(); err != nil {
		_ = pw.CloseWithError(err)
		return err
	}
	return pw.Close()
}

func writeTarBytes(tw *tar.Writer, name string, data []byte) error {
	hdr := &tar.Header{
		Name: name,
		Mode: 0600,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

// ImportArchiveFile verifies and imports a staged encrypted archive ZIP file on disk.
func (w *Workspace) ImportArchiveFile(ctx context.Context, archivePath, passphrase string, principal domain.Principal) (*domain.Profile, *domain.Proxy, error) {
	ctx, done, callErr := w.beginCall(ctx)
	if callErr != nil {
		return nil, nil, callErr
	}
	defer done()
	if len(passphrase) < 8 || len(passphrase) > 1024 {
		return nil, nil, fail("validation_error", "Archive passphrase must be 8 to 1024 bytes.", 400)
	}
	info, err := os.Lstat(archivePath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, fail("invalid_archive", "Archive file is invalid.", 400)
	}
	if info.Size() > archiveMaxUploadSize {
		return nil, nil, fail("archive_too_large", "Archive exceeds 2 GiB limit.", 413)
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, nil, fail("invalid_archive", "Archive file could not be opened.", 400)
	}
	defer f.Close()

	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return nil, nil, fail("invalid_archive", "Archive is not a valid ZIP file.", 400)
	}

	var manifestEntry, payloadEntry *zip.File
	for _, entry := range zr.File {
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			return nil, nil, fail("unsafe_archive_entry", "Archive ZIP contains a symbolic link.", 400)
		}
		switch entry.Name {
		case "manifest.json":
			if manifestEntry != nil {
				return nil, nil, fail("duplicate_archive_entry", "Archive contains duplicate manifest.json.", 400)
			}
			manifestEntry = entry
		case "payload.enc":
			if payloadEntry != nil {
				return nil, nil, fail("duplicate_archive_entry", "Archive contains duplicate payload.enc.", 400)
			}
			payloadEntry = entry
		}
	}
	if manifestEntry == nil || payloadEntry == nil || !manifestEntry.Mode().IsRegular() || !payloadEntry.Mode().IsRegular() {
		return nil, nil, fail("invalid_archive", "Archive is missing valid manifest.json or payload.enc.", 400)
	}

	mr, err := manifestEntry.Open()
	if err != nil {
		return nil, nil, fail("invalid_archive", "Archive manifest could not be read.", 400)
	}
	manifestRaw, err := io.ReadAll(io.LimitReader(mr, (1<<20)+1))
	mr.Close()
	if err != nil {
		return nil, nil, fail("invalid_archive", "Archive manifest could not be read.", 400)
	}
	var manifest ArchiveManifest
	if len(manifestRaw) > 1<<20 || decodeArchiveMetadata(manifestRaw, &manifest) != nil || manifest.Format != archiveFormat || manifest.Version != 1 || manifest.Schema != archiveSchema || manifest.KDF != "pbkdf2-sha256" || manifest.Iterations != archiveIterations || manifest.ChunkBytes != archiveChunkSize {
		return nil, nil, fail("invalid_archive", "Unsupported archive manifest format.", 400)
	}

	encReader, err := payloadEntry.Open()
	if err != nil {
		return nil, nil, fail("invalid_archive", "Encrypted archive payload could not be opened.", 400)
	}
	defer encReader.Close()

	stageDir := filepath.Join(w.dataDir, "profiles", ".archive-import-"+newID())
	if err := os.MkdirAll(stageDir, 0700); err != nil {
		return nil, nil, err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	pr, pw := io.Pipe()
	decErrCh := make(chan error, 1)
	go func() {
		err := ArchiveStreamDecrypt(passphrase, manifestRaw, encReader, pw)
		_ = pw.CloseWithError(err)
		decErrCh <- err
	}()

	meta, cookies, untarErr := untarArchivePayload(pr, stageDir)
	_ = pr.Close()
	decErr := <-decErrCh
	if untarErr != nil && (decErr == nil || errors.Is(decErr, io.ErrClosedPipe)) {
		return nil, nil, untarErr
	}
	if decErr != nil {
		return nil, nil, decErr
	}
	if untarErr != nil {
		return nil, nil, untarErr
	}
	if meta == nil {
		return nil, nil, fail("invalid_archive", "Archive payload is missing metadata.", 400)
	}

	// Verify extracted files match meta.Files exactly after STREAM authentication succeeds.
	extractedFiles, err := listFiles(stageDir)
	if err != nil || !sameFiles(meta.Files, extractedFiles) {
		return nil, nil, fail("corrupt_archive", "Extracted profile files do not match verified archive manifest.", 400)
	}

	ts := now()
	newProfileID := newID()
	newProfile := meta.Profile
	newProfile.ID = newProfileID
	newProfile.Seed = seed()
	newProfile.Disposable = false
	newProfile.GroupID = nil
	newProfile.TrashedAt = nil
	newProfile.Purging = false
	newProfile.AllowUnattendedWrites = false
	newProfile.StrictProxy = false
	newProfile.CreatedAt = ts
	newProfile.UpdatedAt = ts
	newProfile.LastUsedAt = nil
	if newProfile.IdentitySources != nil {
		src := *newProfile.IdentitySources
		src.ProxyID = ""
		src.Revision = 0
		if src.Locale == "proxy" {
			src.Locale = "manual"
		}
		if src.Timezone == "proxy" {
			src.Timezone = "manual"
		}
		newProfile.IdentitySources = &src
	}
	if strings.TrimSpace(newProfile.Name) == "" {
		newProfile.Name = "Imported profile"
	}
	if !newProfile.Engine.Valid() {
		return nil, nil, fail("engine_unsupported", "Archive declares an unrecognized browser engine and cannot be imported safely.", 400)
	}
	var pendingPersonaDoc *persona.PersonaDocument
	if len(meta.PersonaDocument) > 0 {
		doc, pErr := persona.ParseAndVerify(meta.PersonaDocument)
		if pErr != nil {
			return nil, nil, fail("invalid_archive", "Archive contains an invalid or corrupted persona document.", 400)
		}
		if newProfile.Persona != nil && newProfile.Persona.Ref != nil {
			if newProfile.Persona.Ref.Digest != "" && doc.Digest != newProfile.Persona.Ref.Digest {
				return nil, nil, fail("invalid_archive", "Archive persona document digest does not match profile reference.", 400)
			}
			pendingPersonaDoc = doc
		}
	}
	if canonicalTZ, tzErr := domain.CanonicalTimezone(newProfile.Timezone); tzErr == nil {
		newProfile.Timezone = canonicalTZ
	} else {
		newProfile.Timezone = "UTC"
	}
	var newProxy *domain.Proxy
	var sealedProxy string
	if meta.Proxy != nil {
		px := *meta.Proxy
		px.ID = newID()
		px.Revision = 1
		px.Legacy = false
		px.LastCheck = nil
		px.AcceptedProxyCountry = nil
		px.CreatedAt = ts
		px.UpdatedAt = ts
		ep, parseErr := domain.ParseProxyServer(px.String())
		if parseErr != nil {
			return nil, nil, asCodedWorkspaceError(parseErr, "invalid_proxy", 400)
		}
		px.ProxyEndpoint = ep
		cleanName, cleanTags, metaErr := validateProxyMetadata(px.Name, px.Tags)
		if metaErr != nil {
			return nil, nil, metaErr
		}
		px.Name = cleanName
		px.Tags = cleanTags
		var user, pass, changeURL string
		if meta.ProxyCredentials != nil {
			user = meta.ProxyCredentials.Username
			pass = meta.ProxyCredentials.Password
			if meta.ProxyCredentials.ChangeIPURL != "" {
				validatedURL, urlErr := validateChangeIPURL(meta.ProxyCredentials.ChangeIPURL)
				if urlErr != nil {
					return nil, nil, urlErr
				}
				changeURL = validatedURL
			}
		}
		if credErr := validateProxyCredentialPair(ep.Scheme, user, pass); credErr != nil {
			return nil, nil, credErr
		}
		if err := newProfile.Engine.AcceptsProxy(ep.Scheme, user != "" || pass != ""); err != nil {
			return nil, nil, asCodedWorkspaceError(err, "proxy_unsupported", 400)
		}
		sec := domain.ProxySecret{
			V:           2,
			Username:    user,
			Password:    pass,
			ChangeIPURL: changeURL,
			DupKey:      w.dupKeyFor(px.ProxyEndpoint, user),
		}
		px.HasUsername = sec.Username != ""
		px.HasPassword = sec.Password != ""
		px.ChangeIPURLSet = sec.ChangeIPURL != ""
		sealedProxy, err = w.sealWithAD(sec, "proxy:"+px.ID)
		if err != nil {
			return nil, nil, err
		}
		newProxy = &px
		newProfile.ProxyID = &px.ID
	} else {
		newProfile.ProxyID = nil
	}
	if err := validateProfile(newProfile); err != nil {
		return nil, nil, err
	}

	if meta.PortableEngine != nil && (meta.Profile.Engine != "chromium" || manifest.Engine != "chromium") {
		return nil, nil, fail("engine_policy_invalid", "Portable regular Chrome metadata does not match the archived engine.", 400)
	}
	if newProfile.Engine == "chromium" {
		if err := w.runtime.PreparePortableProfileEngine(ctx, stageDir, meta.PortableEngine); err != nil {
			if errors.Is(err, domain.ErrNotImplemented) {
				if meta.PortableEngine != nil {
					return nil, nil, fail("engine_policy_unsupported", "This runtime cannot admit portable engine compatibility.", 409)
				}
			} else if asError(err).Code == "legacy_engine_review_required" {
				return nil, nil, fail("legacy_engine_review_required", "This archive lacks verified Chrome compatibility. Review the original source profile and export it again. Without the source profile this archive cannot be restored automatically.", 409)
			} else {
				return nil, nil, asError(err)
			}
		}
	}

	var savedPersonaID string
	var savedPersonaRev int
	if pendingPersonaDoc != nil {
		pStore := persona.NewStore(w.dataDir)
		doc := *pendingPersonaDoc
		reuseExisting := false
		if existingDoc, loadErr := pStore.Load(doc.ID, max(1, doc.Revision)); loadErr == nil {
			if existingDoc.Digest == doc.Digest {
				doc = *existingDoc
				reuseExisting = true
			} else {
				doc.ID = newID()
				doc.Revision = 1
				doc.Digest = ""
			}
		}
		if !reuseExisting {
			savedDoc, sErr := pStore.Save(doc)
			if sErr != nil {
				return nil, nil, sErr
			}
			doc = savedDoc
			savedPersonaID = savedDoc.ID
			savedPersonaRev = savedDoc.Revision
		}
		ref := *newProfile.Persona.Ref
		ref.ID = doc.ID
		ref.Revision = doc.Revision
		ref.Digest = doc.Digest
		pol := *newProfile.Persona
		pol.Ref = &ref
		newProfile.Persona = &pol
	}

	finalDir := filepath.Join(w.dataDir, "profiles", newProfile.ID)
	w.lifecycleMu.Lock()
	release := w.reserveProfile(newProfile.ID)
	w.lifecycleMu.Unlock()
	defer release()

	// A crash after the rename must leave a recoverable owner even when the
	// archive has no cookies and will never need a maintenance browser.
	record := archiveImportCleanup{ProfileID: newProfile.ID, PersonaDocID: savedPersonaID, PersonaDocRev: savedPersonaRev}
	if err := w.store.Set("archive-import", newProfile.ID, record, nil); err != nil {
		if savedPersonaID != "" {
			_ = persona.NewStore(w.dataDir).RemoveRevision(savedPersonaID, savedPersonaRev)
		}
		return nil, nil, err
	}
	published := false
	defer func() {
		if published {
			return
		}
		var pending archiveImportCleanup
		found, e := w.store.Get("archive-import", newProfile.ID, &pending)
		if e == nil && found && pending.SessionID == "" {
			if err := w.discardArchiveImport(pending); err != nil {
				log.Print("archive cleanup deferred until restart")
			}
		}
	}()
	if err := os.Rename(stageDir, finalDir); err != nil {
		return nil, nil, err
	}
	cleanupStage = false
	if len(cookies) > 0 {
		if err := w.applyArchiveCookiesToDir(ctx, newProfile, finalDir, cookies); err != nil {
			return nil, nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	w.lifecycleMu.Lock()
	err = w.store.Transaction(func(tx *store.Tx) error {
		if newProxy != nil {
			if e := tx.Set("proxy", newProxy.ID, *newProxy, &sealedProxy); e != nil {
				return e
			}
		}
		if err := tx.Set("profile", newProfile.ID, newProfile, new("")); err != nil {
			return err
		}
		return tx.Remove("archive-import", newProfile.ID)
	})
	w.lifecycleMu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	published = true
	if w.events != nil {
		w.events.Publish("state", map[string]any{"command": "profile.importArchive", "profileId": newProfile.ID})
	}
	return &newProfile, newProxy, nil
}

// A nonempty SessionID means cleanup has not been confirmed. The session
// counts against the same capacity limit as normal launches.
type archiveImportCleanup struct {
	ProfileID     string `json:"profileId"`
	SessionID     string `json:"sessionId,omitempty"`
	PersonaDocID  string `json:"personaDocId,omitempty"`
	PersonaDocRev int    `json:"personaDocRev,omitempty"`
}

func (w *Workspace) finishArchiveSession(ctx context.Context, record archiveImportCleanup) error {
	s, err := w.session(record.SessionID)
	if err != nil {
		return err
	}
	if s.Purpose != domain.LaunchMaintenance || s.ProfileID != record.ProfileID || !managedFileID.MatchString(record.ProfileID) {
		return errors.New("archive maintenance reservation mismatch")
	}
	_, stopErr := w.runtime.Stop(ctx, s.ID)
	if err := w.runtime.ConfirmProfileProcessesAbsent(ctx, filepath.Join(w.dataDir, "profiles", s.ProfileID)); err != nil {
		stopErr = err
	}
	if stopErr != nil {
		s.Status = "crashed"
		s.CleanupPending = true
		s.StoppedAt = nil
		s.AttentionReason = new("Portable archive cleanup is incomplete. Restart the workspace to retry cleanup.")
		if err := w.saveSession(s, nil); err != nil {
			return err
		}
		return fail("browser_stop_failed", "Portable archive browser cleanup is incomplete. The import was not published. Restart the workspace to retry cleanup.", 502)
	}
	record.SessionID = ""
	return w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.RemoveSession(s.ID); err != nil {
			return err
		}
		return tx.Set("archive-import", record.ProfileID, record, nil)
	})
}

// Only unpublished directories with proven browser shutdown can be removed.
func (w *Workspace) discardArchiveImport(record archiveImportCleanup) error {
	if record.SessionID != "" || !managedFileID.MatchString(record.ProfileID) {
		return errors.New("invalid archive cleanup reservation")
	}
	var existing domain.Profile
	if found, err := w.store.Get("profile", record.ProfileID, &existing); err != nil {
		return err
	} else if found {
		return errors.New("cannot remove an existing profile during archive cleanup")
	}
	if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", record.ProfileID)); err != nil {
		return err
	}
	if record.PersonaDocID != "" && record.PersonaDocRev > 0 {
		if err := persona.NewStore(w.dataDir).RemoveRevision(record.PersonaDocID, record.PersonaDocRev); err != nil {
			return err
		}
	}
	return w.store.Remove("archive-import", record.ProfileID)
}

func (w *Workspace) recoverArchiveImports(ctx context.Context) error {
	var records []archiveImportCleanup
	if err := w.store.List("archive-import", &records); err != nil {
		return err
	}
	for _, record := range records {
		if record.SessionID != "" {
			cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := w.finishArchiveSession(cleanupCtx, record)
			cancel()
			if err != nil {
				log.Print("archive browser cleanup is still pending")
				continue
			}
			record.SessionID = ""
		}
		if err := w.discardArchiveImport(record); err != nil {
			log.Print("archive directory cleanup is still pending")
		}
	}
	return nil
}

func (w *Workspace) applyArchiveCookiesToDir(ctx context.Context, profile domain.Profile, dir string, cookies []domain.Cookie) (resultErr error) {
	w.lifecycleMu.Lock()
	settings, err := w.settings()
	if err != nil {
		w.lifecycleMu.Unlock()
		return err
	}
	if _, err := w.sessionsForAdmission(settings); err != nil {
		w.lifecycleMu.Unlock()
		if hasErrorCode(err, "capacity_exceeded") {
			return fail("capacity_exceeded", "All browser slots are in use. Stop a session before importing portable archive cookies.", 409)
		}
		return err
	}
	sid := newID()
	if err := w.reserveLaunch(sid); err != nil {
		w.lifecycleMu.Unlock()
		return asError(err)
	}
	record := archiveImportCleanup{ProfileID: profile.ID, SessionID: sid}
	display := maintenanceDisplayFor(profile.Engine)
	session := domain.Session{ID: sid, ProfileID: profile.ID, Engine: profile.Engine, Status: "starting", Control: "maintenance", Purpose: domain.LaunchMaintenance, Display: display, StartedAt: now(), Generation: 1, Pages: []domain.PageInfo{}}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.SaveSession(sid, profile.ID, session.Status, session, new("")); err != nil {
			return err
		}
		return tx.Set("archive-import", profile.ID, record, nil)
	})
	w.lifecycleMu.Unlock()
	if err != nil {
		return err
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := w.finishArchiveSession(stopCtx, record); err != nil {
			resultErr = err
		}
	}()
	profile.StartURL = "about:blank"
	if _, err := w.runtime.Launch(ctx, domain.RuntimeLaunch{
		SessionID: sid, Profile: profile, DataDir: dir,
		ArtifactDir: filepath.Join(w.dataDir, "artifacts"), UploadDir: filepath.Join(w.dataDir, "uploads"),
		Display: display, Purpose: domain.LaunchMaintenance,
	}); err != nil {
		return asError(err)
	}
	if err := w.runtime.ClearCookies(ctx, sid); err != nil {
		return asError(err)
	}
	outcomes, err := w.runtime.SetCookies(ctx, sid, cookies)
	if err != nil {
		return asError(err)
	}
	if len(outcomes) != len(cookies) {
		return fail("cookie_rejected", "Some portable cookies could not be verified.", 400)
	}
	for _, it := range outcomes {
		if it.Status != "applied" && it.Status != "succeeded" {
			return fail("cookie_rejected", "A portable cookie could not be imported.", 400)
		}
	}
	return nil
}

func (w *Workspace) sweepPendingArchiveStages() {
	for _, dir := range []string{
		filepath.Join(w.dataDir, "profiles"),
		filepath.Join(w.dataDir, "uploads"),
	} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".archive-import-") {
				if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
					log.Printf("archive staging cleanup %s: %s", entry.Name(), domain.RedactText(err.Error()))
				}
			}
		}
	}
}

func untarArchivePayload(r io.Reader, dstDir string) (*archivePayloadMeta, []domain.Cookie, error) {
	tr := tar.NewReader(r)
	var meta *archivePayloadMeta
	var cookies []domain.Cookie
	seen := make(map[string]bool)
	var fileCount int
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fail("invalid_archive", "Encrypted archive tar stream is malformed.", 400)
		}
		fileCount++
		if fileCount > archiveMaxFiles {
			return nil, nil, fail("archive_limit_exceeded", "Archive exceeds maximum file count limit.", 400)
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink || (hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir) {
			return nil, nil, fail("unsafe_archive_entry", "Archive contains unsupported symlink or special file entry.", 400)
		}
		cleanName := strings.TrimPrefix(hdr.Name, "./")
		if seen[cleanName] {
			return nil, nil, fail("duplicate_archive_entry", "Archive contains duplicate entry "+cleanName+".", 400)
		}
		seen[cleanName] = true
		if hdr.Size < 0 || totalBytes+hdr.Size > archiveMaxExtract {
			return nil, nil, fail("archive_limit_exceeded", "Archive extracted size exceeds 8 GiB limit.", 400)
		}
		totalBytes += hdr.Size

		switch cleanName {
		case "meta.json":
			raw, err := io.ReadAll(io.LimitReader(tr, (16<<20)+1))
			if err != nil || int64(len(raw)) > 16<<20 {
				return nil, nil, fail("invalid_archive", "Archive metadata could not be read.", 400)
			}
			var m archivePayloadMeta
			if err := decodeArchiveMetadata(raw, &m); err != nil {
				return nil, nil, fail("invalid_archive", "Archive metadata is invalid.", 400)
			}
			meta = &m
		case "cookies.json":
			raw, err := io.ReadAll(io.LimitReader(tr, maxCookieFileBytes+1))
			if err != nil || int64(len(raw)) > maxCookieFileBytes {
				return nil, nil, fail("invalid_archive", "Archive cookies could not be read.", 400)
			}
			if err := json.Unmarshal(raw, &cookies); err != nil {
				return nil, nil, fail("invalid_archive", "Archive cookies JSON is invalid.", 400)
			}
		default:
			if !strings.HasPrefix(cleanName, "files/") {
				return nil, nil, fail("unsafe_archive_entry", "Archive contains unexpected entry path.", 400)
			}
			rel := strings.TrimPrefix(cleanName, "files/")
			if !safeRelative(rel) || isExcludedArchiveRelativePath(rel) {
				return nil, nil, fail("unsafe_archive_entry", "Archive contains unsafe or host-restricted entry path.", 400)
			}
			targetPath := filepath.Join(dstDir, filepath.FromSlash(rel))
			if hdr.Typeflag == tar.TypeDir {
				if err := os.MkdirAll(targetPath, 0700); err != nil {
					return nil, nil, err
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0700); err != nil {
				return nil, nil, err
			}
			out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return nil, nil, err
			}
			n, err := io.Copy(out, io.LimitReader(tr, hdr.Size))
			closeErr := out.Close()
			if err != nil || closeErr != nil || n != hdr.Size {
				return nil, nil, fail("invalid_archive", "Archive file extraction failed.", 400)
			}
		}
	}
	return meta, cookies, nil
}

// ArchiveStreamEncrypt encrypts src in 64 KiB STREAM AES-256-GCM chunks using
// PBKDF2-SHA256 (600,000 iterations) and authenticates manifest hash, chunk order, and completeness.
func ArchiveStreamEncrypt(passphrase string, manifestRaw []byte, src io.Reader, dst io.Writer) error {
	manifestSum := sha256.Sum256(manifestRaw)
	salt := make([]byte, 16)
	noncePrefix := make([]byte, 7)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	if _, err := rand.Read(noncePrefix); err != nil {
		return err
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, archiveIterations, 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	var header [len(archiveMagic) + 16 + 7]byte
	copy(header[:len(archiveMagic)], archiveMagic)
	copy(header[len(archiveMagic):len(archiveMagic)+16], salt)
	copy(header[len(archiveMagic)+16:], noncePrefix)
	if _, err := dst.Write(header[:]); err != nil {
		return err
	}

	br := bufio.NewReaderSize(src, archiveChunkSize)
	buf := make([]byte, archiveChunkSize)
	var chunkIdx uint32
	for {
		n, readErr := io.ReadFull(br, buf)
		isFinal := readErr == io.EOF || readErr == io.ErrUnexpectedEOF
		if readErr != nil && !isFinal {
			return readErr
		}
		// Check whether EOF happens immediately after a full chunk without allocating an extra frame when EOF wasn't reached yet.
		if !isFinal {
			if _, peekErr := br.Peek(1); peekErr == io.EOF {
				isFinal = true
			} else if peekErr != nil {
				return peekErr
			}
		}

		lastFlag := byte(0)
		if isFinal {
			lastFlag = 1
		}
		var nonce [12]byte
		copy(nonce[:7], noncePrefix)
		binary.BigEndian.PutUint32(nonce[7:11], chunkIdx)
		nonce[11] = lastFlag

		var ad [len(archiveMagic) + 5 + sha256.Size]byte
		copy(ad[:len(archiveMagic)], archiveMagic)
		binary.BigEndian.PutUint32(ad[len(archiveMagic):len(archiveMagic)+4], chunkIdx)
		ad[len(archiveMagic)+4] = lastFlag
		copy(ad[len(archiveMagic)+5:], manifestSum[:])

		sealed := gcm.Seal(nil, nonce[:], buf[:n], ad[:])
		var frameHdr [5]byte
		frameHdr[0] = lastFlag
		binary.BigEndian.PutUint32(frameHdr[1:5], uint32(len(sealed)))
		if _, err := dst.Write(frameHdr[:]); err != nil {
			return err
		}
		if _, err := dst.Write(sealed); err != nil {
			return err
		}
		if isFinal {
			return nil
		}
		if chunkIdx == ^uint32(0) {
			return errors.New("archive exceeds maximum STREAM chunk index")
		}
		chunkIdx++
	}
}

// ArchiveStreamDecrypt decrypts a STREAM-encrypted archive payload, rejecting
// wrong passphrases, manifest tampering, chunk reordering, truncation, and trailing garbage.
func ArchiveStreamDecrypt(passphrase string, manifestRaw []byte, src io.Reader, dst io.Writer) error {
	manifestSum := sha256.Sum256(manifestRaw)
	var header [len(archiveMagic) + 16 + 7]byte
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return fail("invalid_archive", "Encrypted archive header is truncated.", 400)
	}
	if string(header[:len(archiveMagic)]) != archiveMagic {
		return fail("invalid_archive", "Unsupported encrypted archive format.", 400)
	}
	salt := header[len(archiveMagic) : len(archiveMagic)+16]
	noncePrefix := header[len(archiveMagic)+16:]

	key, err := pbkdf2.Key(sha256.New, passphrase, salt, archiveIterations, 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}

	var chunkIdx uint32
	cipherBuf := make([]byte, archiveChunkSize+gcm.Overhead())
	plainBuf := make([]byte, 0, archiveChunkSize)
	for {
		var frameHdr [5]byte
		if _, err := io.ReadFull(src, frameHdr[:]); err != nil {
			return fail("corrupt_archive", "Encrypted archive payload is truncated or incomplete.", 400)
		}
		lastFlag := frameHdr[0]
		if lastFlag != 0 && lastFlag != 1 {
			return fail("corrupt_archive", "Encrypted archive chunk marker is invalid.", 400)
		}
		cipherLen := binary.BigEndian.Uint32(frameHdr[1:5])
		if cipherLen < uint32(gcm.Overhead()) || cipherLen > uint32(archiveChunkSize+gcm.Overhead()) {
			return fail("corrupt_archive", "Encrypted archive chunk length is out of bounds.", 400)
		}
		if _, err := io.ReadFull(src, cipherBuf[:cipherLen]); err != nil {
			return fail("corrupt_archive", "Encrypted archive chunk is truncated.", 400)
		}

		var nonce [12]byte
		copy(nonce[:7], noncePrefix)
		binary.BigEndian.PutUint32(nonce[7:11], chunkIdx)
		nonce[11] = lastFlag

		var ad [len(archiveMagic) + 5 + sha256.Size]byte
		copy(ad[:len(archiveMagic)], archiveMagic)
		binary.BigEndian.PutUint32(ad[len(archiveMagic):len(archiveMagic)+4], chunkIdx)
		ad[len(archiveMagic)+4] = lastFlag
		copy(ad[len(archiveMagic)+5:], manifestSum[:])

		plain, openErr := gcm.Open(plainBuf[:0], nonce[:], cipherBuf[:cipherLen], ad[:])
		if openErr != nil {
			return fail("invalid_passphrase", "Archive decryption failed: wrong passphrase or tampered chunk.", 400)
		}
		if len(plain) > 0 {
			if _, wErr := dst.Write(plain); wErr != nil {
				return wErr
			}
		}
		if lastFlag == 1 {
			var extra [1]byte
			if n, err := src.Read(extra[:]); n > 0 || (err != nil && err != io.EOF) {
				return fail("corrupt_archive", "Encrypted archive contains unexpected trailing data.", 400)
			}
			return nil
		}
		if chunkIdx == ^uint32(0) {
			return fail("corrupt_archive", "Archive exceeds chunk limit.", 400)
		}
		chunkIdx++
	}
}

func (w *Workspace) lastEngineVersion(profileID string) *string {
	sessions, err := w.sessions()
	if err != nil {
		return nil
	}
	var latest string
	var latestAt string
	for _, s := range sessions {
		if s.ProfileID == profileID && s.EngineVersion != "" && s.StartedAt >= latestAt {
			latest = s.EngineVersion
			latestAt = s.StartedAt
		}
	}
	if latest == "" {
		return nil
	}
	return &latest
}

// Apply the same canonical key and duplicate checks as other configuration
// imports. Typed decoding alone would accept aliases or take the last value.
func decodeArchiveMetadata(raw []byte, out any) error {
	if err := domain.CheckConfigFields(raw, out); err != nil {
		return err
	}
	return domain.DecodeStrict(bytes.NewReader(raw), out)
}
