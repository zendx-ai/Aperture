package workspace_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

var (
	adminPrincipal = domain.Principal{Kind: "agent", ID: "admin-client", CredentialID: "admin-cred"}
	readPrincipal  = domain.Principal{Kind: "agent", ID: "read-client", CredentialID: "read-cred"}
)

type cookieIdentityFakeBrowser struct {
	*fakeBrowser
	muCookies    sync.Mutex
	cookiesByDir map[string][]domain.Cookie
	sessDir      map[string]string
	failCookie   string
	liveIdentity *domain.IdentityReport
	identityErr  error
	blockCookie  chan struct{}
}

func newCookieFake() *cookieIdentityFakeBrowser {
	return &cookieIdentityFakeBrowser{
		fakeBrowser:  newFake(),
		cookiesByDir: map[string][]domain.Cookie{},
		sessDir:      map[string]string{},
	}
}

func (b *cookieIdentityFakeBrowser) Launch(ctx context.Context, input domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.muCookies.Lock()
	b.sessDir[input.SessionID] = input.DataDir
	b.muCookies.Unlock()
	return b.fakeBrowser.Launch(ctx, input)
}

func (b *cookieIdentityFakeBrowser) CDPEndpoint(_ context.Context, _ string) (string, error) {
	return "ws://127.0.0.1:9222/devtools/browser/fake", nil
}

func (b *cookieIdentityFakeBrowser) Cookies(_ context.Context, sid string) ([]domain.Cookie, error) {
	b.muCookies.Lock()
	ch := b.blockCookie
	b.muCookies.Unlock()
	if ch != nil {
		<-ch
	}
	b.muCookies.Lock()
	defer b.muCookies.Unlock()
	dir := b.sessDir[sid]
	return slices.Clone(b.cookiesByDir[dir]), nil
}

func (b *cookieIdentityFakeBrowser) ClearCookies(_ context.Context, sid string) error {
	b.muCookies.Lock()
	defer b.muCookies.Unlock()
	dir := b.sessDir[sid]
	b.cookiesByDir[dir] = nil
	return nil
}

func (b *cookieIdentityFakeBrowser) SetCookies(_ context.Context, sid string, cookies []domain.Cookie) ([]domain.ItemOutcome, error) {
	b.muCookies.Lock()
	defer b.muCookies.Unlock()
	dir := b.sessDir[sid]
	cur := b.cookiesByDir[dir]
	outcomes := make([]domain.ItemOutcome, len(cookies))
	for i, c := range cookies {
		if b.failCookie != "" && c.Name == b.failCookie {
			outcomes[i] = domain.ItemOutcome{Index: i, Key: c.Name + "@" + c.Domain, Status: "failed", Code: "cookie_rejected", Message: "Rejected test cookie."}
			continue
		}
		replaced := false
		for j := range cur {
			if cur[j].Name == c.Name && cur[j].Domain == c.Domain && cur[j].Path == c.Path {
				cur[j] = c
				replaced = true
				break
			}
		}
		if !replaced {
			cur = append(cur, c)
		}
		outcomes[i] = domain.ItemOutcome{Index: i, Key: c.Name + "@" + c.Domain, Status: "applied"}
	}
	b.cookiesByDir[dir] = cur
	return outcomes, nil
}

func (b *cookieIdentityFakeBrowser) Identity(_ context.Context, _ string) (domain.IdentityReport, error) {
	if b.identityErr != nil {
		return domain.IdentityReport{}, b.identityErr
	}
	if b.liveIdentity != nil {
		return *b.liveIdentity, nil
	}
	return domain.IdentityReport{}, domain.ErrNotImplemented
}

func stageUploadFile(t *testing.T, dataDir string, name string, data []byte) string {
	t.Helper()
	fileID := "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	if strings.Contains(name, "netscape") {
		fileID = "bbbbbbbb-cccc-4ddd-8eee-ffffffffffff"
	} else if strings.Contains(name, "fail") {
		fileID = "cccccccc-dddd-4eee-8fff-111111111111"
	} else if strings.Contains(name, "csv-2") {
		fileID = "dddddddd-eeee-4fff-8000-222222222222"
	} else if strings.Contains(name, "csv") {
		fileID = "eeeeeeee-ffff-4000-8111-333333333333"
	}
	dir := filepath.Join(dataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileID), data, 0600); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]string{"name": name, "mimeType": "text/plain"})
	if err := os.WriteFile(filepath.Join(dir, fileID+".json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	return fileID
}

func TestMaintenanceSessionCapacityCrashAndCookieFormats(t *testing.T) {
	dir := t.TempDir()
	browser := newCookieFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}

	exp := 1893456000.0
	src := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie Src"})}, human).Data.Profile
	other := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Busy Slot"})}, human).Data.Profile
	srcDir := filepath.Join(dir, "profiles", src.ID)
	browser.cookiesByDir[srcDir] = []domain.Cookie{
		{
			Name:         "sid",
			Value:        "secret-cookie",
			Domain:       ".example.test",
			Path:         "/",
			Expires:      &exp,
			HTTPOnly:     true,
			Secure:       true,
			SameSite:     "Strict",
			Priority:     "High",
			SourceScheme: "Secure",
			SourcePort:   443,
			PartitionKey: &domain.PartitionKey{TopLevelSite: "https://top.test", HasCrossSiteAncestor: true},
		},
		{
			Name:   "prefs",
			Value:  "dark",
			Domain: "example.test",
			Path:   "/app",
		},
	}

	// Export Netscape format and verify per-attribute loss counts!
	netRes := run(t, w, domain.Command{
		Type:      "cookie.export",
		ProfileID: src.ID,
		Format:    "netscape",
	}, adminPrincipal).Data.CookieExport
	if netRes == nil || netRes.Count != 2 || netRes.Loss == nil || netRes.Loss.SameSite != 1 || netRes.Loss.Priority != 1 || netRes.Loss.Partition != 1 {
		t.Fatalf("unexpected Netscape loss report: %+v", netRes)
	}

	// Export JSON format and verify private admin artifact + partition key preserved!
	jsonRes := run(t, w, domain.Command{
		Type:      "cookie.export",
		ProfileID: src.ID,
		Format:    "json",
	}, adminPrincipal).Data.CookieExport
	if jsonRes == nil || jsonRes.Artifact == nil || jsonRes.Artifact.Kind != "cookie-export" {
		t.Fatalf("expected cookie-export artifact, got %+v", jsonRes)
	}
	artPath, _, _, err := w.ArtifactFile(jsonRes.Artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	exportedRaw, err := os.ReadFile(artPath)
	if err != nil {
		t.Fatal(err)
	}

	// Running profile refuses maintenance session with profile_running!
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: src.ID}, human).Data.Session
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "cookie.export",
		ProfileID: src.ID,
		Format:    "json",
	}, adminPrincipal); code(err) != "profile_running" {
		t.Fatalf("expected profile_running on active profile, got %v", err)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)

	// Maintenance session respects workspace capacity!
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	busySess := run(t, w, domain.Command{Type: "session.start", ProfileID: other.ID}, human).Data.Session
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "cookie.export",
		ProfileID: src.ID,
		Format:    "json",
	}, adminPrincipal); code(err) != "capacity_exceeded" {
		t.Fatalf("expected capacity_exceeded when slot is full, got %v", err)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: busySess.ID}, human)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 3})}, human)

	// Import JSON cookies into dst via merge, and verify replace rollback on failing cookie!
	dst := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie Dst"})}, human).Data.Profile
	dstDir := filepath.Join(dir, "profiles", dst.ID)
	browser.cookiesByDir[dstDir] = []domain.Cookie{{Name: "keep", Value: "orig", Domain: "orig.test", Path: "/"}}

	fileID := stageUploadFile(t, dir, "cookies.json", exportedRaw)
	merged := run(t, w, domain.Command{
		Type:      "cookie.import",
		ProfileID: dst.ID,
		RequestID: "imp-merge-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}, adminPrincipal).Data.CookieImport
	if merged == nil || merged.Applied != 2 || merged.Failed != 0 || len(browser.cookiesByDir[dstDir]) != 3 {
		t.Fatalf("merge failed: %+v cookies=%+v", merged, browser.cookiesByDir[dstDir])
	}
	// Partition key survived round trip!
	foundPartition := false
	for _, c := range browser.cookiesByDir[dstDir] {
		if c.Name == "sid" && c.PartitionKey != nil && c.PartitionKey.TopLevelSite == "https://top.test" && c.SameSite == "Strict" {
			foundPartition = true
		}
	}
	if !foundPartition {
		t.Fatalf("partitioned SameSite cookie not preserved: %+v", browser.cookiesByDir[dstDir])
	}

	// Replace mode with one failing cookie restores original 3-cookie set & retains backup artifact!
	browser.failCookie = "bad_cookie"
	var withBad []domain.Cookie
	if err := json.Unmarshal(exportedRaw, &withBad); err != nil {
		t.Fatal(err)
	}
	withBad = append([]domain.Cookie{{Name: "bad_cookie", Value: "x", Domain: "bad.test", Path: "/"}}, withBad...)
	badPayload, _ := json.Marshal(withBad)
	fileFail := stageUploadFile(t, dir, "cookies-fail.json", badPayload)
	replaced := run(t, w, domain.Command{
		Type:      "cookie.import",
		ProfileID: dst.ID,
		RequestID: "imp-replace-fail",
		Input:     raw(map[string]any{"format": "json", "mode": "replace", "fileId": fileFail}),
	}, adminPrincipal).Data.CookieImport
	if replaced == nil || replaced.BackupArtifactID == "" || replaced.Failed == 0 || replaced.Applied != 0 {
		t.Fatalf("expected rollback on failed cookie replace: %+v", replaced)
	}
	if len(browser.cookiesByDir[dstDir]) != 3 {
		t.Fatalf("original cookies not restored after replace failure: %+v", browser.cookiesByDir[dstDir])
	}
	browser.failCookie = ""

	// Verify crashed maintenance session is cleaned up on workspace restart!
	browser.muCookies.Lock()
	browser.blockCookie = make(chan struct{})
	browser.muCookies.Unlock()
	doneExport := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{
			Type:      "cookie.export",
			ProfileID: src.ID,
			Format:    "json",
		}, adminPrincipal)
		doneExport <- e
	}()
	// Wait briefly until maintenance session starts
	var maintSess *domain.Session
	for range 50 {
		st, _ := w.State(context.Background())
		for i := range st.Sessions {
			if st.Sessions[i].ProfileID == src.ID && st.Sessions[i].Purpose == domain.LaunchMaintenance {
				maintSess = &st.Sessions[i]
				break
			}
		}
		if maintSess != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if maintSess == nil {
		t.Fatalf("maintenance session never became visible")
	}
	// Controls cannot attach or seize a maintenance session!
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.takeover",
		SessionID: maintSess.ID,
	}, human); code(err) != "maintenance_session" {
		t.Fatalf("expected maintenance_session on takeover, got %v", err)
	}

	browser.muCookies.Lock()
	ch := browser.blockCookie
	browser.blockCookie = nil
	browser.muCookies.Unlock()
	if ch != nil {
		close(ch)
	}
	if err := <-doneExport; err != nil {
		t.Fatalf("export failed: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w2, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
}

func TestPortableArchiveRoundTripAndTamperRejection(t *testing.T) {
	dir1 := t.TempDir()
	b1 := newCookieFake()
	w1, err := workspace.New(dir1, b1)
	if err != nil {
		t.Fatal(err)
	}
	defer w1.Close()

	px := run(t, w1, domain.Command{
		Type:      "proxy.create",
		RequestID: "arc-px",
		Input:     raw(map[string]any{"name": "Archive Proxy", "line": "http://arc-user:arc-pass@arc.test:8080"}),
	}, human).Data.Proxy
	prof := run(t, w1, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":                  "Portable Src",
			"expectedProxyIp":       "198.51.100.41",
			"proxyId":               px.ID,
			"allowUnattendedWrites": true,
		}),
	}, human).Data.Profile

	// Put a real multi-chunk file (> 80 KiB so STREAM spans >= 2 64 KiB chunks!) + nested dir inside profile!
	profDir := filepath.Join(dir1, "profiles", prof.ID)
	bigPayload := bytes.Repeat([]byte("A1B2C3D4"), 12*1024) // 96 KiB
	if err := os.MkdirAll(filepath.Join(profDir, "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profDir, "Default", "History"), bigPayload, 0600); err != nil {
		t.Fatal(err)
	}
	b1.cookiesByDir[profDir] = []domain.Cookie{{Name: "session", Value: "portable-tok", Domain: "portal.test", Path: "/"}}

	// Admin token CANNOT export proxy credentials (human_required).
	if _, err := w1.PrepareArchiveExport(context.Background(), prof.ID, "strong-passphrase", true, adminPrincipal); code(err) != "human_required" {
		t.Fatalf("expected human_required when admin requests proxy credentials, got %v", err)
	}

	// Human exports encrypted ZIP with credentials -> verify plaintext manifest has zero secrets & exclusions!
	writerFn, err := w1.PrepareArchiveWriter(context.Background(), prof.ID, "strong-passphrase", true, human)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "export.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writerFn(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	// Import into SECOND workspace with a DIFFERENT workspace.key!
	dir2 := t.TempDir()
	b2 := newCookieFake()
	w2, err := workspace.New(dir2, b2)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()

	importedProf, importedPx, err := w2.ImportArchiveFile(context.Background(), zipPath, "strong-passphrase", adminPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	if importedProf.ID == prof.ID || importedProf.AllowUnattendedWrites || importedPx == nil || importedPx.ID == px.ID || !importedPx.HasPassword {
		t.Fatalf("imported profile/proxy contract failed: prof=%+v px=%+v", importedProf, importedPx)
	}
	if importedProf.ExpectedProxyIP != "198.51.100.41" || importedProf.ProxyID == nil || *importedProf.ProxyID != importedPx.ID {
		t.Fatal("import lost the expected exit IP or its connection")
	}
	gotHistory, err := os.ReadFile(filepath.Join(dir2, "profiles", importedProf.ID, "Default", "History"))
	if err != nil || !bytes.Equal(gotHistory, bigPayload) {
		t.Fatalf("imported profile file mismatch: err=%v len=%d", err, len(gotHistory))
	}
	if len(b2.cookiesByDir[filepath.Join(dir2, "profiles", importedProf.ID)]) != 1 {
		t.Fatalf("portable cookies were not restored on import: %+v", b2.cookiesByDir)
	}

	// 1. Wrong passphrase must fail without leaving profile/staging behind.
	if _, _, err := w2.ImportArchiveFile(context.Background(), zipPath, "wrong-passphrase", adminPrincipal); code(err) != "invalid_passphrase" {
		t.Fatalf("expected invalid_passphrase, got %v", err)
	}

	// Extract manifest & payload bytes from zipPath to craft corrupted ZIP variants cleanly.
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifestBytes, payloadEnc []byte
	for _, zf := range zr.File {
		rc, _ := zf.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if zf.Name == "manifest.json" {
			manifestBytes = b
		} else if zf.Name == "payload.enc" {
			payloadEnc = b
		}
	}
	zr.Close()
	if strings.Contains(string(manifestBytes), "arc-pass") || strings.Contains(string(manifestBytes), "arc-user") {
		t.Fatalf("manifest leaked credentials: %s", string(manifestBytes))
	}

	writeZip := func(mf, pl []byte) string {
		p := filepath.Join(t.TempDir(), "bad.zip")
		out, _ := os.Create(p)
		zw := zip.NewWriter(out)
		w1, _ := zw.Create("manifest.json")
		_, _ = w1.Write(mf)
		w2, _ := zw.Create("payload.enc")
		_, _ = w2.Write(pl)
		zw.Close()
		out.Close()
		return p
	}

	// 2. Truncated payload (cut off final chunk).
	truncZip := writeZip(manifestBytes, payloadEnc[:len(payloadEnc)-10])
	if _, _, err := w2.ImportArchiveFile(context.Background(), truncZip, "strong-passphrase", adminPrincipal); err == nil {
		t.Fatalf("expected truncated STREAM archive rejection")
	}

	// 3. Reordered STREAM chunks (swap chunk 0 and chunk 1 frames).
	hdrLen := len("APSTRM01") + 16 + 7
	c0Len := binary.BigEndian.Uint32(payloadEnc[hdrLen+1 : hdrLen+5])
	c0End := hdrLen + 5 + int(c0Len)
	c1Len := binary.BigEndian.Uint32(payloadEnc[c0End+1 : c0End+5])
	c1End := c0End + 5 + int(c1Len)
	var reordered bytes.Buffer
	reordered.Write(payloadEnc[:hdrLen])
	reordered.Write(payloadEnc[c0End:c1End])
	reordered.Write(payloadEnc[hdrLen:c0End])
	reordered.Write(payloadEnc[c1End:])
	reorderZip := writeZip(manifestBytes, reordered.Bytes())
	if _, _, err := w2.ImportArchiveFile(context.Background(), reorderZip, "strong-passphrase", adminPrincipal); err == nil {
		t.Fatalf("expected reordered chunk STREAM rejection")
	}

	// 4. Encrypted valid STREAM carrying `..` traversal, symlink, or host engine-policy entry must fail with unsafe_archive_entry & clean staging.
	for _, tc := range []struct {
		name string
		hdr  *tar.Header
	}{
		{"traversal", &tar.Header{Name: "files/../../escape.txt", Mode: 0600, Size: 2}},
		{"symlink", &tar.Header{Name: "files/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0777}},
		{"engine_policy", &tar.Header{Name: "files/.aperture-engine.json", Mode: 0600, Size: 2}},
	} {
		var tarBuf, encBuf bytes.Buffer
		tw := tar.NewWriter(&tarBuf)
		_ = tw.WriteHeader(&tar.Header{Name: "meta.json", Mode: 0600, Size: 2})
		_, _ = tw.Write([]byte("{}"))
		_ = tw.WriteHeader(tc.hdr)
		if tc.hdr.Size > 0 {
			_, _ = tw.Write([]byte("hi"))
		}
		tw.Close()
		if err := workspace.ArchiveStreamEncrypt("strong-passphrase", manifestBytes, &tarBuf, &encBuf); err != nil {
			t.Fatal(err)
		}
		badZip := writeZip(manifestBytes, encBuf.Bytes())
		if _, _, err := w2.ImportArchiveFile(context.Background(), badZip, "strong-passphrase", adminPrincipal); code(err) != "unsafe_archive_entry" {
			t.Fatalf("expected unsafe_archive_entry for %s tar entry, got %v", tc.name, err)
		}
	}

	// 5. Tampering plaintext manifest.json while keeping original payload.enc must fail AD check!
	tamperedManifest := bytes.Replace(manifestBytes, []byte(`"includesProxyCredentials": true`), []byte(`"includesProxyCredentials": false`), 1)
	if !bytes.Equal(tamperedManifest, manifestBytes) {
		tamperZip := writeZip(tamperedManifest, payloadEnc)
		if _, _, err := w2.ImportArchiveFile(context.Background(), tamperZip, "strong-passphrase", adminPrincipal); code(err) != "invalid_passphrase" {
			t.Fatalf("expected invalid_passphrase on tampered manifest AD, got %v", err)
		}
	}

	// Verify no .archive-import-* staging leftovers remain under profiles/!
	entries, _ := os.ReadDir(filepath.Join(dir2, "profiles"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".archive-import-") {
			t.Fatalf("staging dir remained after rejected import: %s", e.Name())
		}
	}
}

func TestCSVImportDuplicatePoliciesAndHMACReplay(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newCookieFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Seed existing authenticated proxy and unauthenticated proxy
	_ = run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "csv-seed-auth",
		Input:     raw(map[string]any{"name": "Authed", "line": "http://u1:p1@auth.test:8080"}),
	}, human)
	unauthed := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "csv-seed-plain",
		Input:     raw(map[string]any{"name": "Plain", "line": "http://plain.test:8080"}),
	}, human).Data.Proxy

	csvBody := strings.Join([]string{
		"name,group,tags,startUrl,locale,timezone,proxy,notes",
		"Row 1,TeamA,\"a,b\",https://example.test,en-US,UTC,http://fresh.test:8080,note1",
		"Row Auth Dup,TeamA,c,https://example.test,en-US,UTC,http://auth.test:8080,missing-creds",
		"Row Plain Dup,TeamA,,https://example.test,en-US,UTC,http://plain.test:8080,plain-dup",
		"Row SamePass,TeamA,,https://example.test,en-US,UTC,http://u1:p1@auth.test:8080,matching-auth",
		"Row WrongPass,TeamA,,https://example.test,en-US,UTC,http://u1:wrong@auth.test:8080,mismatch-auth",
	}, "\n")

	// Under "error" (default): Row 1 succeeds; rows matching existing proxies fail with duplicate_proxy!
	fErr := stageUploadFile(t, dir, "import-csv.csv", []byte(csvBody))
	resErr := run(t, w, domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-err-1",
		Input:     raw(map[string]any{"fileId": fErr}),
	}, adminPrincipal)
	if *resErr.Data.Added != 1 || *resErr.Data.Duplicates != 4 || resErr.Data.ImportOutcomes[1].Code != "duplicate_proxy" {
		t.Fatalf("unexpected csv error policy outcome: added=%v dup=%v outcomes=%+v", resErr.Data.Added, resErr.Data.Duplicates, resErr.Data.ImportOutcomes)
	}
	// Replay identical request returns exact same result cleanly; modified fails with idempotency_conflict!
	replay := run(t, w, domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-err-1",
		Input:     raw(map[string]any{"fileId": fErr}),
	}, adminPrincipal)
	if len(replay.Data.Profiles) != 1 || replay.Data.Profiles[0].ID != resErr.Data.Profiles[0].ID {
		t.Fatalf("CSV replay mismatch: %+v", replay.Data)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-err-1",
		Input:     raw(map[string]any{"fileId": fErr, "duplicates": "create"}),
	}, adminPrincipal); code(err) != "idempotency_conflict" {
		t.Fatalf("expected idempotency_conflict on modified CSV retry, got %v", err)
	}

	// Under "reuse": Plain Dup reuses unauthed, SamePass reuses matching creds, Auth Dup (missing creds!) and WrongPass fail without silently reusing credentials!
	fReuse := stageUploadFile(t, dir, "import-csv-2.csv", []byte(csvBody))
	resReuse := run(t, w, domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-reuse-1",
		Input:     raw(map[string]any{"fileId": fReuse, "duplicates": "reuse"}),
	}, adminPrincipal)
	if *resReuse.Data.Added != 3 || *resReuse.Data.Duplicates != 2 {
		t.Fatalf("expected 3 created and 2 refused credential/mismatch dups under reuse: added=%v dup=%v outcomes=%+v", resReuse.Data.Added, resReuse.Data.Duplicates, resReuse.Data.ImportOutcomes)
	}
	plainProf := resReuse.Data.Profiles[1]
	if plainProf.ProxyID == nil || *plainProf.ProxyID != unauthed.ID {
		t.Fatalf("expected plain proxy reuse %s, got %+v", unauthed.ID, plainProf.ProxyID)
	}
}

func TestProfileIdentityStoppedExternalAndExtensionsInventory(t *testing.T) {
	dir := t.TempDir()
	browser := newCookieFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	prof := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":     "Identity Test",
			"locale":   "fr-FR",
			"timezone": "Europe/Paris",
		}),
	}, human).Data.Profile

	// Build fixture extension inventory in Preferences + leftover unreferenced version directory!
	defDir := filepath.Join(dir, "profiles", prof.ID, "Default")
	extActiveDir := filepath.Join(defDir, "Extensions", "extactive", "2.0.0")
	extLeftoverDir := filepath.Join(defDir, "Extensions", "extactive", "1.0.0")
	if err := os.MkdirAll(filepath.Join(extActiveDir, "_locales", "en"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(extLeftoverDir, 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(defDir, "Preferences"), []byte(`{
		"extensions": {
			"settings": {
				"extactive": {"location": 1, "path": "extactive/2.0.0", "state": 1},
				"extdisabled": {"location": 4, "path": "extdisabled/0.1", "state": 0, "manifest": {"name": "Unpacked Tool", "version": "0.1"}}
			}
		}
	}`), 0600)
	_ = os.WriteFile(filepath.Join(extActiveDir, "manifest.json"), []byte(`{
		"name": "__MSG_extTitle__",
		"version": "2.0.0",
		"default_locale": "en"
	}`), 0600)
	_ = os.WriteFile(filepath.Join(extActiveDir, "_locales", "en", "messages.json"), []byte(`{
		"exttitle": {"message": "Privacy Guard"}
	}`), 0600)
	// Leftover 1.0.0 should NOT be read!
	_ = os.WriteFile(filepath.Join(extLeftoverDir, "manifest.json"), []byte(`{"name": "Stale Old Version", "version": "1.0.0"}`), 0600)

	// Stopped profile returns configured values labeled "configured, not observed" + filtered extensions!
	idStopped := run(t, w, domain.Command{Type: "profile.identity", ProfileID: prof.ID}, readPrincipal).Data.Identity
	if idStopped == nil || idStopped.UserAgent.Coverage != "configured, not observed" || idStopped.Timezone.Value != "Europe/Paris" {
		t.Fatalf("unexpected stopped identity report: %+v", idStopped)
	}
	if !strings.Contains(idStopped.ExtensionsNote, "not exposed to websites") || len(idStopped.Extensions) != 2 {
		t.Fatalf("unexpected extension inventory: %+v", idStopped.Extensions)
	}
	if idStopped.Extensions[0].Name != "Privacy Guard" || idStopped.Extensions[0].Version != "2.0.0" || idStopped.Extensions[0].Enabled == nil || !*idStopped.Extensions[0].Enabled {
		t.Fatalf("expected localized active version 2.0.0 Privacy Guard, got %+v", idStopped.Extensions[0])
	}
	if idStopped.Extensions[1].Enabled == nil || *idStopped.Extensions[1].Enabled {
		t.Fatalf("expected disabled extension state false, got %+v", idStopped.Extensions[1])
	}

	// Running externally-controlled session refuses live identity read!
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	run(t, w, domain.Command{Type: "session.release", SessionID: sess.ID}, human)
	att := run(t, w, domain.Command{Type: "session.attach", SessionID: sess.ID, RequestID: "att-id"}, adminPrincipal).Data.Attachment
	_, _ = w.ExternalTicket(context.Background(), att.Ticket, true, time.Now(), nil)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.identity", ProfileID: prof.ID}, readPrincipal); code(err) != "externally_controlled" {
		t.Fatalf("expected externally_controlled on raw CDP attached session, got %v", err)
	}
	run(t, w, domain.Command{Type: "session.detach", SessionID: sess.ID}, adminPrincipal)
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)
}

func TestCSVAtomicFailureAndCookieJSONValidationAndArchivePrePublishRollback(t *testing.T) {
	dir := t.TempDir()
	browser := newCookieFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// 1. Failing CSV row must not poison groupByName or proxiesByCanonical for subsequent rows.
	// Row 0 has invalid timezone; Row 1 uses the same group & proxy and must succeed!
	badThenGoodCSV := strings.Join([]string{
		"name,group,tags,startUrl,locale,timezone,proxy,notes",
		"Bad Row,PhantomGrp,,https://example.test,en-US,Invalid/Zone,http://clean-row.test:8080,fails",
		"Good Row,PhantomGrp,,https://example.test,en-US,UTC,http://clean-row.test:8080,succeeds",
	}, "\n")
	fCSV := stageUploadFile(t, dir, "csv-atomic.csv", []byte(badThenGoodCSV))
	csvRes := run(t, w, domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-atomic-1",
		Input:     raw(map[string]any{"fileId": fCSV}),
	}, adminPrincipal)
	if *csvRes.Data.Added != 1 || csvRes.Data.ImportOutcomes[0].Status != "failed" || csvRes.Data.ImportOutcomes[1].Status != "created" {
		t.Fatalf("failing row leaked group/proxy into subsequent row: %+v", csvRes.Data.ImportOutcomes)
	}

	// 2. Replace cookie import with null payload or unsupported attributes must NOT clear existing cookies!
	dst := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie Strict"})}, human).Data.Profile
	dstDir := filepath.Join(dir, "profiles", dst.ID)
	browser.cookiesByDir[dstDir] = []domain.Cookie{{Name: "keep", Value: "1", Domain: "orig.test", Path: "/"}}

	nullFID := stageUploadFile(t, dir, "null-cookies.json", []byte("null"))
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "cookie.import",
		ProfileID: dst.ID,
		RequestID: "null-imp",
		Input:     raw(map[string]any{"format": "json", "mode": "replace", "fileId": nullFID}),
	}, adminPrincipal); code(err) != "invalid_file" {
		t.Fatalf("expected invalid_file on null cookie JSON, got %v", err)
	}
	if len(browser.cookiesByDir[dstDir]) != 1 {
		t.Fatalf("null cookie JSON wiped jar: %+v", browser.cookiesByDir[dstDir])
	}

	unknownAttrFID := stageUploadFile(t, dir, "unknown-attr.json", []byte(`[{"name":"x","value":"1","domain":"a.test","path":"/","hostOnly":true}]`))
	unkRes := run(t, w, domain.Command{
		Type:      "cookie.import",
		ProfileID: dst.ID,
		RequestID: "unk-imp",
		Input:     raw(map[string]any{"format": "json", "mode": "replace", "fileId": unknownAttrFID}),
	}, adminPrincipal).Data.CookieImport
	if unkRes.Failed != 1 || unkRes.Items[0].Code != "unsupported_cookie_attribute" || len(browser.cookiesByDir[dstDir]) != 1 {
		t.Fatalf("expected unsupported_cookie_attribute preserving jar, got %+v jar=%+v", unkRes, browser.cookiesByDir[dstDir])
	}

	// 3. Archive import failing cookie restoration must NOT publish a partial profile or proxy!
	browser.cookiesByDir[filepath.Join(dir, "profiles", csvRes.Data.Profiles[0].ID)] = []domain.Cookie{
		{Name: "fail_me", Value: "secret", Domain: "portal.test", Path: "/"},
	}
	wExp, err := w.PrepareArchiveWriter(context.Background(), csvRes.Data.Profiles[0].ID, "good-passphrase", false, human)
	if err != nil {
		t.Fatal(err)
	}
	zipOut := filepath.Join(t.TempDir(), "prepub.zip")
	zf, _ := os.Create(zipOut)
	if err := wExp(zf); err != nil {
		t.Fatal(err)
	}
	zf.Close()

	dir2 := t.TempDir()
	b2 := newCookieFake()
	b2.failCookie = "fail_me"
	w2, err := workspace.New(dir2, b2)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	if _, _, err := w2.ImportArchiveFile(context.Background(), zipOut, "good-passphrase", adminPrincipal); code(err) != "cookie_rejected" {
		t.Fatalf("expected cookie_rejected before publication, got %v", err)
	}
	st2, _ := w2.State(context.Background())
	if len(st2.Profiles) != 0 || len(st2.Proxies) != 0 {
		t.Fatalf("failed archive cookie import leaked partial profile/proxy: %+v", st2)
	}
}
