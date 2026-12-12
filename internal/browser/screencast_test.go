package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestScreencastHeadlessDPRScrollResizeDragIMENavAndRecording(t *testing.T) {
	if testing.Short() {
		t.Skip("real browser test")
	}
	t.Setenv("APERTURE_TEST_DISPLAY", "headless")

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html>
<html><body style="margin:0;height:2200px;font-family:sans-serif">
  <div id="topbox" style="position:fixed;left:10px;top:10px;width:120px;height:40px;background:#cde">
    <textarea id="imebox" style="width:110px;height:32px"></textarea>
  </div>
  <button id="scrollbtn" style="position:absolute;left:80px;top:620px;width:140px;height:48px"
    onclick="window.__clicks.push('scrollbtn'); this.dataset.clicked='1'">Scrolled Btn</button>
  <div id="dragzone" style="position:fixed;left:180px;top:20px;width:120px;height:60px;background:#eec"></div>
  <script>
    window.__clicks = [];
    window.__events = [];
    window.__compositions = [];
    const ime = document.getElementById('imebox');
    ime.addEventListener('compositionstart', () => window.__compositions.push('start'));
    ime.addEventListener('compositionupdate', (e) => window.__compositions.push('update:' + e.data));
    ime.addEventListener('compositionend', (e) => window.__compositions.push('end:' + e.data));
    window.addEventListener('mousedown', (e) => window.__events.push('down:' + e.button));
    window.addEventListener('mousemove', (e) => { if (e.buttons) window.__events.push('move:' + Math.round(e.clientX)); });
    window.addEventListener('mouseup', (e) => window.__events.push('up:' + e.button));
    window.addEventListener('keydown', (e) => window.__events.push('keydown:' + e.key));
    window.addEventListener('keyup', (e) => window.__events.push('keyup:' + e.key));
  </script>
</body></html>`))
	})
	mux.HandleFunc("/page2", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body><h1 id="p2">Page Two</h1><div id="pulse">0</div><script>setInterval(() => { document.getElementById('pulse').textContent = String(Date.now()); }, 60);</script></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	root := t.TempDir()
	sid := "ses_sc_test"
	ctx := domain.HumanInputContext(context.Background())
	rt, _, err := startSession(t, root, ctx, sid, domain.Profile{
		ID:          "p_sc",
		Name:        "Screencast",
		Engine:      "chromium",
		Interaction: "instant",
		StartURL:    srv.URL + "/",
		Viewport:    domain.Viewport{Width: 800, Height: 600},
	})
	if err != nil {
		t.Fatalf("startSession: %v", err)
	}
	defer rt.Close()

	frames, stopSC, err := rt.StartScreencast(ctx, sid, []string{srv.URL})
	if err != nil {
		t.Fatalf("StartScreencast: %v", err)
	}
	defer stopSC()

	nextMatchingFrame := func(pred func(domain.ScreencastFrame) bool) domain.ScreencastFrame {
		t.Helper()
		deadline := time.After(6 * time.Second)
		var last domain.ScreencastFrame
		count := 0
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatalf("screencast channel closed unexpectedly after %d frames (last=%dx%d dpr=%.2f scrollY=%.1f)", count, last.Width, last.Height, last.DeviceScaleFactor, last.ScrollY)
				}
				last = f
				count++
				if pred(f) {
					return f
				}
			case <-deadline:
				t.Fatalf("timed out waiting for matching screencast frame after %d frames (last=%dx%d dpr=%.2f scrollY=%.1f doc=%s)", count, last.Width, last.Height, last.DeviceScaleFactor, last.ScrollY, last.DocKey)
			}
		}
	}

	s, _ := rt.get(sid)
	p, _ := s.current("")

	// 1. Scroll page and trigger repaint -> map click at DPR=1 onto #scrollbtn.
	if _, err := p.page.Eval(`() => { window.scrollTo(0, 500); document.body.style.background='#fafafa'; }`); err != nil {
		t.Fatal(err)
	}
	f1 := nextMatchingFrame(func(f domain.ScreencastFrame) bool { return f.ScrollY >= 400 && f.Width > 0 })
	btnRect := p.page.MustEval(`() => { const r = document.getElementById('scrollbtn').getBoundingClientRect(); return {x: r.left + r.width/2, y: r.top + r.height/2}; }`)
	bx := btnRect.Get("x").Num()
	by := btnRect.Get("y").Num()

	for _, typ := range []string{"mouseDown", "mouseUp"} {
		if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
			Type: typ, PageID: f1.PageID, DocKey: f1.DocKey, FrameID: f1.FrameID, Width: f1.Width, Height: f1.Height,
			X: bx, Y: by, Button: "left", Buttons: 1, ClickCount: 1,
		}); err != nil {
			t.Fatalf("%s at DPR=1: %v", typ, err)
		}
	}
	if clicked := p.page.MustEval(`() => document.getElementById('scrollbtn').dataset.clicked || ''`).Str(); clicked != "1" {
		t.Fatalf("scrolled button click missed at (%.1f, %.1f): dataset.clicked=%q", bx, by, clicked)
	}

	// 2. Switch to DPR 2 and resized viewport -> stale frame must reject, new frame must map clicks accurately!
	if err := (proto.EmulationSetDeviceMetricsOverride{Width: 640, Height: 480, DeviceScaleFactor: 2}).Call(p.page); err != nil {
		t.Fatal(err)
	}
	_, _ = p.page.Eval(`() => { document.body.style.background = '#f0f0f0'; }`)
	f2 := nextMatchingFrame(func(f domain.ScreencastFrame) bool {
		return f.Width == 640 && f.Height == 480 && f.DeviceScaleFactor == 2
	})

	// Old frame size must be rejected cleanly!
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseDown", PageID: f1.PageID, DocKey: f1.DocKey, FrameID: f1.FrameID, Width: f1.Width, Height: f1.Height, X: 20, Y: 20, Button: "left",
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "navigated") {
		t.Fatalf("expected stale resize rejection, got %v", err)
	}

	// Focus textarea via DPR=2 frame click and commit IME text.
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseDown", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 45, Y: 22, Button: "left", Buttons: 1, ClickCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseUp", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 45, Y: 22, Button: "left", ClickCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "imeSetComposition", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, Text: "zh", SelectionStart: 2, SelectionEnd: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "imeCommit", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, Text: "中文",
	}); err != nil {
		t.Fatal(err)
	}
	if got := p.page.MustEval(`() => document.getElementById('imebox').value`).Str(); !strings.Contains(got, "中文") {
		t.Fatalf("expected IME committed text in textarea, got %q", got)
	}

	// 3. Start drag + held Shift + active IME composition -> ReleaseScreencastInputs must release all cleanly!
	_ = rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseDown", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 200, Y: 35, Button: "left", Buttons: 1,
	})
	_ = rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseMove", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 240, Y: 40, Buttons: 1,
	})
	_ = rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "keyDown", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, Key: "Shift", Code: "ShiftLeft", KeyCode: 16, Modifiers: 8,
	})
	_ = rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "imeSetComposition", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, Text: "pre", SelectionStart: 3, SelectionEnd: 3,
	})
	rt.ReleaseScreencastInputs(sid)
	eventsJoined := p.page.MustEval(`() => window.__events.join('|')`).Str()
	if !strings.Contains(eventsJoined, "up:0") || !strings.Contains(eventsJoined, "keyup:Shift") {
		t.Fatalf("expected ReleaseScreencastInputs to emit mouseup and keyup, got %q", eventsJoined)
	}

	// 4. Simultaneous recording stays compatible if ffmpeg is available.
	if ffmpegBinary() != "" {
		if _, err := rt.Record(ctx, sid, true); err != nil {
			t.Fatalf("Record start during screencast failed: %v", err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for s.recorder != nil && s.recorder.frames.Load() < 2 && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
		}
		recArt, err := rt.Record(ctx, sid, false)
		if err != nil || recArt == nil || recArt.Bytes == 0 {
			t.Fatalf("Record stop during screencast failed: art=%+v err=%v", recArt, err)
		}
		_, _ = p.page.Eval(`() => { document.body.style.background = '#e0e0e0'; }`)
		_ = nextMatchingFrame(func(domain.ScreencastFrame) bool { return true })
	}

	// Drain any queued frames prior to navigation.
	for len(frames) > 0 {
		<-frames
	}

	// 5. Navigate to /page2 cleanly without manual screenshots and verify prior docKey rejects.
	if err := rt.Act(ctx, sid, domain.BrowserAction{Type: "navigate", URL: srv.URL + "/page2"}); err != nil {
		t.Fatalf("navigate failed: %v", err)
	}
	fNav := nextMatchingFrame(func(f domain.ScreencastFrame) bool { return f.DocKey != f2.DocKey })
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseDown", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 10, Y: 10, Button: "left",
	}); err == nil {
		t.Fatal("expected pre-navigation frame input to be rejected")
	}
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseDown", PageID: fNav.PageID, DocKey: fNav.DocKey, FrameID: fNav.FrameID, Width: fNav.Width, Height: fNav.Height, X: 10, Y: 10, Button: "left",
	}); err != nil {
		t.Fatalf("expected post-navigation frame input to succeed: %v", err)
	}

	// 6. Switch tab (newPage) -> prior tab pageId must be rejected and new tab frames stream!
	if err := rt.Act(ctx, sid, domain.BrowserAction{Type: "newPage", URL: srv.URL + "/page2"}); err != nil {
		t.Fatalf("newPage failed: %v", err)
	}
	fTab := nextMatchingFrame(func(f domain.ScreencastFrame) bool { return f.PageID != fNav.PageID })
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseUp", PageID: fNav.PageID, DocKey: fNav.DocKey, FrameID: fNav.FrameID, Width: fNav.Width, Height: fNav.Height, X: 10, Y: 10, Button: "left",
	}); err == nil {
		t.Fatal("expected prior-tab frame input to be rejected after tab switch")
	}
	if err := rt.ScreencastInput(ctx, sid, []string{srv.URL}, domain.ScreencastInput{
		Type: "mouseUp", PageID: fTab.PageID, DocKey: fTab.DocKey, FrameID: fTab.FrameID, Width: fTab.Width, Height: fTab.Height, X: 10, Y: 10, Button: "left",
	}); err != nil {
		t.Fatalf("expected new-tab input to succeed: %v", err)
	}

	// 7. Enforce allowedOrigins rejection on out-of-scope input/capture.
	if err := rt.ScreencastInput(ctx, sid, []string{fmt.Sprintf("https://other-%d.example", time.Now().UnixNano())}, domain.ScreencastInput{
		Type: "mouseUp", PageID: fTab.PageID, DocKey: fTab.DocKey, FrameID: fTab.FrameID, Width: fTab.Width, Height: fTab.Height, X: 10, Y: 10, Button: "left",
	}); err == nil {
		t.Fatal("expected origin restriction rejection")
	}
}
