package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

func TestDescribeCanvasModeTruthful(t *testing.T) {
	if got := domain.EngineKind("chromium").DescribeCanvasMode(42); got != "Host default" {
		t.Fatalf("chromium canvas mode = %q", got)
	}
	if got := domain.EngineKind("native-fingerprint").DescribeCanvasMode(42); got != "Seeded text variation (42)" {
		t.Fatalf("native-fingerprint canvas mode = %q", got)
	}
	got := domain.EngineKind("fingerprint").DescribeCanvasMode(42)
	if strings.Contains(strings.ToLower(got), "seeded") || !strings.Contains(got, "disable-spoofing=canvas") {
		t.Fatalf("fingerprint canvas mode = %q, must report disabled canvas spoofing", got)
	}
}

func TestNativeLauncherWebdriverFlagsByDisplay(t *testing.T) {
	for _, display := range []domain.DisplayMode{domain.DisplayHeadless, domain.DisplayWindow, domain.DisplayBackground} {
		t.Run(string(display), func(t *testing.T) {
			in := domain.RuntimeLaunch{
				Display: display,
				DataDir: t.TempDir(),
				Profile: domain.Profile{Engine: "chromium", Viewport: domain.Viewport{Width: 1280, Height: 720}},
			}
			cfg, err := nativeLauncher(context.Background(), nativeProfilePolicy{Family: "chromium", Executable: "/unused/chrome"}, in, defaultDisplay(), "")
			if err != nil {
				t.Fatal(err)
			}
			args := cfg.FormatArgs()
			var debugPort string
			var blinkDisable bool
			for _, arg := range args {
				if v, ok := strings.CutPrefix(arg, "--remote-debugging-port="); ok {
					debugPort = v
				}
				if strings.HasPrefix(arg, "--disable-blink-features=") && strings.Contains(arg, "AutomationControlled") {
					blinkDisable = true
				}
			}
			if display == domain.DisplayHeadless {
				if debugPort != "0" || !blinkDisable {
					t.Fatalf("headless args missing webdriver hardening: port=%q blink=%v args=%v", debugPort, blinkDisable, args)
				}
				return
			}
			port, err := strconv.Atoi(debugPort)
			if err != nil || port <= 0 || blinkDisable {
				t.Fatalf("headed display %s must use non-zero port without bad-flag blink switch: port=%q blink=%v args=%v", display, debugPort, blinkDisable, args)
			}
		})
	}
}

func TestVerifyIdentityIsolatedWorldAndPreResumeWorker(t *testing.T) {
	t.Run("page_requires_isolated_world", func(t *testing.T) {
		var evalCtxID proto.RuntimeExecutionContextID
		peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
			switch method {
			case "Page.getFrameTree":
				return []byte(`{"frameTree":{"frame":{"id":"frame-1","url":"https://example.test/"}}}`), nil
			case "Page.createIsolatedWorld":
				return []byte(`{"executionContextId":99}`), nil
			case "Runtime.evaluate":
				req, _ := params.(proto.RuntimeEvaluate)
				evalCtxID = req.ContextID
				return []byte(`{"result":{"type":"object","value":{"timezone":"UTC","locale":"en-US","expectedLocale":"en-US"}}}`), nil
			}
			return []byte(`{}`), nil
		}}
		s, target := coordinatorFixture(t, peer, "page", "https://example.test/")
		if err := s.verifyIdentity(targetSession{s, target.session, context.Background()}, "page"); err != nil {
			t.Fatalf("verifyIdentity(page) unexpected error: %v", err)
		}
		if evalCtxID != 99 {
			t.Fatalf("verifyIdentity(page) evaluated in context %d, want isolated world 99", evalCtxID)
		}
	})

	t.Run("iframe_fails_without_isolated_world", func(t *testing.T) {
		peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
			if method == "Page.getFrameTree" {
				return []byte(`{}`), nil
			}
			if method == "Runtime.evaluate" {
				t.Fatal("verifyIdentity fell back to main world after frame tree failure")
			}
			return []byte(`{}`), nil
		}}
		s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
		if err := s.verifyIdentity(targetSession{s, target.session, context.Background()}, "iframe"); err == nil {
			t.Fatal("expected error when frame tree unavailable on iframe")
		}
	})

	t.Run("dedicated_worker_pre_resume_timeout_falls_back_to_post_resume", func(t *testing.T) {
		var calls atomic.Int32
		peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
			if method == "Runtime.evaluate" {
				n := calls.Add(1)
				if n == 1 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return []byte(`{"result":{"type":"object","value":{"timezone":"UTC","locale":"en-US","expectedLocale":"en-US","hc":4}}}`), nil
			}
			return []byte(`{}`), nil
		}}
		s, target := coordinatorFixture(t, peer, "worker", "https://example.test/worker.js")
		target.waiting = true
		s.configureTarget(context.Background(), target)
		if calls.Load() != 2 {
			t.Fatalf("expected 2 Runtime.evaluate attempts (pre-resume timeout + post-resume), got %d", calls.Load())
		}
		if len(s.coverage.Gaps) != 0 {
			t.Fatalf("expected clean fallback with zero gaps after post-resume verify, got %+v", s.coverage.Gaps)
		}
	})

	t.Run("same_class_hc_mismatch_and_worker_override_gap", func(t *testing.T) {
		peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
			switch method {
			case "Emulation.setHardwareConcurrencyOverride":
				return nil, fmt.Errorf("override unsupported")
			case "Runtime.evaluate":
				return []byte(`{"result":{"type":"object","value":{"timezone":"UTC","locale":"en-US","expectedLocale":"en-US","hc":999}}}`), nil
			}
			return []byte(`{}`), nil
		}}
		s, target := coordinatorFixture(t, peer, "worker", "https://example.test/worker.js")
		s.input.Profile.Engine = "chromium"
		s.input.Profile.HardwareMode = domain.HardwareSameClass
		s.input.Profile.Seed = 4242
		collect := s.sendWorkerIdentity(targetSession{s, target.session, context.Background()})
		if err := collect(context.Background()); err == nil {
			t.Fatal("expected worker hardware_concurrency override error, got nil")
		}
		if err := s.verifyIdentity(targetSession{s, target.session, context.Background()}, "worker"); err == nil {
			t.Fatal("expected worker hardware_concurrency verification mismatch error, got nil")
		}
	})

	t.Run("page_and_iframe_override_preserve_hardware_concurrency_field", func(t *testing.T) {
		for _, kind := range []proto.TargetTargetInfoType{"page", "iframe"} {
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
				if method == "Emulation.setHardwareConcurrencyOverride" {
					return nil, fmt.Errorf("override unsupported")
				}
				return []byte(`{}`), nil
			}}
			s, target := coordinatorFixture(t, peer, string(kind), "https://example.test/")
			s.input.Profile.Engine = "chromium"
			s.input.Profile.HardwareMode = domain.HardwareSameClass
			s.input.Profile.Seed = 4242
			err := s.sendIdentityOverrides(targetSession{s, target.session, context.Background()}, kind)(context.Background())
			var idErr *identityError
			if !errors.As(err, &idErr) || idErr.field != "hardware_concurrency" || idErr.reason != "override_failed" {
				t.Fatalf("%s: expected identityError(hardware_concurrency, override_failed), got %#v", kind, err)
			}
		}
	})
}

type eventFeedPeer struct {
	events chan *cdp.Event
}

func (p *eventFeedPeer) Event() <-chan *cdp.Event { return p.events }
func (p *eventFeedPeer) Call(_ context.Context, _, method string, _ any) ([]byte, error) {
	if method == "Target.attachToTarget" {
		return []byte(`{"sessionId":"top-sess"}`), nil
	}
	return []byte(`{}`), nil
}

func TestPageStateTopLoaderScopedToPageSession(t *testing.T) {
	feed := &eventFeedPeer{events: make(chan *cdp.Event, 4)}
	b := rod.New().NoDefaultDevice().Monitor("").ControlURL("").Client(feed)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	s := &running{browser: b, input: domain.RuntimeLaunch{}}
	page, err := b.PageFromTarget("top-target")
	if err != nil {
		t.Fatal(err)
	}
	p := &pageState{
		id:            "p1",
		owner:         s,
		page:          page,
		documents:     map[proto.PageFrameID]frameDocument{},
		pageEnabled:   map[proto.TargetSessionID]bool{page.SessionID: true},
		lastTopLoader: "L-top",
		topFrame:      "top-frame",
	}
	p.attachLocator(s)
	defer p.clearRefs()

	foreignRaw, _ := json.Marshal(proto.PageFrameNavigated{
		Frame: &proto.PageFrame{ID: "child-root", ParentID: "", LoaderID: "L-foreign"},
	})
	feed.events <- &cdp.Event{SessionID: "foreign-session", Method: "Page.frameNavigated", Params: foreignRaw}

	ownSameDoc, _ := json.Marshal(proto.PageNavigatedWithinDocument{
		FrameID: "top-frame",
		URL:     "https://example.test/#hash",
	})
	feed.events <- &cdp.Event{SessionID: string(page.SessionID), Method: "Page.navigatedWithinDocument", Params: ownSameDoc}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p.topNavCounter() >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if p.topNavCounter() != 1 {
		t.Fatalf("expected own navigatedWithinDocument to advance topNavCounter, got %d", p.topNavCounter())
	}
	p.mu.Lock()
	got := p.lastTopLoader
	p.mu.Unlock()
	if got != "L-top" {
		t.Fatalf("foreign session overwrote lastTopLoader: got %q, want L-top", got)
	}
}

func TestHardeningHeadlessWebdriverAndHostileHooks(t *testing.T) {
	var pageCalls atomic.Int32
	var slowNext atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/slow":
			if slowNext.Load() {
				time.Sleep(150 * time.Millisecond)
			}
			_, _ = fmt.Fprint(w, `<!doctype html><title>Page Two</title><p data-record>Second Page</p>`)
		case "/second":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Second</title><main><p data-record>Alpha</p></main><a href="/third">Next</a>`)
		case "/frame1":
			_, _ = fmt.Fprint(w, `<!doctype html><p id="fp">Frame One</p>`)
		case "/frame2":
			_, _ = fmt.Fprint(w, `<!doctype html><p id="fp">Frame Two</p>`)
		case "/iframed":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Iframed</title><iframe id="child" src="/frame1"></iframe>`)
		default:
			calls := pageCalls.Add(1)
			_, _ = fmt.Fprintf(w, `<!doctype html><title>Hooked %d</title>
<script>
Intl.DateTimeFormat = function() { throw new Error("hooked Intl"); };
JSON.stringify = function() { return "{}"; };
History.prototype.back = function() { window.__hookedBack = true; };
History.prototype.forward = function() { window.__hookedForward = true; };
</script>
<main><p id="rec" data-record>Record %d</p></main>
<div id="info"></div>
<script>
document.getElementById("info").textContent = JSON.stringify ? ("wd=" + navigator.webdriver + ",fine=" + matchMedia("(pointer: fine)").matches + ",hover=" + matchMedia("(hover: hover)").matches) : "ok";
window.__wd = navigator.webdriver;
window.__fine = matchMedia("(pointer: fine)").matches;
window.__hover = matchMedia("(hover: hover)").matches;
window.__load = %d;
</script>`, calls, calls, calls)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r := New(t.TempDir())
	defer r.Close()

	in := domain.RuntimeLaunch{
		SessionID:   "hardening-test",
		Display:     domain.DisplayHeadless,
		DataDir:     t.TempDir(),
		UploadDir:   t.TempDir(),
		ArtifactDir: t.TempDir(),
		Profile: domain.Profile{
			ID:       "p-hard",
			Engine:   "chromium",
			Locale:   "en-US",
			Timezone: "UTC",
			Viewport: domain.Viewport{Width: 1280, Height: 720},
			Seed:     77,
			StartURL: srv.URL + "/",
		},
	}
	info, err := r.Launch(ctx, in)
	if err != nil {
		t.Fatalf("Launch failed despite isolated verifyIdentity: %v", err)
	}
	defer func() { _, _ = r.Stop(context.Background(), in.SessionID) }()
	if info.Geometry == nil || !info.Geometry.Verified || info.Geometry.Observed.InnerWidth != 1280 {
		t.Fatalf("isolated geometry verification failed: %+v", info.Geometry)
	}

	idRep, err := r.Identity(ctx, in.SessionID)
	if err != nil {
		t.Fatalf("Identity failed on hooked page: %v", err)
	}
	if idRep.Webdriver == nil || idRep.Webdriver.Value {
		t.Fatalf("expected navigator.webdriver === false in headless, got %+v", idRep.Webdriver)
	}
	if idRep.Timezone.Value != "UTC" || !strings.HasPrefix(idRep.Language.Value, "en") {
		t.Fatalf("isolated identity read wrong tz/lang: tz=%q lang=%q", idRep.Timezone.Value, idRep.Language.Value)
	}

	// Verify (pointer: fine) and (hover: hover) on headless macOS.
	evalRes, err := r.Evaluate(ctx, in.SessionID, domain.EvaluateInput{
		Expression: `({wd: navigator.webdriver, fine: matchMedia('(pointer: fine)').matches, hover: matchMedia('(hover: hover)').matches})`,
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	var envCheck struct {
		WD    bool `json:"wd"`
		Fine  bool `json:"fine"`
		Hover bool `json:"hover"`
	}
	if err := json.Unmarshal(evalRes.Value, &envCheck); err != nil {
		t.Fatalf("unmarshal env check: %v", err)
	}
	if envCheck.WD || !envCheck.Fine || !envCheck.Hover {
		t.Fatalf("unexpected headless traits: %+v", envCheck)
	}

	// Verify isolated Extract succeeds on the hooked page.
	capture, err := r.Extract(ctx, in.SessionID, domain.ExtractInput{Selector: "#rec"})
	if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "Record 1" {
		t.Fatalf("isolated Extract failed: err=%v recs=%+v", err, capture.Records)
	}

	// Initial openPage leaves about:blank at history index 0 before navigating to StartURL:
	// first back returns to about:blank, second back at index 0 must fail cleanly without dispatching.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "back"}); err != nil {
		t.Fatalf("first back to initial about:blank failed: %v", err)
	}
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "back"}); err == nil {
		t.Fatal("expected back at history start (index 0) to fail")
	}
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "forward"}); err != nil {
		t.Fatalf("forward from initial about:blank failed: %v", err)
	}
	capture, err = r.Extract(ctx, in.SessionID, domain.ExtractInput{Selector: "#rec"})
	if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "Record 1" {
		t.Fatalf("forward back to start page failed: err=%v recs=%+v", err, capture.Records)
	}

	// Reload uses CDP Page.reload despite hooked globals.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "reload"}); err != nil {
		t.Fatalf("CDP reload failed: %v", err)
	}
	capture, err = r.Extract(ctx, in.SessionID, domain.ExtractInput{Selector: "#rec"})
	if err != nil || len(capture.Records) != 1 || !strings.HasPrefix(capture.Records[0].Text, "Record ") {
		t.Fatalf("reload did not load fresh document: err=%v recs=%+v", err, capture.Records)
	}

	// Navigate -> /second -> delayed /slow? check slow history back/forward commit wait.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "navigate", URL: srv.URL + "/second"}); err != nil {
		t.Fatalf("navigate failed: %v", err)
	}
	slowNext.Store(true)
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "navigate", URL: srv.URL + "/slow"}); err != nil {
		t.Fatalf("navigate /slow failed: %v", err)
	}
	// Go back to /second despite hooked History.prototype.back.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "back"}); err != nil {
		t.Fatalf("CDP back failed: %v", err)
	}
	ob, err := r.Observe(ctx, in.SessionID, "")
	if err != nil || !strings.Contains(ob.Text, "Alpha") {
		t.Fatalf("CDP back did not land on /second: err=%v text=%q", err, ob.Text)
	}
	// Go forward to delayed /slow; must wait for commit rather than returning on /second.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "forward"}); err != nil {
		t.Fatalf("CDP forward failed: %v", err)
	}
	ob, err = r.Observe(ctx, in.SessionID, "")
	if err != nil || !strings.Contains(ob.Text, "Second Page") {
		t.Fatalf("CDP forward returned stale document instead of /slow: err=%v url=%q text=%q", err, ob.URL, ob.Text)
	}

	// Same-document pushState back/forward must settle quickly without 15s timeout.
	_, err = r.Evaluate(ctx, in.SessionID, domain.EvaluateInput{
		World:      domain.WorldPage,
		Expression: `history.pushState({step:2}, "", "/slow#step2")`,
	})
	if err != nil {
		t.Fatalf("pushState failed: %v", err)
	}
	started := time.Now()
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "back"}); err != nil {
		t.Fatalf("same-doc back failed: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("same-doc back took too long (%s), likely missed navigatedWithinDocument", elapsed)
	}

	// Iframe-only history navigation must settle quickly when traversing back/forward inside child frames.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "navigate", URL: srv.URL + "/iframed"}); err != nil {
		t.Fatalf("navigate /iframed failed: %v", err)
	}
	_, err = r.Evaluate(ctx, in.SessionID, domain.EvaluateInput{
		World:      domain.WorldPage,
		Expression: `new Promise(res => { const f = document.getElementById('child'); f.onload = () => res(true); f.contentWindow.location.href = '/frame2'; })`,
	})
	if err != nil {
		t.Fatalf("iframe child navigation failed: %v", err)
	}
	iframeStart := time.Now()
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "back"}); err != nil {
		t.Fatalf("iframe-only CDP back failed: %v", err)
	}
	if elapsed := time.Since(iframeStart); elapsed > 5*time.Second {
		t.Fatalf("iframe-only back stalled (%s)", elapsed)
	}
	vIframe, err := r.Verify(ctx, in.SessionID, domain.Verification{
		Selector: "#fp",
		Frames:   []string{"#child"},
		Text:     "Frame One",
	})
	if err != nil || !vIframe.Confirmed {
		t.Fatalf("iframe back did not restore Frame One: res=%+v err=%v", vIframe, err)
	}
}

func TestSameClassHardwareAndMotorPersonaUnits(t *testing.T) {
	host := max(1, runtime.NumCPU())
	for _, seed := range []int{1, 17, 4242, 9191, 999999} {
		hc := sameClassHardwareConcurrency(seed)
		if hc < 1 || hc > host {
			t.Fatalf("sameClassHardwareConcurrency(%d)=%d exceeded host CPUs %d", seed, hc, host)
		}
		vp := domain.Viewport{Width: 1280, Height: 720}
		disp := sameClassDisplay(seed, vp)
		if disp.Source != "same-class" || disp.WorkArea.Width < vp.Width || disp.WorkArea.Height < vp.Height {
			t.Fatalf("sameClassDisplay(%d) invalid for viewport %+v: %+v", seed, vp, disp)
		}
	}
	// Oversized custom viewport fallback must still contain the viewport.
	custom := domain.Viewport{Width: 3200, Height: 1800}
	if disp := sameClassDisplay(7, custom); disp.WorkArea.Width < custom.Width || disp.WorkArea.Height < custom.Height {
		t.Fatalf("oversized sameClassDisplay fallback too small: %+v", disp)
	}
	coh := evaluateLiveHardwareCoherence(
		domain.RuntimeLaunch{Profile: domain.Profile{Engine: "chromium", HardwareMode: domain.HardwareSameClass, Seed: 4242}},
		"MacIntel", "ANGLE", false, 2560, 1600, 2560, 1575, 1280, 720, 999, 8,
		[]domain.IdentityGap{{Context: "worker", Field: "hardware_concurrency", Reason: "override_failed"}},
	)
	if !strings.Contains(coh, "Contradictions:") || !strings.Contains(coh, "hardwareConcurrency 999 != expected 8") {
		t.Fatalf("expected contradiction message for mismatched HC + worker gap, got %q", coh)
	}

	// Asymmetric warp accelerates earlier than symmetric smootherstep while staying monotonic.
	prev := 0.0
	for i := 1; i <= 20; i++ {
		tNorm := float64(i) / 20.0
		v := warpAsymmetricProgress(tNorm, 0.72)
		if v < prev || v > 1.0001 {
			t.Fatalf("asymmetric warp not monotonic at %v: prev=%v cur=%v", tNorm, prev, v)
		}
		prev = v
	}
	if warpAsymmetricProgress(0.3, 0.72) <= (0.027 * (10 - 4.5 + 0.54)) {
		t.Fatal("expected asymmetric warp at t=0.3 to lead symmetric smootherstep")
	}
	if got := utf16Count("👋"); got != 2 {
		t.Fatalf("utf16Count emoji = %d, want 2", got)
	}
}

func TestSameClassHardwareAndHumanBehaviorLiveBrowser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<!doctype html><html><body style="margin:0;height:2200px">
<div id="box" style="margin:120px 0 0 220px;width:160px;height:40px;background:#ccc">Target</div>
<input id="pw" type="password" value="">
<textarea id="txt" style="margin-top:20px;width:280px;height:60px"></textarea>
<input id="ime" type="text" style="margin-top:20px;width:240px">
<input id="blurime" type="text" style="margin-top:20px;width:240px">
<input id="other" type="text" style="margin-top:20px;width:240px">
<button id="btn" style="margin-top:20px;width:90px;height:36px" onclick="window.__clicked=true">Go</button>
<script>
window.__moves = [];
window.__wheels = [];
window.__comp = 0;
window.addEventListener('mousemove', e => window.__moves.push({x:e.clientX, y:e.clientY}));
window.addEventListener('wheel', e => window.__wheels.push({x:e.clientX, y:e.clientY, dx:e.deltaX, dy:e.deltaY}));
document.getElementById('ime').addEventListener('compositionstart', () => window.__comp++);
document.getElementById('blurime').addEventListener('compositionstart', () => document.getElementById('other').focus());
</script></body></html>`)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r := New(t.TempDir())
	defer r.Close()

	in := domain.RuntimeLaunch{
		SessionID:   "human-hw-test",
		Display:     domain.DisplayHeadless,
		DataDir:     t.TempDir(),
		UploadDir:   t.TempDir(),
		ArtifactDir: t.TempDir(),
		Profile: domain.Profile{
			ID:           "p-hw-human",
			Engine:       "chromium",
			Locale:       "en-US",
			Timezone:     "UTC",
			Viewport:     domain.Viewport{Width: 1280, Height: 720},
			Seed:         4242,
			Interaction:  domain.InteractionMode("natural"),
			HardwareMode: domain.HardwareSameClass,
			BehaviorMode: domain.BehaviorHuman,
			StartURL:     srv.URL + "/",
		},
	}
	if _, err := r.Launch(ctx, in); err != nil {
		t.Fatalf("Launch failed: %v", err)
	}
	defer func() { _, _ = r.Stop(context.Background(), in.SessionID) }()

	// Verify HardwareMode same-class traits in Identity and live JS.
	idRep, err := r.Identity(ctx, in.SessionID)
	if err != nil {
		t.Fatalf("Identity failed: %v", err)
	}
	wantHC := sameClassHardwareConcurrency(4242)
	if idRep.HardwareConcurrency == nil || idRep.HardwareConcurrency.Value != wantHC {
		t.Fatalf("expected hardwareConcurrency=%d, got %+v", wantHC, idRep.HardwareConcurrency)
	}
	if idRep.HardwareMode == nil || !strings.Contains(idRep.HardwareMode.Value, "Same-class") {
		t.Fatalf("expected Same-class hardware mode description, got %+v", idRep.HardwareMode)
	}
	if idRep.HardwareCoherence == nil || !strings.Contains(idRep.HardwareCoherence.Value, "Aligned") {
		t.Fatalf("expected aligned coherence report, got %+v", idRep.HardwareCoherence)
	}

	// Verify scroll enters at viewport edge rather than (0,0).
	yDelta := 240.0
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "scroll", Y: &yDelta}); err != nil {
		t.Fatalf("human scroll failed: %v", err)
	}
	// Verify human click moves along multi-sample non-(0,0) path and triggers button.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "click", Selector: "#btn"}); err != nil {
		t.Fatalf("human click failed: %v", err)
	}
	// Verify non-ASCII triggers IME composition events and lands exact value.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "type", Selector: "#ime", Text: "中文"}); err != nil {
		t.Fatalf("human IME type failed: %v", err)
	}
	// Verify password input is never mutated by typo logic.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "type", Selector: "#pw", Text: "Sup3rSecr3t!"}); err != nil {
		t.Fatalf("human password type failed: %v", err)
	}
	// Verify long plain textarea fill works cleanly even with human typo eligibility.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "fill", Selector: "#txt", Text: "hello world human cadence check"}); err != nil {
		t.Fatalf("human textarea fill failed: %v", err)
	}

	// Verify IME blur during composition aborts cleanly without writing into the newly focused element.
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "type", Selector: "#blurime", Text: "汉"}); err == nil {
		t.Fatal("expected IME type to fail when compositionstart moves focus away")
	}

	ev, err := r.Evaluate(ctx, in.SessionID, domain.EvaluateInput{
		World: domain.WorldPage,
		Expression: `({
			clicked: Boolean(window.__clicked),
			moves: window.__moves.length,
			firstMove: window.__moves[0] || null,
			wheels: window.__wheels.length,
			firstWheel: window.__wheels[0] || null,
			comp: window.__comp,
			imeVal: document.getElementById('ime').value,
			otherVal: document.getElementById('other').value,
			pwVal: document.getElementById('pw').value,
			txtVal: document.getElementById('txt').value
		})`,
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	var out struct {
		Clicked    bool                    `json:"clicked"`
		Moves      int                     `json:"moves"`
		FirstMove  *struct{ X, Y float64 } `json:"firstMove"`
		Wheels     int                     `json:"wheels"`
		FirstWheel *struct{ X, Y float64 } `json:"firstWheel"`
		Comp       int                     `json:"comp"`
		ImeVal     string                  `json:"imeVal"`
		OtherVal   string                  `json:"otherVal"`
		PwVal      string                  `json:"pwVal"`
		TxtVal     string                  `json:"txtVal"`
	}
	if err := json.Unmarshal(ev.Value, &out); err != nil {
		t.Fatalf("unmarshal telemetry: %v", err)
	}
	if !out.Clicked || out.Moves < 4 || out.Wheels < 1 {
		t.Fatalf("human click/move/wheel telemetry incomplete: %+v", out)
	}
	if out.FirstWheel == nil || (out.FirstWheel.X == 0 && out.FirstWheel.Y == 0) {
		t.Fatalf("expected initial human scroll off (0,0) edge, got %+v", out.FirstWheel)
	}
	if out.Comp < 2 || out.ImeVal != "中文" {
		t.Fatalf("expected IME composition events (>=2) and value 中文, got comp=%d val=%q", out.Comp, out.ImeVal)
	}
	if out.OtherVal != "" {
		t.Fatalf("IME commit leaked into blurred target element: %q", out.OtherVal)
	}
	if out.PwVal != "Sup3rSecr3t!" || out.TxtVal != "hello world human cadence check" {
		t.Fatalf("unexpected field values: pw=%q txt=%q", out.PwVal, out.TxtVal)
	}
}
