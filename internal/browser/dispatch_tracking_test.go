package browser

import (
	"context"
	"errors"
	"strings"
	"testing"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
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
