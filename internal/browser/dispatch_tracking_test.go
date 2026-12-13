package browser

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

type dispatchTestClient struct{ err error }

func (c dispatchTestClient) Event() <-chan *cdp.Event { return nil }
func (c dispatchTestClient) Call(_ context.Context, _, method string, _ interface{}) ([]byte, error) {
	if strings.HasPrefix(method, "Input.") {
		return nil, c.err
	}
	if method == "Target.attachToTarget" {
		return []byte(`{"sessionId":"test"}`), nil
	}
	return []byte(`{}`), nil
}

type preparationClient struct {
	inputs int
	failed bool
}

func (c *preparationClient) Event() <-chan *cdp.Event { return nil }
func (c *preparationClient) Call(_ context.Context, _, method string, _ interface{}) ([]byte, error) {
	if strings.HasPrefix(method, "Input.") {
		c.inputs++
	}
	if method == "Target.activateTarget" {
		c.failed = true
		return nil, errors.New("target activation failed")
	}
	if method == "Target.attachToTarget" {
		return []byte(`{"sessionId":"test"}`), nil
	}
	return []byte(`{}`), nil
}

func TestPageActivationFailureIsNotDispatch(t *testing.T) {
	client := &preparationClient{}
	r := New(t.TempDir())
	t.Cleanup(r.runtimeCancel)
	b := rod.New().NoDefaultDevice().Context(r.runtimeCtx).Client(client)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	page, err := b.PageFromTarget("test")
	if err != nil {
		t.Fatal(err)
	}
	p := &pageState{id: "page", page: page, revision: 1}
	r.sessions["session"] = &running{browser: b, active: "page", pages: map[string]*pageState{"page": p}, input: domain.RuntimeLaunch{Display: domain.DisplayHeadless, Profile: domain.Profile{Engine: "chromium"}}}
	err = r.Act(context.Background(), "session", domain.BrowserAction{Type: "switchPage", PageID: "page"})
	var tracked interface{ DispatchedValue() bool }
	if !client.failed || !errors.As(err, &tracked) || tracked.DispatchedValue() || client.inputs != 0 {
		t.Fatalf("activation preparation failure: reached=%v metadata=%v inputs=%d error=%v", client.failed, tracked, client.inputs, err)
	}
	assertDispatchWorkspaceOutcome(t, err, false, "session.act")
}

func dispatchTestSession(t *testing.T, cause error) *Runtime {
	t.Helper()
	r := New(t.TempDir())
	t.Cleanup(r.runtimeCancel)
	b := rod.New().NoDefaultDevice().Context(r.runtimeCtx).Client(dispatchTestClient{err: cause})
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	p, err := b.PageFromTarget("test")
	if err != nil {
		t.Fatal(err)
	}
	page := &pageState{id: "page", page: p, revision: 1}
	r.sessions["session"] = &running{browser: b, active: "page", pages: map[string]*pageState{"page": page}, input: domain.RuntimeLaunch{Profile: domain.Profile{Engine: "chromium"}}}
	return r
}

func TestBrowserActionErrorsCarryDispatch(t *testing.T) {
	for _, code := range []string{"STALE_OBSERVATION", "ACTION_CANCELLED"} {
		for _, mode := range []domain.InputMode{"instant", "natural"} {
			for _, after := range []bool{false, true} {
				name := code + "/" + string(mode) + "/before"
				if after {
					name = code + "/" + string(mode) + "/after"
				}
				t.Run(name, func(t *testing.T) {
					cause := failure(code, "The browser rejected this input.")
					if code == "ACTION_CANCELLED" {
						cause = context.Canceled
					}
					r := dispatchTestSession(t, cause)
					ctx := context.Background()
					a := domain.BrowserAction{Type: "press", Key: "Enter"}
					if !after {
						if code == "STALE_OBSERVATION" {
							a = domain.BrowserAction{Type: "click", Ref: "expired"}
						} else {
							var cancel context.CancelFunc
							ctx, cancel = context.WithCancel(ctx)
							cancel()
						}
					}
					err := r.Act(ctx, "session", a, domain.InputPolicy{Mode: mode})
					var coded *Error
					if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), code) {
						t.Fatalf("error code changed: %v", err)
					}
					var tracked interface{ DispatchedValue() bool }
					if !errors.As(err, &tracked) || tracked.DispatchedValue() != after {
						t.Errorf("dispatched=%v, metadata=%v, error=%v", after, tracked, err)
					}
					if after && code == "STALE_OBSERVATION" && err.Error() != cause.Error() {
						t.Errorf("error message changed: %v", err)
					}
				})
			}
		}
	}
}

type tabDispatchTestClient struct {
	coordinatorPeer
	events chan *cdp.Event
}

func (c *tabDispatchTestClient) Event() <-chan *cdp.Event { return c.events }

func TestClosePageReconcilesReplacementBeforeActivation(t *testing.T) {
	for _, tt := range []struct {
		name     string
		engine   domain.EngineKind
		display  domain.DisplayMode
		activate bool
		cancel   bool
	}{
		{"worker", "fingerprint", domain.DisplayWindow, true, false},
		{"headless-cancelled", "chromium", domain.DisplayHeadless, true, true},
		{"native-window", "chromium", domain.DisplayWindow, false, false},
		{"native-background", "chromium", domain.DisplayBackground, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			r := New(t.TempDir())
			t.Cleanup(r.runtimeCancel)
			client := &tabDispatchTestClient{events: make(chan *cdp.Event, 1)}
			defer close(client.events)
			var s *running
			var calls []string
			client.call = func(callCtx context.Context, session, method string, params any) ([]byte, error) {
				switch method {
				case "Target.attachToTarget":
					return []byte(`{"sessionId":"` + params.(proto.TargetAttachToTarget).TargetID + `-session"}`), nil
				case "Page.close":
					calls = append(calls, "close "+session)
					client.events <- &cdp.Event{Method: "Target.targetDestroyed", Params: []byte(`{"targetId":"active"}`)}
				case "Target.getTargets":
					calls = append(calls, "list")
					if s.active != "a-dead-popup" {
						t.Errorf("fallback before reconciliation=%q, want a-dead-popup", s.active)
					}
					return []byte(`{"targetInfos":[{"targetId":"z-live","type":"page","url":"about:blank"},{"targetId":"b-live","type":"page","url":"about:blank"}]}`), nil
				case "Target.activateTarget":
					calls = append(calls, "activate "+string(params.(proto.TargetActivateTarget).TargetID))
					if tt.cancel {
						cancel()
						return nil, callCtx.Err()
					}
				case "Page.stopLoading":
					calls = append(calls, "stop loading "+session)
				}
				return []byte(`{}`), nil
			}
			b := rod.New().NoDefaultDevice().Context(r.runtimeCtx).Client(client)
			if err := b.Connect(); err != nil {
				t.Fatal(err)
			}
			s = &running{
				browser: b, active: "active",
				input:   domain.RuntimeLaunch{Profile: domain.Profile{Engine: tt.engine}, Display: tt.display},
				pages:   map[string]*pageState{},
				targets: map[proto.TargetTargetID]*coordinatedTarget{},
			}
			for _, id := range []string{"active", "a-dead-popup", "b-live", "z-live"} {
				target := &proto.TargetTargetInfo{TargetID: proto.TargetTargetID(id), Type: "page", URL: "about:blank"}
				p, err := b.PageFromTarget(target.TargetID)
				if err != nil {
					t.Fatal(err)
				}
				ready := make(chan struct{})
				close(ready)
				s.targets[target.TargetID] = &coordinatedTarget{info: target, included: true, done: ready}
				s.pages[id] = &pageState{id: id, page: p}
			}
			r.sessions["session"] = s
			err := r.Act(ctx, "session", domain.BrowserAction{Type: "closePage", PageID: "active"})
			if tt.cancel {
				assertDispatchWorkspaceOutcome(t, err, true, "session.act")
			} else if err != nil {
				t.Fatal(err)
			}
			want := []string{"close active-session"}
			if tt.activate {
				want = append(want, "list", "activate b-live")
				if s.active != "b-live" || s.pages["a-dead-popup"] != nil {
					t.Errorf("active=%q, dead popup tracked=%t, want b-live with the popup removed", s.active, s.pages["a-dead-popup"] != nil)
				}
			}
			if !slices.Equal(calls, want) {
				t.Errorf("tab calls=%v, want %v", calls, want)
			}
		})
	}
}

func TestNewPageCancelledDuringActivationDoesNotStopPreviousPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var s *running
	var calls []string
	peer := &coordinatorPeer{call: func(callCtx context.Context, session, method string, params any) ([]byte, error) {
		switch method {
		case "Target.createTarget":
			if err := registerSetupPage(s, &proto.TargetTargetInfo{TargetID: "new", Type: "page", URL: "about:blank"}, true); err != nil {
				return nil, err
			}
			return []byte(`{"targetId":"new"}`), nil
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"` + params.(proto.TargetAttachToTarget).TargetID + `-session"}`), nil
		case "Target.activateTarget":
			calls = append(calls, "activate "+string(params.(proto.TargetActivateTarget).TargetID))
			cancel()
			return nil, callCtx.Err()
		case "Target.closeTarget":
			calls = append(calls, "close "+string(params.(proto.TargetCloseTarget).TargetID))
		case "Page.stopLoading":
			calls = append(calls, "stop loading "+session)
		}
		return []byte(`{}`), nil
	}}
	s, _ = coordinatorFixture(t, peer, "worker", "https://example.test")
	s.input.Display = domain.DisplayHeadless
	if err := registerSetupPage(s, &proto.TargetTargetInfo{TargetID: "previous", Type: "page", URL: "about:blank"}, true); err != nil {
		t.Fatal(err)
	}
	r := New(t.TempDir())
	t.Cleanup(r.runtimeCancel)
	r.sessions["session"] = s
	err := r.Act(ctx, "session", domain.BrowserAction{Type: "newPage", URL: "https://example.test"})
	assertDispatchWorkspaceOutcome(t, err, true, "session.act")
	if want := []string{"activate new", "close new"}; !slices.Equal(calls, want) {
		t.Errorf("tab calls=%v, want %v", calls, want)
	}
}

func TestCancelledInputGuardRefusesAfterSplitWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	peer := &coordinatorPeer{call: func(_ context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"page","loaderId":"L1","securityOrigin":"https://example.test","url":"https://example.test/"}}}`), nil
		case "Runtime.callFunctionOn":
			cancel()
			return []byte(`{"result":{"type":"object","value":{"docOk":true,"elOk":true,"focused":true}}}`), nil
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", "https://example.test")
	doc := frameDocument{
		frame:    "page",
		session:  target.session,
		target:   target.info.TargetID,
		epoch:    1,
		backend:  42,
		world:    11,
		loaderID: "L1",
		origin:   "https://example.test",
		url:      "https://example.test/",
	}
	p := &pageState{
		id:              "page",
		owner:           s,
		revision:        1,
		documentCounter: 1,
		documents:       map[proto.PageFrameID]frameDocument{"page": doc},
	}
	node := locatedNode{
		document: doc,
		backend:  42,
		element: &nodeHandle{
			Object: &proto.RuntimeRemoteObject{ObjectID: "el-1"},
			client: targetSession{s, target.session, ctx},
		},
	}
	guard := newTargetGuard(p, node, 1)
	if err := guard.verifyDocumentAndFocus(ctx); ownerErrorCode(err) != "ACTION_CANCELLED" {
		t.Fatalf("cancelled split input guard succeeded or returned wrong error: %v", err)
	}
}
