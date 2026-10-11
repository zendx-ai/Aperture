package browser_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
)

func TestRealNativeControllerPreservesPageIdentity(t *testing.T) {
	root := t.TempDir()
	r := browser.New(root)
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("close native browser runtime: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	engines, err := r.Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	available := false
	for _, engine := range engines {
		if engine.ID == "chromium" {
			available = engine.Available
		}
	}
	if !available {
		t.Skip("native Chrome unavailable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`<!doctype html>
<meta charset="utf-8"><title>Owned native identity fixture</title>
<body><pre id="identity"></pre><script>
document.getElementById('identity').textContent = JSON.stringify({
  userAgent: navigator.userAgent,
  platform: navigator.platform
});
</script></body>`))
	}))
	defer server.Close()
	for _, name := range []string{"profile", "artifacts", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const sessionID = "native-page-identity"
	info, err := r.Launch(ctx, domain.RuntimeLaunch{
		SessionID: sessionID,
		Profile: domain.Profile{
			Engine: "chromium", Locale: "en-US", Timezone: "UTC",
			Viewport:    domain.Viewport{Width: 900, Height: 700},
			Interaction: "instant", StartURL: server.URL,
		},
		DataDir: filepath.Join(root, "profile"), Display: domain.DisplayHeadless,
		ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"),
	})
	if err != nil {
		t.Fatal(err)
	}
	observation, err := r.Observe(ctx, sessionID, "")
	if err != nil {
		t.Fatal(err)
	}
	if observation.Title != "Owned native identity fixture" {
		t.Fatalf("expected the owned identity page, got %+v", observation)
	}
	var identity struct {
		UserAgent string `json:"userAgent"`
		Platform  string `json:"platform"`
	}
	if err := json.Unmarshal([]byte(observation.Text), &identity); err != nil {
		t.Fatalf("identity missing from public page observation %q: %v", observation.Text, err)
	}
	// RuntimeSessionInfo.Version comes from Browser.getVersion. Reduced native
	// UAs may zero minor/build fields, but their major must match that browser.
	versionPattern := regexp.MustCompile(`(?:HeadlessChrome|Chrome|Chromium)/([0-9]+)\.`)
	browserVersion := versionPattern.FindStringSubmatch(info.Version)
	pageVersion := versionPattern.FindStringSubmatch(identity.UserAgent)
	if len(browserVersion) != 2 || len(pageVersion) != 2 || browserVersion[1] != pageVersion[1] {
		t.Fatalf("controller changed native page identity: CDP browser version %q, page UA %q", info.Version, identity.UserAgent)
	}
	platformMatches := false
	switch runtime.GOOS {
	case "darwin":
		platformMatches = identity.Platform == "MacIntel" && strings.Contains(identity.UserAgent, "Macintosh")
	case "windows":
		platformMatches = identity.Platform == "Win32" && strings.Contains(identity.UserAgent, "Windows NT")
	case "linux":
		platformMatches = strings.HasPrefix(identity.Platform, "Linux") && strings.Contains(identity.UserAgent, "Linux")
	default:
		t.Fatalf("native identity expectation is undefined for %s", runtime.GOOS)
	}
	if !platformMatches {
		t.Fatalf("controller changed the %s host platform: %+v", runtime.GOOS, identity)
	}
	if _, err := r.Stop(ctx, sessionID); err != nil {
		t.Fatalf("stop native identity fixture: %v", err)
	}
	t.Logf("verified public page identity against %s on %s: UA=%q platform=%q", info.Version, runtime.GOOS, identity.UserAgent, identity.Platform)
}
