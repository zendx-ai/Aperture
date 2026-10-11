package browser

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

// This is reserved for the parent's approved visible batch, never an
// implementer run or the parent's ordinary headless suite.
func TestBackgroundPageSelectionDoesNotActivateNativeWindow(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("APERTURE_TEST_DISPLAY_VISIBLE") != "1" {
		t.Skip("requires the approved macOS visible batch")
	}
	requireNativeChrome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	front := func() string {
		data, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", `ObjC.import('AppKit');ObjC.unwrap($.NSWorkspace.sharedWorkspace.frontmostApplication.localizedName)`).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	initial := front()
	if strings.Contains(initial, "Chrome") || strings.Contains(initial, "Chromium") {
		t.Skip("the visible batch must start with another application frontmost")
	}
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, first, err := startSession(t, root, ctx, "background-selection", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 720}}, func(in *domain.RuntimeLaunch) { in.Display = domain.DisplayBackground })
	if err != nil {
		t.Fatal(err)
	}
	if front() != initial {
		t.Fatal("background launch activated Chrome")
	}
	if err = r.Act(ctx, "background-selection", domain.BrowserAction{Type: "newPage", URL: "about:blank"}); err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, "background-selection", domain.BrowserAction{Type: "switchPage", PageID: *first.ActivePageID}); err != nil {
		t.Fatal(err)
	}
	if front() != initial {
		t.Fatal("background page selection activated Chrome")
	}
	shown, err := r.Show(ctx, "background-selection")
	if err != nil {
		t.Fatal(err)
	}
	if shown.Geometry == nil || !shown.Geometry.Verified {
		t.Fatalf("Show lost corrected geometry: %+v", shown.Geometry)
	}
	if name := front(); !strings.Contains(name, "Chrome") && !strings.Contains(name, "Chromium") {
		t.Fatalf("Show did not activate the native window: %s", name)
	}
}
