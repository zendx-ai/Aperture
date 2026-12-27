package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/coder/websocket"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

// This is a CDP boundary fixture. It never starts a browser or substitutes an
// internal module. Real-browser qualification remains in the integration suite.
type coordinatorPeer struct {
	calls []string
	call  func(context.Context, string, string, any) ([]byte, error)
}

func (p *coordinatorPeer) Event() <-chan *cdp.Event { return nil }

// send records a request when it is written; its reply is produced when awaited.
func (p *coordinatorPeer) send(session, method string, params any) func(context.Context) ([]byte, error) {
	p.calls = append(p.calls, method)
	return func(ctx context.Context) ([]byte, error) {
		if p.call != nil {
			return p.call(ctx, session, method, params)
		}
		return []byte(`{}`), nil
	}
}
func (p *coordinatorPeer) Call(ctx context.Context, session, method string, params any) ([]byte, error) {
	p.calls = append(p.calls, method)
	if p.call != nil {
		return p.call(ctx, session, method, params)
	}
	return []byte(`{}`), nil
}

func coordinatorFixture(t *testing.T, peer *coordinatorPeer, kind, url string) (*running, *coordinatedTarget) {
	t.Helper()
	b := rod.New().NoDefaultDevice().Monitor("").ControlURL("").Client(peer)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	s := &running{browser: b, input: domain.RuntimeLaunch{Profile: domain.Profile{Engine: "chromium", Timezone: "UTC", Locale: "en-US"}}, identity: &nativeIdentity{ua: "Chrome/154"}, targets: map[proto.TargetTargetID]*coordinatedTarget{}, targetSessions: map[proto.TargetSessionID]*coordinatedTarget{}, classifications: map[proto.TargetTargetID]bool{}, pages: map[string]*pageState{}, geometries: map[proto.TargetTargetID]domain.SessionGeometry{}, bootstrapReady: make(chan struct{}), identityReady: make(chan struct{})}
	s.sendCDP = peer.send
	close(s.bootstrapReady)
	close(s.identityReady)
	target := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "child", Type: proto.TargetTargetInfoType(kind), URL: url}, session: "child-session", waiting: true, done: make(chan struct{})}
	s.targets[target.info.TargetID] = target
	s.targetSessions[target.session] = target
	peer.calls = nil
	return s, target
}

func TestCoordinatorDisappearingTargetDoesNotCloseSessionOrOwner(t *testing.T) {
	for _, kind := range []string{"worker", "iframe"} {
		t.Run(kind, func(t *testing.T) {
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
				if method == "Target.setAutoAttach" || method == "Runtime.runIfWaitingForDebugger" {
					return nil, &cdp.Error{Code: -32000, Message: "Session with given id not found"}
				}
				return []byte(`{"success":true}`), nil
			}}
			s, child := coordinatorFixture(t, peer, kind, "https://example.test/child")
			owner := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "top", Type: "page"}, session: "top-session", included: true}
			s.targets["top"], s.targetSessions["top-session"] = owner, owner
			child.parent = owner.session
			s.configureTarget(context.Background(), child)
			for _, call := range peer.calls {
				if call == "Browser.close" || call == "Target.closeTarget" {
					t.Fatalf("vanished %s closed its live owner/session: %v", kind, peer.calls)
				}
			}
		})
	}
}

// Chrome attaches a service worker through the browser session and again
// through each controlled page. Every session that holds the worker paused
// must release it, even after a later session replaced its target entry, and a
// failed configuration records a service-worker gap.
func TestCoordinatorResumesEveryWaitingSessionOfSharedTarget(t *testing.T) {
	resumed := map[string]bool{}
	peer := &coordinatorPeer{call: func(_ context.Context, session, method string, _ any) ([]byte, error) {
		switch method {
		case "Runtime.runIfWaitingForDebugger":
			resumed[session] = true
		case "Emulation.setTimezoneOverride", "Network.setUserAgentOverride":
			return nil, context.DeadlineExceeded
		case "Runtime.evaluate":
			return []byte(`{"result":{"type":"string","value":"{\"timezone\":\"UTC\",\"locale\":\"en-US\",\"expectedLocale\":\"en-US\"}"}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, first := coordinatorFixture(t, peer, "service_worker", "https://example.test/sw.js")
	later := &coordinatedTarget{info: first.info, parent: "page-session", session: "running-session", done: make(chan struct{})}
	s.targets[first.info.TargetID], s.targetSessions[later.session] = later, later
	s.configureTarget(context.Background(), first)
	s.configureTarget(context.Background(), later)
	if !resumed[string(first.session)] || resumed[string(later.session)] || strings.Contains(strings.Join(peer.calls, ","), "Browser.close") {
		t.Fatalf("paused session left waiting or running session resumed: resumed=%v calls=%v", resumed, peer.calls)
	}
	if len(s.coverage.Gaps) != 1 || s.coverage.Gaps[0].Context != "service_worker" || s.coverage.Gaps[0].Reason != "configuration_failed" {
		t.Fatalf("failed service-worker configuration did not record its gap: %+v", s.coverage.Gaps)
	}
}

// A paused service worker answers nothing until it runs. Its overrides must be
// written before the resume, and the resume must not wait for their replies.
func TestCoordinatorPausedWorkerResumesBeforeConfigurationReplies(t *testing.T) {
	resumed := make(chan struct{})
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Runtime.runIfWaitingForDebugger":
			close(resumed)
		case "Emulation.setTimezoneOverride", "Emulation.setLocaleOverride", "Network.setUserAgentOverride":
			select {
			case <-resumed:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case "Runtime.evaluate":
			return []byte(`{"result":{"type":"string","value":"{\"timezone\":\"UTC\",\"locale\":\"en-US\",\"expectedLocale\":\"en-US\"}"}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "service_worker", "https://example.test/sw.js")
	started := time.Now()
	s.configureTarget(context.Background(), target)
	calls := strings.Join(peer.calls, ",")
	if elapsed := time.Since(started); elapsed > time.Second || len(s.coverage.Gaps) != 0 || strings.Index(calls, "Network.setUserAgentOverride") > strings.Index(calls, "Runtime.runIfWaitingForDebugger") {
		t.Fatalf("resume waited on configuration replies: elapsed=%s gaps=%+v calls=%v", elapsed, s.coverage.Gaps, peer.calls)
	}
}

func TestCoordinatorWorkerDoesNotSendFetchEnable(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Fetch.enable" {
			t.Fatalf("worker target sent unexpected Fetch.enable interception: %s", method)
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
	s.input.Profile.Engine = "fingerprint"
	s.input.Proxy = &domain.RuntimeProxy{Server: "socks5://proxy.test:1080", Username: "fixture", Password: "secret"}
	_ = s.configureIdentity(targetSession{s, target.session, context.Background()}, "iframe")
	for _, call := range peer.calls {
		if call == "Fetch.enable" {
			t.Fatalf("worker target enabled CDP Fetch interception: %v", peer.calls)
		}
	}
}

func TestCoordinatorNewTabIsConfigured(t *testing.T) {
	s, _ := coordinatorFixture(t, &coordinatorPeer{}, "page", "chrome://newtab/")
	for _, url := range []string{"chrome://newtab/", "chrome://version", "file:///tmp/example.html", "about:blank", ""} {
		if !s.includedTarget(&proto.TargetTargetInfo{TargetID: "new", Type: "page", URL: url}, "") {
			t.Fatalf("profile page %q was silently excluded", url)
		}
	}
	if s.includedTarget(&proto.TargetTargetInfo{Type: "browser"}, "") || s.includedTarget(&proto.TargetTargetInfo{Type: "page", URL: "chrome-extension://id/page.html"}, "") {
		t.Fatal("browser UI or extension target was included")
	}
}

func TestCoordinatorExcludedTargetResumesBeforeBootstrap(t *testing.T) {
	peer := &coordinatorPeer{}
	s, target := coordinatorFixture(t, peer, "page", "chrome-extension://id/page.html")
	s.bootstrapReady = make(chan struct{})
	s.identityReady = make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	s.configureTarget(ctx, target)
	if !strings.Contains(strings.Join(peer.calls, ","), "Runtime.runIfWaitingForDebugger") {
		t.Fatalf("excluded page was closed instead of resumed: %v", peer.calls)
	}
}

func TestCoordinatorWorkerIframeDoesNotReceiveDeviceMetrics(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
		switch method {
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"frame","url":"https://example.test/frame"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			evalReq, _ := params.(proto.RuntimeEvaluate)
			if evalReq.ContextID == 0 {
				t.Fatalf("iframe identity verified without an isolated world: %+v", evalReq)
			}
			return []byte(`{"result":{"type":"string","value":"{\"timezone\":\"UTC\",\"locale\":\"en-US\",\"expectedLocale\":\"en-US\"}"}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
	s.input.Profile.Engine = "fingerprint"
	s.input.Profile.Viewport = domain.Viewport{Width: 1280, Height: 720}
	_ = s.configureIdentity(targetSession{s, target.session, context.Background()}, "iframe")
	for _, call := range peer.calls {
		if call == "Emulation.setDeviceMetricsOverride" {
			t.Fatalf("iframe received top-level device metrics: %v", peer.calls)
		}
	}
}

func TestCoordinatorIdentityVerificationFollowsResume(t *testing.T) {
	resumed := false
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Runtime.runIfWaitingForDebugger" {
			resumed = true
		}
		if method == "Runtime.evaluate" {
			if !resumed {
				return nil, errors.New("execution context unavailable while paused")
			}
			return []byte(`{"result":{"type":"string","value":"{\"timezone\":\"UTC\",\"locale\":\"en-US\",\"expectedLocale\":\"en-US\"}"}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "worker", "https://example.test/worker.js")
	s.configureTarget(context.Background(), target)
	if target.err != nil || len(s.coverage.Gaps) != 0 {
		t.Fatalf("paused identity verification failed: %v, %+v, %v", target.err, s.coverage.Gaps, peer.calls)
	}
}

func TestCoordinatorKeepsNewestTwentyDistinctGaps(t *testing.T) {
	s, _ := coordinatorFixture(t, &coordinatorPeer{}, "worker", "https://example.test")
	for i := 0; i < 25; i++ {
		s.identityGap("worker", "timezone", fmt.Sprint(i))
	}
	s.identityGap("worker", "timezone", "5")
	gaps := s.coverage.Gaps
	if len(gaps) != 20 || gaps[0].Reason != "6" || gaps[19].Reason != "5" || s.coverage.Coverage != "partial" {
		t.Fatalf("gaps not deduplicated and bounded to the newest 20: %+v", gaps)
	}
}

type fakeSocket struct {
	sent     [][]byte
	incoming chan []byte
}

func (f *fakeSocket) Send(data []byte) error { f.sent = append(f.sent, data); return nil }
func (f *fakeSocket) Read() ([]byte, error) {
	data, ok := <-f.incoming
	if !ok {
		return nil, io.EOF
	}
	return data, nil
}

func TestOrderedSocketRoutesItsRepliesAndPassesOthers(t *testing.T) {
	ws := &fakeSocket{incoming: make(chan []byte, 3)}
	socket := &orderedSocket{WebSocketable: ws}
	wait := socket.send("worker-session", "Emulation.setTimezoneOverride", proto.EmulationSetTimezoneOverride{TimezoneID: "UTC"})
	var request cdp.Request
	if len(ws.sent) != 1 || json.Unmarshal(ws.sent[0], &request) != nil || request.SessionID != "worker-session" || request.ID <= orderedIDBase {
		t.Fatalf("request not written before its reply was awaited: %q", ws.sent)
	}
	ws.incoming <- []byte(`{"id":7,"result":{}}`)
	ws.incoming <- []byte(fmt.Sprintf(`{"id":%d,"error":{"code":-32000,"message":"paused"}}`, request.ID))
	ws.incoming <- []byte(`{"method":"Target.attachedToTarget","params":{}}`)
	rodReply, _ := socket.Read()
	event, _ := socket.Read()
	_, err := wait(context.Background())
	var cdpErr *cdp.Error
	if !strings.Contains(string(rodReply), `"id":7`) || !strings.Contains(string(event), "attachedToTarget") || !errors.As(err, &cdpErr) || cdpErr.Message != "paused" {
		t.Fatalf("replies misrouted: rod=%s event=%s err=%v", rodReply, event, err)
	}
}

// Worker proxy credentials use the container-local relay config file rather than CDP Fetch.

func TestCoordinatorTransportPreservesNavigationAndLoadDeadlines(t *testing.T) {
	for _, method := range []string{"Page.navigate", "Runtime.callFunctionOn"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			want, _ := ctx.Deadline()
			peer := &coordinatorPeer{call: func(call context.Context, _, _ string, _ any) ([]byte, error) {
				got, ok := call.Deadline()
				if !ok || !got.Equal(want) {
					t.Errorf("caller deadline shortened: got %s, want %s", got, want)
				}
				return []byte(`{}`), nil
			}}
			transport := &coordinatorTransport{CDPClient: peer}
			_, _ = transport.Call(ctx, "page-session", method, json.RawMessage(`{}`))
		})
	}
}

func TestCoordinatorGeometryPreservesUserWindowState(t *testing.T) {
	for _, state := range []string{"maximized", "fullscreen"} {
		t.Run(state, func(t *testing.T) {
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
				switch method {
				case "Target.attachToTarget":
					return []byte(`{"sessionId":"child-session"}`), nil
				case "Page.getFrameTree":
					return []byte(`{"frameTree":{"frame":{"id":"frame","url":"https://example.test"}}}`), nil
				case "Page.createIsolatedWorld":
					return []byte(`{"executionContextId":11}`), nil
				case "Runtime.evaluate":
					return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
				case "Runtime.callFunctionOn":
					return []byte(`{"result":{"type":"object","value":{"innerWidth":1400,"innerHeight":900,"outerWidth":1400,"outerHeight":920,"screenWidth":1920,"screenHeight":1080,"devicePixelRatio":1,"availWidth":1920,"availHeight":1050}}}`), nil
				case "Browser.getWindowForTarget", "Browser.getWindowBounds":
					return []byte(`{"windowId":1,"bounds":{"width":1400,"height":920,"windowState":"` + state + `"}}`), nil
				}
				return []byte(`{}`), nil
			}}
			s, target := coordinatorFixture(t, peer, "page", "https://example.test")
			s.input.Display = domain.DisplayWindow
			s.input.Profile.Viewport = domain.Viewport{Width: 1280, Height: 720}
			page, err := s.browser.PageFromTarget(target.info.TargetID)
			if err != nil {
				t.Fatal(err)
			}
			g := s.correctGeometry(context.Background(), page)
			if g.Verified || g.Reason != "user_window_state" || g.Observed.InnerWidth != 1400 {
				t.Fatalf("user window geometry was not observed: %+v", g)
			}
			for _, call := range peer.calls {
				if call == "Browser.setWindowBounds" {
					t.Fatalf("human window state was changed: %v", peer.calls)
				}
			}
		})
	}
}

func TestCoordinatorBackgroundTargetDoesNotRequestFocus(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
		if method == "Target.createTarget" {
			raw, _ := json.Marshal(params)
			var fields map[string]any
			_ = json.Unmarshal(raw, &fields)
			if focus, ok := fields["focus"].(bool); !ok || focus || fields["newWindow"] != true || fields["background"] != true {
				t.Errorf("background target can request focus: %s", raw)
			}
			return []byte(`{"targetId":"background"}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, _ := coordinatorFixture(t, peer, "page", "about:blank")
	s.input.Display = domain.DisplayBackground
	_, _ = s.newTarget().Call(s.browser)
}

func TestCoordinatorIframeVerificationMismatchDoesNotCloseTopPage(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
		switch method {
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"frame","url":"https://example.test/frame"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			evalReq, _ := params.(proto.RuntimeEvaluate)
			if evalReq.ContextID == 0 {
				t.Fatalf("iframe identity verified without an isolated world: %+v", evalReq)
			}
			return []byte(`{"result":{"type":"string","value":"{\"timezone\":\"Pacific/Honolulu\",\"locale\":\"en-US\",\"expectedLocale\":\"en-US\"}"}}`), nil
		}
		return []byte(`{"success":true}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
	owner := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "top", Type: "page"}, session: "top-session", included: true}
	s.targets["top"], s.targetSessions["top-session"] = owner, owner
	target.parent = owner.session
	s.configureTarget(context.Background(), target)
	if target.err != nil || len(s.coverage.Gaps) == 0 {
		t.Fatalf("iframe mismatch must record a gap after release: %v, %+v", target.err, s.coverage.Gaps)
	}
	for _, call := range peer.calls {
		if call == "Target.closeTarget" || call == "Browser.close" {
			t.Fatalf("iframe verification closed its top page: %v", peer.calls)
		}
	}
}

func TestCoordinatorConnectionFailureClosesTransport(t *testing.T) {
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer connection.CloseNow()
		ctx := r.Context()
		_, raw, err := connection.Read(ctx)
		if err != nil {
			return
		}
		var request struct {
			ID int `json:"id"`
		}
		if json.Unmarshal(raw, &request) != nil {
			return
		}
		response, _ := json.Marshal(map[string]any{"id": request.ID, "error": map[string]any{"code": -32000, "message": "discovery rejected"}})
		if connection.Write(ctx, websocket.MessageText, response) != nil {
			return
		}
		_, _, err = connection.Read(ctx)
		if err != nil {
			close(closed)
		}
	}))
	defer server.Close()
	_, _, err := connectCoordinatedBrowser("ws" + strings.TrimPrefix(server.URL, "http"))
	if err == nil {
		t.Fatal("fixture did not reject the browser connection")
	}
	select {
	case <-closed:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("failed browser connection leaked its websocket")
	}
}

func TestCoordinatorSetupCallHasDeadlineOnlyWhilePaused(t *testing.T) {
	paused := true
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Page.enable" {
			deadline, ok := ctx.Deadline()
			if paused && (!ok || time.Until(deadline) > 2*time.Second) {
				t.Error("paused target setup has no bounded call deadline")
			}
			if !paused && ok {
				t.Error("released target call acquired an unsolicited setup deadline")
			}
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	target.included = true
	transport := &coordinatorTransport{CDPClient: peer, owner: s}
	_, _ = transport.Call(context.Background(), string(target.session), "Page.enable", proto.PageEnable{})
	if err := s.releaseTarget(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	paused = false
	_, _ = transport.Call(context.Background(), string(target.session), "Page.enable", proto.PageEnable{})
}

func TestCoordinatorDisappearingOverrideDoesNotReportGap(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Emulation.setTimezoneOverride" {
			return nil, cdp.ErrSessionNotFound
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "worker", "https://example.test/worker.js")
	s.configureTarget(context.Background(), target)
	if len(s.coverage.Gaps) != 0 {
		t.Fatalf("vanished worker left a spurious identity gap: %+v", s.coverage.Gaps)
	}
}

func TestCoordinatorIdentityGapPreservesErrorClassification(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Emulation.setTimezoneOverride" {
			return nil, errors.New("timezone rejected")
		}
		return []byte(`{"success":true}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "iframe", "https://example.test/frame")
	s.input.Profile.Engine = "fingerprint"
	owner := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "top", Type: "page"}, session: "top-session", included: true}
	s.targets["top"], s.targetSessions["top-session"] = owner, owner
	target.parent = owner.session
	s.configureTarget(context.Background(), target)
	if len(s.coverage.Gaps) == 0 || s.coverage.Gaps[0].Field != "timezone" {
		t.Fatalf("expected timezone gap, got %+v", s.coverage.Gaps)
	}
}

func TestCoordinatorBootstrapSetupBoundsRetainedPage(t *testing.T) {
	var s *running
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Target.createTarget":
			target := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "bootstrap", Type: "page"}, session: "bootstrap-session", bootstrap: true, resumed: true, done: make(chan struct{})}
			close(target.done)
			s.targets["bootstrap"], s.targetSessions[target.session] = target, target
			return []byte(`{"targetId":"bootstrap"}`), nil
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"bootstrap-session"}`), nil
		case "Page.enable":
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 8*time.Second {
				t.Error("bootstrap Page.enable outlives its setup deadline")
			} else if time.Until(deadline) <= targetCallTimeout {
				t.Error("cold browser startup is using the shorter live-call timeout")
			}
		case "Runtime.evaluate":
			return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
		case "Runtime.callFunctionOn":
			return []byte(`{"result":{"type":"object","value":{"ua":"Chrome/154","metadata":null}}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, _ = coordinatorFixture(t, peer, "worker", "https://example.test")
	s.bootstrapReady = make(chan struct{})
	identity, err := s.probeNativeIdentity(context.Background())
	if err != nil || identity.ua != "Chrome/154" {
		t.Fatalf("identity probe failed: %+v, %v", identity, err)
	}
	page, err := s.browser.PageFromTarget(identity.probeTargetID)
	if err != nil || page.GetContext().Err() != nil {
		t.Fatalf("retained bootstrap page inherited a cancelled setup context: %v", err)
	}
}

func TestTabSummaryReusesTargetListUntilPageChanges(t *testing.T) {
	var refreshes int
	var duringList func()
	var stallGeometry bool
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Target.getTargets":
			if duringList != nil {
				duringList()
			}
			return []byte(`{"targetInfos":[{"targetId":"child","type":"page","url":"https://example.test/first","title":"First"}]}`), nil
		case "Target.getTargetInfo":
			refreshes++
			return []byte(`{"targetInfo":{"targetId":"child","type":"page","url":"https://example.test/next","title":"Next"}}`), nil
		case "Page.getFrameTree":
			if stallGeometry {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	target.included = true
	close(target.done)
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	p := s.addPage(page)
	s.lastMemory = time.Now()
	r := New(t.TempDir())
	defer r.runtimeCancel()
	r.sessions["fixture"] = s
	refreshes = 0
	info, err := r.Info(t.Context(), "fixture")
	if err != nil || len(info.Pages) != 1 || info.Pages[0].Title != "First" || refreshes != 0 {
		t.Fatalf("a stable tab needed an additional metadata call: %d %v", refreshes, err)
	}
	s.runOrigins = map[string]bool{"https://example.test": true}
	selected, err := r.PageInfo(t.Context(), "fixture", p.id)
	if err != nil || selected.Title != "First" || selected.URL != "https://example.test/first" || refreshes != 0 {
		t.Fatalf("page metadata did not come from the checked listing: %d extra requests, %v", refreshes, err)
	}
	duringList = func() { p.routeChanged("child") }
	if _, err := r.PageInfo(t.Context(), "fixture", p.id); reviewBrowserCode(err) != "stale_observation" {
		t.Fatalf("attached a newer revision to an old address: %v", err)
	}
	latest, err := r.Info(t.Context(), "fixture")
	if err != nil || len(latest.Pages) != 1 || latest.Pages[0].Title != "Next" || latest.Pages[0].URL != "https://example.test/next" || latest.Pages[0].Revision <= info.Pages[0].Revision || refreshes != 1 {
		t.Fatalf("navigation during a listing returned stale metadata: %+v %v", latest.Pages, err)
	}
	stallGeometry = true
	short, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	partial, err := r.Info(short, "fixture")
	if err != nil || len(partial.Pages) != 1 || partial.Geometry == nil || partial.Geometry.Verified || partial.Geometry.Reason != "measurement_failed" {
		t.Fatalf("slow geometry must be visible without losing the current tab list: %+v %v", partial.Geometry, err)
	}
}

func TestCoordinatorNewBackgroundWindowGetsContentGeometry(t *testing.T) {
	resizes := 0
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Target.createTarget":
			return []byte(`{"targetId":"child"}`), nil
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Target.getTargets":
			return []byte(`{"targetInfos":[{"targetId":"child","type":"page","url":"about:blank"}]}`), nil
		case "Target.getTargetInfo":
			return []byte(`{"targetInfo":{"targetId":"child","type":"page","url":"about:blank"}}`), nil
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"child","url":"about:blank"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
		case "Runtime.callFunctionOn":
			width, height := 1400, 900
			if resizes > 0 {
				width, height = 1280, 720
			}
			return []byte(fmt.Sprintf(`{"result":{"type":"object","value":{"innerWidth":%d,"innerHeight":%d,"outerWidth":1420,"outerHeight":940,"screenWidth":1920,"screenHeight":1080,"devicePixelRatio":1,"availWidth":1920,"availHeight":1050}}}`, width, height)), nil
		case "Browser.getWindowForTarget":
			return []byte(`{"windowId":1,"bounds":{"width":1420,"height":940,"windowState":"normal"}}`), nil
		case "Browser.getWindowBounds":
			t.Error("window metadata already included current bounds")
			return []byte(`{"bounds":{"width":1420,"height":940,"windowState":"normal"}}`), nil
		case "Browser.setWindowBounds":
			resizes++
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	s.input.Display, s.launched = domain.DisplayBackground, true
	s.input.Profile.Viewport = domain.Viewport{Width: 1280, Height: 720}
	target.included = true
	close(target.done)
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	s.pages["page"] = &pageState{id: "page", page: page}
	r := New(t.TempDir())
	defer r.runtimeCancel()
	r.sessions["fixture"] = s
	if err := r.Act(context.Background(), "fixture", domain.BrowserAction{Type: "newPage"}); err != nil {
		t.Fatal(err)
	}
	info, err := r.Info(context.Background(), "fixture")
	if err != nil || resizes != 1 || info.Geometry == nil || !info.Geometry.Verified || info.Geometry.Observed.InnerWidth != 1280 {
		t.Fatalf("application-created window kept the wrong content size: resizes=%d geometry=%+v error=%v", resizes, info.Geometry, err)
	}
}

func TestCoordinatorTakeoverReportsObservedUnverifiedGeometry(t *testing.T) {
	for _, engine := range []domain.EngineKind{"chromium", "fingerprint"} {
		t.Run(string(engine), func(t *testing.T) {
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
				switch method {
				case "Target.attachToTarget":
					return []byte(`{"sessionId":"child-session"}`), nil
				case "Page.getFrameTree":
					return []byte(`{"frameTree":{"frame":{"id":"child","url":"about:blank"}}}`), nil
				case "Page.createIsolatedWorld":
					return []byte(`{"executionContextId":11}`), nil
				case "Runtime.evaluate":
					return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
				case "Runtime.callFunctionOn":
					return []byte(`{"result":{"type":"object","value":{"innerWidth":1280,"innerHeight":720}}}`), nil
				case "Browser.getWindowForTarget", "Browser.getWindowBounds":
					return []byte(`{"windowId":1,"bounds":{"width":1280,"height":720,"windowState":"normal"}}`), nil
				}
				return []byte(`{}`), nil
			}}
			s, target := coordinatorFixture(t, peer, "page", "about:blank")
			s.input.Profile.Engine, s.input.Display = engine, domain.DisplayWindow
			s.input.Profile.Viewport = domain.Viewport{Width: 1280, Height: 720}
			page, err := s.browser.PageFromTarget(target.info.TargetID)
			if err != nil {
				t.Fatal(err)
			}
			r := New(t.TempDir())
			defer r.runtimeCancel()
			r.sessions["fixture"] = s
			r.WindowTakenOver("fixture")
			g := s.correctGeometry(context.Background(), page)
			if g.Verified || g.Reason != "user_window_state" || g.Observed.InnerWidth != 1280 {
				t.Fatalf("takeover retained exact-viewport claims: %+v", g)
			}
		})
	}
}

func TestCoordinatorTimezoneVerificationComparesCanonicalAliases(t *testing.T) {
	for _, zones := range [][2]string{{"GMT", "UTC"}, {"America/Argentina/Buenos_Aires", "America/Buenos_Aires"}, {"America/Nuuk", "America/Godthab"}, {"Atlantic/Faroe", "Atlantic/Faeroe"}} {
		t.Run(zones[0], func(t *testing.T) {
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
				if method == "Runtime.evaluate" {
					value, _ := json.Marshal(map[string]string{"timezone": zones[1], "locale": "en-US", "expectedLocale": "en-US"})
					result, _ := json.Marshal(map[string]any{"result": map[string]any{"type": "string", "value": string(value)}})
					return result, nil
				}
				return []byte(`{}`), nil
			}}
			s, target := coordinatorFixture(t, peer, "worker", "https://example.test/worker.js")
			s.input.Profile.Timezone = zones[0]
			s.configureTarget(context.Background(), target)
			if target.err != nil || len(s.coverage.Gaps) != 0 {
				t.Fatalf("equivalent zones failed verification: profile=%s browser=%s err=%v gaps=%+v", zones[0], zones[1], target.err, s.coverage.Gaps)
			}
		})
	}
}

func TestCoordinatorTakeoverDuringMeasurementCannotPublishVerified(t *testing.T) {
	var r *Runtime
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"child","url":"about:blank"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
		case "Runtime.callFunctionOn":
			r.WindowTakenOver("fixture")
			return []byte(`{"result":{"type":"object","value":{"innerWidth":1280,"innerHeight":720}}}`), nil
		case "Browser.getWindowForTarget", "Browser.getWindowBounds":
			return []byte(`{"windowId":1,"bounds":{"width":1280,"height":720,"windowState":"normal"}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	s.input.Display, s.input.Profile.Viewport = domain.DisplayWindow, domain.Viewport{Width: 1280, Height: 720}
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	r = New(t.TempDir())
	defer r.runtimeCancel()
	r.sessions["fixture"] = s
	g := s.correctGeometry(context.Background(), page)
	if g.Verified || g.Reason != "user_window_state" {
		t.Fatalf("in-flight observation published exact geometry after takeover: %+v", g)
	}
}

type fakeOrderedWS struct {
	frames [][]byte
}

func (f *fakeOrderedWS) Send([]byte) error { return nil }
func (f *fakeOrderedWS) Read() ([]byte, error) {
	if len(f.frames) == 0 {
		return nil, io.EOF
	}
	next := f.frames[0]
	f.frames = f.frames[1:]
	return next, nil
}

func TestOversizedConsoleEventsDoNotQueueAheadOfBrowserReplies(t *testing.T) {
	large := strings.Repeat("x", diagnosticPageBytes+1)
	reply := []byte(`{"result":{"method":"Runtime.consoleAPICalled","data":"` + large + `"},"id":18}`)
	ordinary := []byte(`{"method":"Runtime.consoleAPICalled","params":{"args":[]}}`)
	ws := &orderedSocket{WebSocketable: &fakeOrderedWS{frames: [][]byte{
		[]byte(`{"method":"Runtime.consoleAPICalled","params":{"args":[{"value":"` + large + `"}]}}`),
		[]byte(`{"sessionId":"abc","method":"Runtime.exceptionThrown","params":{"exceptionDetails":{"text":"` + large + `"}}}`),
		reply, ordinary,
	}}}
	for _, want := range [][]byte{reply, ordinary} {
		got, err := ws.Read()
		if err != nil || string(got) != string(want) {
			t.Fatal("a large diagnostic blocked a reply or a non-diagnostic was filtered")
		}
	}
	s := &running{transportConsoleDrops: &ws.droppedConsole}
	d := &sessionDiagnostics{}
	s.diagnosticDropsLocked(d)
	s.diagnosticDropsLocked(d)
	if d.consoleDropped != 2 || d.next != 2 || d.networkDropped != 0 {
		t.Fatal("transport console losses must advance only console history, exactly once")
	}
}

func TestDiagnosticPreviewBoundedHandlesUnserializableNumbersAndOrderedSocketIDOrder(t *testing.T) {
	for _, want := range []string{"NaN", "Infinity", "-Infinity", "-0"} {
		got := diagnosticPreviewBounded(consoleArgPreview{
			Type:                proto.RuntimeRemoteObjectTypeNumber,
			UnserializableValue: proto.RuntimeUnserializableValue(want),
		}, 64)
		if got != want {
			t.Fatalf("diagnosticPreviewBounded(%q) = %q, want %q", want, got, want)
		}
	}

	ws := &orderedSocket{WebSocketable: &fakeOrderedWS{frames: [][]byte{
		[]byte(`{"result":{"padding":"` + strings.Repeat("x", 96) + `","nested":true},"id":` + fmt.Sprintf("%d", orderedIDBase+1) + `}`),
	}}}
	replyCh := make(chan orderedReply, 1)
	ws.pending.Store(orderedIDBase+1, replyCh)
	ws.waiting.Store(1)
	if _, err := ws.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF after delivering ordered reply, got %v", err)
	}
	select {
	case rep := <-replyCh:
		if rep.err != nil {
			t.Fatalf("unexpected reply error: %v", rep.err)
		}
	default:
		t.Fatal("orderedSocket skipped valid reply whose id appeared after byte 48")
	}
}

func TestCommittedPageReservesTimeForReadinessProbe(t *testing.T) {
	probes := 0
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch method {
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"child","loaderId":"new","securityOrigin":"https://example.test","url":"https://example.test/"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			probes++
			return []byte(`{"result":{"type":"object","objectId":"doc"}}`), nil
		case "DOM.describeNode":
			return []byte(`{"node":{"backendNodeId":12}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "https://example.test")
	s.input.ConsoleCapture = true
	target.loading = &documentReadiness{frame: "child", loader: "new", ready: make(chan struct{})}
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	p := s.addPage(page)
	// A slow deferred script can hold DOMContentLoaded on an interactive page.
	for _, ready := range []bool{false, true} {
		if ready {
			target.loading.signal()
		}
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		err := waitDocumentFor(ctx, p, "new", "old")
		cancel()
		if err != nil || probes != 1 {
			t.Fatalf("ready=%v, expected one fallback and one event fast path, probes=%d error=%v", ready, probes, err)
		}
	}
}

func TestDocumentIdentityMismatchInvalidatesDocumentWithoutAsyncEvent(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
		switch method {
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"page-session"}`), nil
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"page","loaderId":"L1","securityOrigin":"https://example.test","url":"https://example.test/"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			if evalReq, ok := params.(proto.RuntimeEvaluate); ok && evalReq.Expression == jsDocIdentityCheck {
				return []byte(`{"result":{"type":"boolean","value":false}}`), nil
			}
			return []byte(`{"result":{"type":"object","objectId":"doc-obj"}}`), nil
		case "DOM.describeNode":
			return []byte(`{"node":{"backendNodeId":42}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "https://example.test")
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	p := &pageState{
		id:          "page",
		owner:       s,
		page:        page,
		pageEnabled: map[proto.TargetSessionID]bool{target.session: true},
	}
	initial, err := p.topDocument(context.Background())
	if err != nil || initial.backend != 42 || initial.world != 11 {
		t.Fatalf("initial bind failed: %+v %v", initial, err)
	}
	_, err = p.currentDocument(context.Background(), initial)
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "stale_observation" {
		t.Fatalf("expected stale_observation on synchronous identity mismatch, got %v", err)
	}
	if p.documents["page"].epoch <= initial.epoch {
		t.Fatalf("expected bumped epoch after identity mismatch: old=%d new=%d", initial.epoch, p.documents["page"].epoch)
	}
}

func TestGeolocationManualOverrideFailureRemainsDenied(t *testing.T) {
	for _, failTZ := range []bool{false, true} {
		name := "tz_ok"
		if failTZ {
			name = "tz_fails"
		}
		t.Run(name, func(t *testing.T) {
			var permissions []proto.BrowserPermissionSetting
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
				switch method {
				case "Emulation.setTimezoneOverride":
					if failTZ {
						return nil, errors.New("timezone rejected")
					}
				case "Emulation.setGeolocationOverride":
					return nil, errors.New("geolocation rejected")
				case "Browser.setPermission":
					if p, ok := params.(proto.BrowserSetPermission); ok {
						permissions = append(permissions, p.Setting)
					}
				}
				return []byte(`{}`), nil
			}}
			s, target := coordinatorFixture(t, peer, "page", "https://example.test")
			lat, lon := 37.7749, -122.4194
			s.input.Profile.Geolocation = &domain.GeolocationPolicy{
				Mode:      "manual",
				Latitude:  &lat,
				Longitude: &lon,
			}
			err := s.configureIdentity(targetSession{s, target.session, context.Background()}, "page")
			if err == nil {
				t.Fatal("expected override failure")
			}
			for _, perm := range permissions {
				if perm == proto.BrowserPermissionSettingGranted {
					t.Fatalf("manual geolocation was granted before override succeeded: %v", permissions)
				}
			}
			if len(permissions) == 0 || permissions[len(permissions)-1] != proto.BrowserPermissionSettingDenied {
				t.Fatalf("manual geolocation failure did not force denied permission: %v", permissions)
			}
		})
	}
}

func TestCoordinatorResumeAllowsSlowRendererButHonorsCancellation(t *testing.T) {
	// Starting multiple independent Chrome profiles can take longer than the
	// ordinary setup deadline before a renderer answers the initial resume.
	for _, tc := range []struct {
		name                     string
		parent, minimum, maximum time.Duration
	}{
		{"cold renderer", 15 * time.Second, 2 * time.Second, 5 * time.Second},
		{"shorter caller", time.Second, 0, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resumes int
			peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
				if method == "Runtime.runIfWaitingForDebugger" {
					resumes++
					deadline, ok := ctx.Deadline()
					if left := time.Until(deadline); !ok || left <= tc.minimum || left > tc.maximum {
						t.Errorf("unexpected resume budget: %v", left)
					}
				}
				return []byte("{}"), nil
			}}
			s, target := coordinatorFixture(t, peer, "page", "about:blank")
			target.waiting = true
			target.bootstrap = true
			s.browser = rod.New().NoDefaultDevice().Monitor("").ControlURL("").Client(&coordinatorTransport{CDPClient: peer, owner: s})
			if err := s.browser.Connect(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
			defer cancel()
			if err := s.releaseTarget(ctx, target); err != nil || resumes != 1 || !target.resumed {
				t.Fatalf("resume failed: %v, calls=%d", err, resumes)
			}
		})
	}
}

func TestCoordinatorSetupBudgetCoversFreshRenderers(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		engine     domain.EngineKind
		launched   bool
		running    bool
		parent     proto.TargetSessionID
		cold       bool
	}{
		{name: "initial page", kind: "page", cold: true},
		{name: "initial worker browser page", kind: "page", engine: "fingerprint", cold: true},
		{name: "fresh native tab", kind: "page", launched: true, cold: true},
		{name: "fresh Canvas tab", kind: "page", engine: "native-fingerprint", launched: true, cold: true},
		{name: "already running tab", kind: "page", launched: true, running: true},
		{name: "worker browser tab", kind: "page", engine: "fingerprint", launched: true},
		{name: "unowned subframe", kind: "iframe"},
		{name: "startup frame", kind: "iframe", parent: "main", cold: true},
		{name: "nested startup frame", kind: "iframe", parent: "intermediate", cold: true},
		{name: "unrelated startup tab", kind: "iframe", parent: "other"},
		{name: "later frame", kind: "iframe", launched: true, parent: "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := 2 * time.Second
			if tc.cold {
				want = 5 * time.Second
			}
			var start time.Time
			stop := errors.New("fixture ends before publishing a target")
			peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
				if method == "Target.setAutoAttach" {
					deadline, ok := ctx.Deadline()
					if !ok || deadline.Before(start.Add(want)) || deadline.After(time.Now().Add(want)) {
						t.Errorf("expected a %v setup budget, deadline %v after start", want, deadline.Sub(start))
					}
					return nil, stop
				}
				return []byte("{}"), nil
			}}
			s, target := coordinatorFixture(t, peer, tc.kind, "about:blank")
			s.launched = tc.launched
			target.waiting = !tc.running
			if tc.engine != "" {
				s.input.Profile.Engine = tc.engine
			}
			if tc.parent != "" {
				s.addPage(&rod.Page{SessionID: "main", TargetID: "initial-tab"})
				target.parent = tc.parent
				s.targetSessions["intermediate"] = &coordinatedTarget{session: "intermediate", parent: "main", info: &proto.TargetTargetInfo{Type: "iframe", TargetID: "mid"}}
				s.targetSessions["main"] = &coordinatedTarget{session: "main", info: &proto.TargetTargetInfo{Type: "page", TargetID: "initial-tab"}}
			}
			s.sendCDP = peer.send
			client := targetSession{s, target.session, t.Context()}
			start = time.Now()
			if err := s.configurePausedTarget(t.Context(), client, target); !errors.Is(err, stop) {
				t.Fatalf("setup failure lost: %v", err)
			}
		})
	}
}

func TestFreshTabSetupHonorsParentCancellation(t *testing.T) {
	parent, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	deadline, _ := parent.Deadline()
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Target.setAutoAttach" {
			if got, ok := ctx.Deadline(); !ok || got.After(deadline) {
				t.Fatal("setup outlived its parent deadline")
			}
			cancel()
			return nil, ctx.Err()
		}
		return []byte("{}"), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	s.launched = true
	client := targetSession{s, target.session, parent}
	err := s.configurePausedTarget(parent, client, target)
	if !errors.Is(err, context.Canceled) || len(s.pages) != 0 {
		t.Fatalf("cancelled setup: pages=%d err=%v", len(s.pages), err)
	}
}

func TestCoordinatorClosesUnconfiguredFreshTab(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Target.setAutoAttach" {
			return nil, context.DeadlineExceeded
		}
		return []byte(`{"success":true}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	s.launched = true
	s.configureTarget(t.Context(), target)
	if !errors.Is(target.err, context.DeadlineExceeded) || target.resumed || len(s.pages) != 0 {
		t.Fatalf("failed setup: resumed=%v pages=%d err=%v", target.resumed, len(s.pages), target.err)
	}
	if !slices.Contains(peer.calls, "Target.closeTarget") || slices.Contains(peer.calls, "Runtime.runIfWaitingForDebugger") || slices.Contains(peer.calls, "Browser.close") {
		t.Fatalf("expected only the failed tab to close without resume: %v", peer.calls)
	}
}

func TestStartupRejectsLostInitialPage(t *testing.T) {
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		if method == "Target.getTargets" {
			return []byte(`{"targetInfos":[]}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "about:blank")
	s.addPage(&rod.Page{SessionID: target.session, TargetID: target.info.TargetID})
	s.lastMemory = time.Now()
	r := &Runtime{sessions: map[string]*running{"startup": s}}
	if _, err := r.initialSessionInfo(t.Context(), "startup"); reviewBrowserCode(err) != "engine_launch_failed" {
		t.Fatalf("startup reported an empty session after its page closed: %v", err)
	}
}
