package workspace_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// Opt-in because this exercises real, regular Chrome with the system keychain.
// Only fresh private profiles and a synthetic loopback site are used.
func TestRealRegularChromePortableArchiveReopensSavedState(t *testing.T) {
	if os.Getenv("APERTURE_TEST_PORTABLE_REGULAR_CHROME") != "1" {
		t.Skip("requires explicit regular Chrome/system-keychain integration opt-in")
	}
	t.Setenv("APERTURE_CHROMIUM_PATH", "")
	t.Setenv("APERTURE_TEST_DISPLAY", "headless")
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<title>Portable synthetic fixture</title><main>Local fixture only</main>`))
	}))
	defer site.Close()
	for _, portableCookie := range []bool{false, true} {
		name := "local-storage-only"
		if portableCookie {
			name = "with-portable-cookie"
		}
		t.Run(name, func(t *testing.T) {
			sourceDir := t.TempDir()
			source, err := workspace.New(sourceDir, browser.New(sourceDir))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := source.Close(); err != nil {
					t.Error(err)
				}
			}()
			profile := run(t, source, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portable regular Chrome fixture", "engine": "chromium", "startUrl": site.URL, "interaction": "instant"})}, human).Data.Profile
			session := run(t, source, domain.Command{Type: "session.start", ProfileID: profile.ID, Display: domain.DisplayHeadless}, human).Data.Session
			expression := `localStorage.setItem("portable-fixture", "saved-local-value"); "seeded"`
			if portableCookie {
				expression = `localStorage.setItem("portable-fixture", "saved-local-value"); document.cookie="portable_fixture=synthetic; Path=/; Max-Age=3600"; "seeded"`
			}
			run(t, source, domain.Command{Type: "session.evaluate", SessionID: session.ID, RequestID: "seed", Expression: expression}, human)
			run(t, source, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
			policy, valid, err := domain.ReadStoredProfileEngine(filepath.Join(sourceDir, "profiles", profile.ID))
			if err != nil || !valid || policy.Family != "regular" || policy.KeychainMode != "system" {
				t.Fatalf("source must have a valid recorded regular/system policy: valid=%v family=%q keychain=%q err=%v", valid, policy.Family, policy.KeychainMode, err)
			}
			writer, err := source.PrepareArchiveWriter(context.Background(), profile.ID, "synthetic-archive-passphrase", false, adminPrincipal)
			if err != nil {
				t.Fatalf("export regular saved profile: %v", err)
			}
			archivePath := filepath.Join(t.TempDir(), "synthetic.aperture.zip")
			archive, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			writeErr := writer(archive)
			closeErr := archive.Close()
			if writeErr != nil {
				t.Fatal(writeErr)
			}
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			destinationDir := t.TempDir()
			destination, err := workspace.New(destinationDir, browser.New(destinationDir))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := destination.Close(); err != nil {
					t.Error(err)
				}
			}()
			imported, _, err := destination.ImportArchiveFile(context.Background(), archivePath, "synthetic-archive-passphrase", adminPrincipal)
			if err != nil {
				t.Fatalf("import known regular/system archive: %v", err)
			}
			reopened, err := destination.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: imported.ID, Display: domain.DisplayHeadless}, human)
			if err != nil {
				t.Fatalf("reopen imported saved profile: %v", err)
			}
			checked := run(t, destination, domain.Command{Type: "session.evaluate", SessionID: reopened.Data.Session.ID, RequestID: "verify-storage", Expression: `localStorage.getItem("portable-fixture")`}, human)
			if checked.Data.Evaluation == nil || string(checked.Data.Evaluation.Value) != `"saved-local-value"` {
				t.Fatal("portable localStorage was not preserved")
			}
			if portableCookie {
				checked := run(t, destination, domain.Command{Type: "session.evaluate", SessionID: reopened.Data.Session.ID, RequestID: "verify-cookie", Expression: `document.cookie.includes("portable_fixture=synthetic")`}, human)
				if checked.Data.Evaluation == nil || string(checked.Data.Evaluation.Value) != "true" {
					t.Fatal("synthetic portable cookie was not restored")
				}
			}
			run(t, destination, domain.Command{Type: "session.stop", SessionID: reopened.Data.Session.ID}, human)
		})
	}
}
