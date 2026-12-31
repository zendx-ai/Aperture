package workspace

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
	"aperture/internal/store"
)

const (
	maxManagedExtBytes = 32 << 20
	maxManagedExtFiles = 2000
)

type extManifest struct {
	Name                   string          `json:"name"`
	Version                string          `json:"version"`
	ManifestVersion        int             `json:"manifest_version"`
	WebAccessibleResources json.RawMessage `json:"web_accessible_resources"`
}

type managedExtMeta struct {
	domain.ManagedExtension
}

func managedExtensionsRoot(dataDir string) string {
	return filepath.Join(dataDir, "extensions")
}

func managedExtensionDir(dataDir, id, version string) string {
	return filepath.Join(managedExtensionsRoot(dataDir), id, version)
}

func managedExtensionMetaPath(dataDir, id, version string) string {
	return filepath.Join(managedExtensionsRoot(dataDir), id, version+".meta.json")
}

func (w *Workspace) extensionUsageCounts() map[string]int {
	counts := map[string]int{}
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return counts
	}
	for _, p := range profiles {
		if p.Purging {
			continue
		}
		for _, pin := range p.ExtensionPins {
			counts[pin.ID+"@"+pin.Version]++
		}
	}
	return counts
}

func (w *Workspace) listManagedExtensions() ([]domain.ManagedExtension, error) {
	root := managedExtensionsRoot(w.dataDir)
	idEntries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []domain.ManagedExtension{}, nil
		}
		return nil, err
	}
	usage := w.extensionUsageCounts()
	out := []domain.ManagedExtension{}
	for _, idEntry := range idEntries {
		if !idEntry.IsDir() || domain.ValidateExtensionID(idEntry.Name()) != nil {
			continue
		}
		verEntries, err := os.ReadDir(filepath.Join(root, idEntry.Name()))
		if err != nil {
			continue
		}
		for _, ve := range verEntries {
			if ve.IsDir() || !strings.HasSuffix(ve.Name(), ".meta.json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, idEntry.Name(), ve.Name()))
			if err != nil {
				continue
			}
			var meta managedExtMeta
			if json.Unmarshal(raw, &meta) != nil {
				continue
			}
			meta.ProfileCount = usage[meta.ID+"@"+meta.Version]
			out = append(out, meta.ManagedExtension)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Version < out[j].Version
	})
	return out, nil
}

func inspectWAR(raw json.RawMessage) ([]string, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false
	}
	// MV2: ["img.png", "script.js"]
	var mv2 []string
	if json.Unmarshal(raw, &mv2) == nil {
		clean := []string{}
		for _, r := range mv2 {
			if strings.TrimSpace(r) != "" {
				clean = append(clean, strings.TrimSpace(r))
			}
		}
		return clean, len(clean) > 0
	}
	// MV3: [{ "resources": [...], "matches": [...] }]
	var mv3 []struct {
		Resources []string `json:"resources"`
		Matches   []string `json:"matches"`
	}
	if json.Unmarshal(raw, &mv3) == nil {
		clean := []string{}
		broad := false
		for _, entry := range mv3 {
			if len(entry.Resources) == 0 {
				continue
			}
			for _, m := range entry.Matches {
				if m == "<all_urls>" || m == "*://*/*" || m == "https://*/*" || m == "http://*/*" || strings.Contains(m, "*") {
					broad = true
				}
			}
			clean = append(clean, entry.Resources...)
		}
		return clean, broad || len(clean) > 0
	}
	return nil, false
}

func deriveExtensionID(rawID, fallbackName string) string {
	candidate := strings.ToLower(strings.TrimSpace(rawID))
	if candidate == "" {
		var b strings.Builder
		for _, r := range strings.ToLower(strings.TrimSpace(fallbackName)) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				b.WriteRune(r)
			} else if r == ' ' && b.Len() > 0 {
				b.WriteByte('-')
			}
		}
		candidate = strings.Trim(b.String(), ".-_")
		for strings.Contains(candidate, "..") {
			candidate = strings.ReplaceAll(candidate, "..", ".")
		}
		if len(candidate) > 48 {
			candidate = candidate[:48]
		}
		if len(candidate) < 2 {
			candidate = "ext-" + newID()[:8]
		}
	}
	return candidate
}

func hashExtensionDir(dir string) (string, error) {
	type fileRec struct {
		path   string
		size   int64
		sha256 string
	}
	var records []fileRec
	var totalBytes int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("extension contains a symlink")
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return errors.New("extension contains a special file")
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !safeRelative(rel) {
			return errors.New("extension contains an unsafe relative path")
		}
		if len(records) >= maxManagedExtFiles {
			return errors.New("extension exceeds maximum file count")
		}
		totalBytes += info.Size()
		if totalBytes > maxManagedExtBytes {
			return errors.New("extension exceeds 32 MiB limit")
		}
		digest, err := hashFile(path)
		if err != nil {
			return err
		}
		records = append(records, fileRec{path: rel, size: info.Size(), sha256: digest})
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", errors.New("extension directory is empty")
	}
	sort.Slice(records, func(i, j int) bool { return records[i].path < records[j].path })
	h := sha256.New()
	for _, r := range records {
		fmt.Fprintf(h, "%s\t%d\t%s\n", r.path, r.size, r.sha256)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyExtensionTree(src, dst string) error {
	var totalBytes int64
	var fileCount int
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == src {
			return privatefs.EnsureDir(dst)
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("extension source contains a symlink")
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !safeRelative(rel) {
			return errors.New("extension source contains an unsafe path")
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if info.IsDir() {
			return privatefs.EnsureDir(target)
		}
		if !info.Mode().IsRegular() {
			return errors.New("extension source contains a special file")
		}
		fileCount++
		totalBytes += info.Size()
		if fileCount > maxManagedExtFiles || totalBytes > maxManagedExtBytes {
			return errors.New("extension exceeds size or file count limit")
		}
		if err := privatefs.EnsureDir(filepath.Dir(target)); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(in, maxManagedExtBytes+1)); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

func extractZipOrCRX(archivePath, dst string) (string, error) {
	raw, err := os.ReadFile(archivePath)
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > maxManagedExtBytes {
		return "", errors.New("extension archive exceeds 32 MiB")
	}
	source := "zip"
	offset := 0
	if bytes.HasPrefix(raw, []byte("Cr24")) {
		source = "crx"
		offset = bytes.Index(raw, []byte{'P', 'K', 0x03, 0x04})
		if offset < 0 {
			return "", errors.New("CRX archive does not contain an embedded zip payload")
		}
	}
	zr, err := zip.NewReader(bytes.NewReader(raw[offset:]), int64(len(raw)-offset))
	if err != nil {
		return "", fmt.Errorf("invalid extension archive: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > maxManagedExtFiles {
		return "", errors.New("extension archive has invalid file count")
	}
	var totalBytes int64
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if strings.HasSuffix(name, "/") {
			dirName := strings.TrimSuffix(name, "/")
			if dirName != "" && !safeRelative(dirName) {
				return "", errors.New("extension archive contains an unsafe directory path")
			}
			continue
		}
		if !safeRelative(name) {
			return "", errors.New("extension archive contains an unsafe file path")
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("extension archive contains a symlink")
		}
		totalBytes += int64(f.UncompressedSize64)
		if totalBytes > maxManagedExtBytes {
			return "", errors.New("extension archive exceeds 32 MiB uncompressed")
		}
		target := filepath.Join(dst, filepath.FromSlash(name))
		if err := privatefs.EnsureDir(filepath.Dir(target)); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			_ = rc.Close()
			return "", err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, maxManagedExtBytes+1))
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			return "", errors.Join(copyErr, closeErr)
		}
		if written > maxManagedExtBytes {
			return "", errors.New("extension file exceeds 32 MiB")
		}
	}
	return source, nil
}

func (w *Workspace) importManagedExtension(c domain.Command, p domain.Principal) (*domain.ManagedExtension, error) {
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.ManagedExtension, err
	}
	var in struct {
		Path string `json:"path"`
		ID   string `json:"id,omitempty"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, fail("validation_error", "Provide path (and optional id) to import a managed extension.", 400)
	}
	srcPath := strings.TrimSpace(in.Path)
	if srcPath == "" {
		return nil, fail("validation_error", "Extension source path is required.", 400)
	}
	absPath, err := filepath.Abs(srcPath)
	if err != nil {
		return nil, fail("validation_error", "Invalid extension path.", 400)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, fail("validation_error", "Extension path could not be accessed.", 400)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fail("validation_error", "Extension source cannot be a symlink.", 400)
	}

	root := managedExtensionsRoot(w.dataDir)
	if err := privatefs.EnsureDir(root); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(root, ".import-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	source := "unpacked"
	if info.IsDir() {
		if err := copyExtensionTree(absPath, stage); err != nil {
			return nil, fail("validation_error", err.Error(), 400)
		}
	} else if info.Mode().IsRegular() {
		lower := strings.ToLower(absPath)
		if !strings.HasSuffix(lower, ".zip") && !strings.HasSuffix(lower, ".crx") {
			return nil, fail("validation_error", "Extension file must be a directory, .zip, or .crx archive.", 400)
		}
		source, err = extractZipOrCRX(absPath, stage)
		if err != nil {
			return nil, fail("validation_error", err.Error(), 400)
		}
	} else {
		return nil, fail("validation_error", "Extension path must be a directory or archive file.", 400)
	}

	manifestBytes, err := readRegularBounded(filepath.Join(stage, "manifest.json"), maxManifestBytes)
	if err != nil {
		return nil, fail("validation_error", "Extension must contain a valid top-level manifest.json.", 400)
	}
	var mf extManifest
	if json.Unmarshal(manifestBytes, &mf) != nil {
		return nil, fail("validation_error", "manifest.json is invalid JSON.", 400)
	}
	if mf.ManifestVersion != 2 && mf.ManifestVersion != 3 {
		return nil, fail("validation_error", "manifest_version must be 2 or 3.", 400)
	}
	version := strings.TrimSpace(mf.Version)
	if err := domain.ValidateExtensionVersion(version); err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	extID := deriveExtensionID(in.ID, mf.Name)
	if err := domain.ValidateExtensionID(extID); err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	digest, err := hashExtensionDir(stage)
	if err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	warResources, warWarning := inspectWAR(mf.WebAccessibleResources)

	idDir := filepath.Join(root, extID)
	if err := privatefs.EnsureDir(idDir); err != nil {
		return nil, err
	}
	dst := managedExtensionDir(w.dataDir, extID, version)
	if existingMeta, err := os.ReadFile(managedExtensionMetaPath(w.dataDir, extID, version)); err == nil {
		var prev managedExtMeta
		if json.Unmarshal(existingMeta, &prev) == nil && prev.SHA256 == digest {
			prev.ProfileCount = w.extensionUsageCounts()[extID+"@"+version]
			if c.RequestID != "" {
				if err := w.store.Transaction(func(tx *store.Tx) error {
					return w.saveTaskRequestLocked(tx, c, p, taskRequest{ManagedExtension: &prev.ManagedExtension})
				}); err != nil {
					return nil, err
				}
			}
			return &prev.ManagedExtension, nil
		}
		return nil, fail("extension_exists", "An extension with this id and version already exists with different contents.", 409)
	}
	if _, err := os.Lstat(dst); err == nil {
		return nil, fail("extension_exists", "An extension directory with this id and version already exists.", 409)
	}
	if err := os.Rename(stage, dst); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(mf.Name)
	if name == "" {
		name = extID
	}
	ext := domain.ManagedExtension{
		ID:              extID,
		Version:         version,
		Name:            name,
		SHA256:          digest,
		Source:          source,
		WARResources:    warResources,
		WARWarning:      warWarning,
		ManifestVersion: mf.ManifestVersion,
		CreatedAt:       now(),
		ProfileCount:    w.extensionUsageCounts()[extID+"@"+version],
	}
	metaBytes, err := json.MarshalIndent(managedExtMeta{ManagedExtension: ext}, "", "  ")
	if err != nil {
		_ = os.RemoveAll(dst)
		return nil, err
	}
	if err := privatefs.WriteFile(managedExtensionMetaPath(w.dataDir, extID, version), metaBytes); err != nil {
		_ = os.RemoveAll(dst)
		return nil, err
	}
	if c.RequestID != "" {
		if err := w.store.Transaction(func(tx *store.Tx) error {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{ManagedExtension: &ext})
		}); err != nil {
			_ = os.RemoveAll(dst)
			_ = os.Remove(managedExtensionMetaPath(w.dataDir, extID, version))
			return nil, err
		}
	}
	return &ext, nil
}

func (w *Workspace) pinProfileExtensions(c domain.Command, p domain.Principal) (*domain.Profile, error) {
	profileID := c.ProfileID
	var in struct {
		Pins []domain.ExtensionPin `json:"pins"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, fail("validation_error", "Provide pins array of ExtensionPin entries.", 400)
	}
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.Profile, err
	}
	seen := map[string]bool{}
	normalized := make([]domain.ExtensionPin, 0, len(in.Pins))
	for _, pin := range in.Pins {
		if err := domain.ValidateExtensionPin(pin); err != nil {
			return nil, fail("validation_error", err.Error(), 400)
		}
		if seen[pin.ID] {
			return nil, fail("validation_error", "Duplicate extension id in pins: "+pin.ID, 400)
		}
		seen[pin.ID] = true
		metaRaw, err := os.ReadFile(managedExtensionMetaPath(w.dataDir, pin.ID, pin.Version))
		if err != nil {
			return nil, fail("not_found", fmt.Sprintf("Managed extension %s@%s not found.", pin.ID, pin.Version), 404)
		}
		var meta managedExtMeta
		if json.Unmarshal(metaRaw, &meta) != nil {
			return nil, fail("extension_corrupt", fmt.Sprintf("Metadata for %s@%s is unreadable.", pin.ID, pin.Version), 500)
		}
		actual, err := hashExtensionDir(managedExtensionDir(w.dataDir, pin.ID, pin.Version))
		if err != nil || actual != pin.SHA256 || meta.SHA256 != pin.SHA256 {
			return nil, fail("extension_tampered", fmt.Sprintf("Extension %s@%s failed SHA-256 verification.", pin.ID, pin.Version), 409)
		}
		pin.Name = meta.Name
		pin.WARWarning = meta.WARWarning
		normalized = append(normalized, pin)
	}

	w.lifecycleMu.Lock()
	if retry, e := w.taskRetry(c, p); e != nil {
		w.lifecycleMu.Unlock()
		return nil, e
	} else if retry != nil {
		w.lifecycleMu.Unlock()
		data, err := w.taskRequestResult(*retry)
		return data.Profile, err
	}
	if err := w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	profile, err := w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	if profile.Purging {
		w.lifecycleMu.Unlock()
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	release := w.reserveProfile(profileID)
	w.lifecycleMu.Unlock()
	defer release()

	profile.ExtensionPins = normalized
	profile.UpdatedAt = now()
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("profile", profile.ID, profile, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{ProfileID: profile.ID})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &profile, nil
}

func (w *Workspace) deleteManagedExtension(id string, raw json.RawMessage) error {
	if err := domain.ValidateExtensionID(id); err != nil {
		return fail("validation_error", err.Error(), 400)
	}
	var in struct {
		Version string `json:"version"`
	}
	if err := strict(raw, &in); err != nil || domain.ValidateExtensionVersion(in.Version) != nil {
		return fail("validation_error", "Provide a valid version to delete.", 400)
	}
	if w.extensionUsageCounts()[id+"@"+in.Version] > 0 {
		return fail("extension_in_use", "Unpin this extension from all profiles before deleting it.", 409)
	}
	dir := managedExtensionDir(w.dataDir, id, in.Version)
	meta := managedExtensionMetaPath(w.dataDir, id, in.Version)
	if _, err := os.Lstat(meta); os.IsNotExist(err) {
		return fail("not_found", "Managed extension version not found.", 404)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Remove(meta); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func resolveVerifiedExtensionDirs(dataDir string, pins []domain.ExtensionPin) ([]string, []string, error) {
	if len(pins) == 0 {
		return nil, nil, nil
	}
	var dirs []string
	var warWarnings []string
	for _, pin := range pins {
		if !pin.Enabled {
			continue
		}
		if err := domain.ValidateExtensionPin(pin); err != nil {
			return nil, nil, fail("extension_invalid", err.Error(), 400)
		}
		dir := managedExtensionDir(dataDir, pin.ID, pin.Version)
		actual, err := hashExtensionDir(dir)
		if err != nil || actual != pin.SHA256 {
			return nil, nil, fail("extension_tampered", fmt.Sprintf("Pinned extension %s@%s failed SHA-256 verification.", pin.ID, pin.Version), 409)
		}
		dirs = append(dirs, dir)
		if pin.WARWarning {
			warWarnings = append(warWarnings, fmt.Sprintf("%s@%s", pin.ID, pin.Version))
		}
	}
	return dirs, warWarnings, nil
}

func mergeManagedExtensions(installed []domain.ExtensionInfo, pins []domain.ExtensionPin) []domain.ExtensionInfo {
	if len(pins) == 0 {
		return installed
	}
	out := make([]domain.ExtensionInfo, 0, len(installed)+len(pins))
	seen := map[string]bool{}
	for _, pin := range pins {
		enabled := pin.Enabled
		name := pin.Name
		if name == "" {
			name = pin.ID
		}
		out = append(out, domain.ExtensionInfo{
			ID:      pin.ID,
			Name:    name,
			Version: pin.Version,
			Enabled: &enabled,
			Source:  "managed",
		})
		seen[pin.ID] = true
	}
	for _, ext := range installed {
		if seen[ext.ID] {
			continue
		}
		out = append(out, ext)
	}
	return out
}
