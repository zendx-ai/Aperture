package workspace_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type noArchiveLaunchRuntime struct {
	*browser.Runtime
	launches int
}

func (r *noArchiveLaunchRuntime) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	r.launches++
	return domain.RuntimeSessionInfo{}, fmt.Errorf("unexpected browser launch")
}

func TestPortableArchivePolicyRejectsUnsafeCompatibilityBeforeLaunch(t *testing.T) {
	source, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	profile := *run(t, source, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Untrusted portable fixture"})}, human).Data.Profile
	valid := `{"schema":1,"family":"regular","keychainMode":"system","version":"1.0.0.0"}`
	cases := []struct{ name, metadata, stateVersion, want string }{
		{"duplicate-outer-family", valid, "1.0.0.0", "invalid_archive"},
		{"case-outer-policy", valid, "1.0.0.0", "invalid_archive"},
		{"manifest-duplicate", valid, "1.0.0.0", "invalid_archive"},
		{"manifest-alias", valid, "1.0.0.0", "invalid_archive"},
		{"nested-engine-alias", valid, "1.0.0.0", "invalid_archive"},
		{"missing-metadata", "", "1.0.0.0", "legacy_engine_review_required"},
		{"unknown-schema", `{"schema":2,"family":"regular","keychainMode":"system","version":"1.0.0.0"}`, "1.0.0.0", "invalid_archive"},
		{"testing-family", `{"schema":1,"family":"testing","keychainMode":"system","version":"1.0.0.0"}`, "1.0.0.0", "invalid_archive"},
		{"legacy-keychain", `{"schema":1,"family":"regular","keychainMode":"legacy-mock","version":"1.0.0.0"}`, "1.0.0.0", "invalid_archive"},
		{"executable-injection", `{"schema":1,"family":"regular","keychainMode":"system","version":"1.0.0.0","executable":"/untrusted/program"}`, "1.0.0.0", "invalid_archive"},
		{"duplicate-family", `{"schema":1,"family":"testing","family":"regular","keychainMode":"system","version":"1.0.0.0"}`, "1.0.0.0", "invalid_archive"},
		{"invalid-recorded-version", `{"schema":1,"family":"regular","keychainMode":"system","version":"invalid"}`, "1.0.0.0", "invalid_archive"},
		{"privileged-metadata", `{"schema":1,"family":"regular","keychainMode":"system","version":"1.0.0.0","acknowledged":true}`, "1.0.0.0", "invalid_archive"},
		{"mismatched-engine", valid, "1.0.0.0", "engine_policy_invalid"},
		{"mismatched-manifest-engine", valid, "1.0.0.0", "engine_policy_invalid"},
		{"missing-state-version", valid, "", "engine_policy_invalid"},
		{"malformed-state-version", valid, "not-a-version", "engine_policy_invalid"},
		{"oversized-state-version", valid, strings.Repeat("1", 129), "engine_policy_invalid"},
		{"newer-recorded-version", `{"schema":1,"family":"regular","keychainMode":"system","version":"99999.0.0.0"}`, "1.0.0.0", "engine_downgrade_blocked"},
		{"newer-state-version", valid, "99999.0.0.0", "engine_downgrade_blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{"Default/Preferences": []byte(`{}`)}
			if tc.stateVersion != "" {
				files["Last Version"] = []byte(tc.stateVersion)
			}
			fixtureProfile := profile
			if tc.name == "mismatched-engine" {
				fixtureProfile.Engine = "native-fingerprint"
			}
			manifestEngine := domain.EngineKind("chromium")
			if tc.name == "mismatched-manifest-engine" {
				manifestEngine = "native-fingerprint"
			}
			archive := portablePolicyFixture(t, fixtureProfile, tc.metadata, files, manifestEngine, tc.name)
			dir := t.TempDir()
			runtime := &noArchiveLaunchRuntime{Runtime: browser.New(dir)}
			w, err := workspace.New(dir, runtime)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			}()
			imported, _, err := w.ImportArchiveFile(context.Background(), archive, "portable-policy-fixture", adminPrincipal)
			if code(err) != tc.want {
				// Version comparison needs an installed regular browser, but it must
				// still refuse before launch when this host has none.
				if code(err) != "engine_unavailable" || tc.want == "invalid_archive" || tc.want == "legacy_engine_review_required" {
					t.Fatalf("expected %s before launch, got %s: %v", tc.want, code(err), err)
				}
			}
			if tc.name == "missing-metadata" && (err == nil || !strings.Contains(err.Error(), "source profile") || !strings.Contains(err.Error(), "export")) {
				t.Error("missing recovery must point to the source profile and a new export")
			}
			if err == nil || imported != nil || runtime.launches != 0 {
				t.Fatal("untrusted compatibility reached launch or publication")
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Profiles) != 0 || len(state.Sessions) != 0 {
				t.Fatal("rejected import published workspace state")
			}
			entries, err := os.ReadDir(filepath.Join(dir, "profiles"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatal("rejected import left profile staging")
			}
		})
	}
}

// Build an authenticated fixture through the established archive writer. The
// fixture deliberately declares invalid compatibility; it does not alter the
// archive's encryption, framing, keys or verification implementation.
func portablePolicyFixture(t *testing.T, profile domain.Profile, policy string, files map[string][]byte, manifestEngine domain.EngineKind, shape string) string {
	t.Helper()
	var paths []string
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	records := []map[string]any{}
	for _, path := range paths {
		sum := sha256.Sum256(files[path])
		records = append(records, map[string]any{"path": path, "bytes": len(files[path]), "sha256": hex.EncodeToString(sum[:])})
	}
	meta := map[string]any{"format": "aperture-portable-archive", "version": 1, "profile": profile, "files": records}
	if policy != "" {
		meta["portableEngine"] = json.RawMessage(policy)
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	switch shape {
	case "duplicate-outer-family":
		metaBytes = bytes.Replace(metaBytes, []byte(`"portableEngine":`), []byte(`"portableEngine":null,"portableEngine":`), 1)
	case "case-outer-policy":
		metaBytes = bytes.Replace(metaBytes, []byte(`"portableEngine":`), []byte(`"PortableEngine":`), 1)
	case "nested-engine-alias":
		metaBytes = bytes.Replace(metaBytes, []byte(`"engine":`), []byte(`"Engine":"native-fingerprint","engine":`), 1)
	}
	var plain bytes.Buffer
	tw := tar.NewWriter(&plain)
	write := func(name string, data []byte) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	write("meta.json", metaBytes)
	write("cookies.json", []byte(`[{"name":"synthetic","value":"fixture","domain":"127.0.0.1","path":"/"}]`))
	for _, path := range paths {
		write("files/"+path, files[path])
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(workspace.ArchiveManifest{Format: "aperture-portable-archive", Version: 1, Schema: "aperture-stream-v1", Engine: manifestEngine, KDF: "pbkdf2-sha256", Iterations: 600000, ChunkBytes: 65536})
	if err != nil {
		t.Fatal(err)
	}
	switch shape {
	case "manifest-duplicate":
		manifest = bytes.Replace(manifest, []byte(`"engine":`), []byte(`"engine":"native-fingerprint","engine":`), 1)
	case "manifest-alias":
		manifest = bytes.Replace(manifest, []byte(`"engine":`), []byte(`"Engine":`), 1)
	}
	var encrypted bytes.Buffer
	if err := workspace.ArchiveStreamEncrypt("portable-policy-fixture", manifest, &plain, &encrypted); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fixture.aperture.zip")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	for _, entry := range []struct {
		name string
		data []byte
	}{{"manifest.json", manifest}, {"payload.enc", encrypted.Bytes()}} {
		target, err := zw.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := target.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPortableExportRejectsUnverifiedChromeStateBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	runtime := &noArchiveLaunchRuntime{Runtime: browser.New(dir)}
	w, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Archive portability", "engine": "chromium"})}, human).Data.Profile
	// A trashed profile is exported without running a browser to recover cookies.
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: p.ID}, human)
	profileDir := filepath.Join(dir, "profiles", p.ID)
	if err := os.MkdirAll(filepath.Join(profileDir, "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "Default", "Preferences"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	prepared, err := w.PrepareArchiveExport(t.Context(), p.ID, "synthetic-passphrase", false, human)
	if prepared != nil {
		prepared.Close()
		t.Fatal("created a portable export with unusable Chrome state")
	}
	if code(err) != "legacy_engine_review_required" {
		t.Fatalf("unexpected compatibility result: %v", err)
	}
	run(t, w, domain.Command{Type: "profile.restore", ProfileID: p.ID}, human)
	if runtime.launches != 0 {
		t.Fatal("unexpected maintenance launch for a trashed profile")
	}
}
