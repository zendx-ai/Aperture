package browser

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func requireBackgroundDisplay(t *testing.T, ctx context.Context) string {
	t.Helper()
	if runtime.GOOS != "darwin" || os.Getenv("APERTURE_TEST_DISPLAY_VISIBLE") != "1" || os.Getenv("APERTURE_TEST_DISPLAY") == "headless" {
		t.Skip("requires the approved macOS visible batch")
	}
	requireNativeChrome(t)
	name := frontApplication(t, ctx)
	if strings.Contains(name, "Chrome") || strings.Contains(name, "Chromium") {
		t.Skip("the visible batch must start with another application frontmost")
	}
	return name
}

func frontApplication(t *testing.T, ctx context.Context) string {
	t.Helper()
	data, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", `ObjC.import('AppKit');ObjC.unwrap($.NSWorkspace.sharedWorkspace.frontmostApplication.localizedName)`).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// Place two test-owned browsers at the same coordinates. macOS chooses their
// order, so use the native window list to identify the one actually behind.
func backgroundTestWindow(t *testing.T, ctx context.Context, id, url string) (*Runtime, int) {
	t.Helper()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, id, domain.Profile{
		Engine: "chromium", Locale: "en-US", Timezone: "UTC", StartURL: url,
		Viewport: domain.Viewport{Width: 880, Height: 480},
	}, func(in *domain.RuntimeLaunch) { in.Display = domain.DisplayBackground })
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.current("")
	if err != nil {
		t.Fatal(err)
	}
	bounds := &proto.BrowserBounds{Left: new(60), Top: new(80), Width: new(960), Height: new(600)}
	if err := p.page.Context(ctx).SetWindow(bounds); err != nil {
		t.Fatal(err)
	}
	return r, s.launcher.PID()
}

func coveredWindowPID(t *testing.T, ctx context.Context, first, second int) int {
	t.Helper()
	// Core Graphics lists on-screen windows front to back. Inspect only
	// ownership and geometry, without taking a screenshot or reading titles.
	const script = `ObjC.import("CoreGraphics");
function run(args) {
 const pids = args.map(Number), own = [];
 const windows = ObjC.castRefToObject($.CGWindowListCopyWindowInfo($.kCGWindowListOptionOnScreenOnly, $.kCGNullWindowID));
 for (let i=0; i<windows.count; i++) {
   const w = windows.objectAtIndex(i), pid = w.objectForKey("kCGWindowOwnerPID").intValue;
   if (!pids.includes(pid) || w.objectForKey("kCGWindowLayer").intValue !== 0) continue;
   const b = ObjC.deepUnwrap(w.objectForKey("kCGWindowBounds"));
   if (b.Width >= 600 && b.Height >= 400 && w.objectForKey("kCGWindowAlpha").doubleValue === 1)
     own.push({pid, b});
 }
 if (own.length !== 2 || own[0].pid === own[1].pid) throw Error("Expected two test windows");
 const a = own[0].b, b = own[1].b;
 if (a.X > b.X || a.Y > b.Y || a.X+a.Width < b.X+b.Width || a.Y+a.Height < b.Y+b.Height)
   throw Error("Test window is not fully covered");
 return own[1].pid;
}`
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, strconv.Itoa(first), strconv.Itoa(second)).CombinedOutput()
	if err != nil {
		t.Fatalf("check Mac window order: %v: %s", err, out)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || (pid != first && pid != second) {
		t.Fatalf("invalid covered window owner: %q", out)
	}
	return pid
}

// A successful CDP dispatch alone does not establish that a covered window
// delivered the press to its new document. Check the actual page response.
func TestBackgroundWindowClickAfterNavigation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	front := requireBackgroundDisplay(t, ctx)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, `<!doctype html>
<input id="note"><button id="preview">Preview</button><output id="result">Ready</output>
<script>
 const events = [];
 for (const type of ["pointerdown", "pointerup", "click"]) {
   document.querySelector("#preview").addEventListener(type, () => {
     events.push(type);
     document.querySelector("#result").textContent =
       document.querySelector("#note").value + " " + events.join(" ");
   });
 }
</script>`)
	}))
	defer server.Close()
	r1, first := backgroundTestWindow(t, ctx, "first", server.URL)
	r2, second := backgroundTestWindow(t, ctx, "second", server.URL)
	covered := coveredWindowPID(t, ctx, first, second)
	r, id := r1, "first"
	if covered == second {
		r, id = r2, "second"
	}
	if frontApplication(t, ctx) != front {
		t.Fatal("background launch changed the front application")
	}
	for turn := range 5 {
		note := fmt.Sprintf("turn-%d", turn)
		for _, action := range []domain.BrowserAction{
			{Type: "navigate", URL: server.URL + "/" + note},
			{Type: "fill", Selector: "#note", Text: note},
			{Type: "click", Selector: "#preview"},
		} {
			if err := r.Act(ctx, id, action); err != nil {
				t.Fatalf("%s %s: %v", note, action.Type, err)
			}
		}
		got, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#result"})
		if err != nil || len(got.Records) != 1 || got.Records[0].Text != note+" pointerdown pointerup click" {
			t.Fatalf("%s did not receive exactly one click: %+v, %v", note, got.Records, err)
		}
		if coveredWindowPID(t, ctx, first, second) != covered || frontApplication(t, ctx) != front {
			t.Fatalf("%s changed the native window order or foreground app", note)
		}
	}
}

// This is reserved for the parent's approved visible batch, never an
// implementer run or the parent's ordinary headless suite.
func TestBackgroundPageSelectionDoesNotActivateNativeWindow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	front := func() string { return frontApplication(t, ctx) }
	initial := requireBackgroundDisplay(t, ctx)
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
