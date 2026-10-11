package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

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
	failMethod string
	inputs     int
}

func (c *preparationClient) Event() <-chan *cdp.Event { return nil }
func (c *preparationClient) Call(_ context.Context, _, method string, params interface{}) ([]byte, error) {
	if strings.HasPrefix(method, "Input.") {
		c.inputs++
	}
	if method == c.failMethod {
		return nil, errors.New("target preparation failed")
	}
	if method == "Target.attachToTarget" {
		return []byte(`{"sessionId":"test"}`), nil
	}
	if method == "Runtime.evaluate" {
		return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
	}
	if method == "Runtime.callFunctionOn" {
		data, _ := json.Marshal(params)
		var request struct {
			FunctionDeclaration string
			ReturnByValue       bool
		}
		if err := json.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		if !request.ReturnByValue {
			return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
		}
		return []byte(`{"result":{"type":"boolean","value":true}}`), nil
	}
	return []byte(`{}`), nil
}

func TestActionPreparationFailuresAreNotDispatch(t *testing.T) {
	for _, action := range []string{"click", "fill", "type", "switchPage"} {
		for _, mode := range []domain.InputMode{"instant", "natural"} {
			t.Run(action+"/"+string(mode), func(t *testing.T) {
				method := "DOM.scrollIntoViewIfNeeded"
				if action == "fill" || action == "type" {
					method = "DOM.focus"
				}
				if action == "switchPage" {
					method = "Target.activateTarget"
				}
				client := &preparationClient{failMethod: method}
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
				el, err := page.ElementFromObject(&proto.RuntimeRemoteObject{Type: proto.RuntimeRemoteObjectTypeObject, Subtype: proto.RuntimeRemoteObjectSubtypeNode, ObjectID: "element"})
				if err != nil {
					t.Fatal(err)
				}
				p := &pageState{id: "page", page: page, revision: 1, refs: map[string]*rod.Element{"target": el}}
				r.sessions["session"] = &running{browser: b, active: "page", pages: map[string]*pageState{"page": p}, input: domain.RuntimeLaunch{Display: domain.DisplayHeadless, Profile: domain.Profile{Engine: "chromium"}}}
				err = r.Act(context.Background(), "session", domain.BrowserAction{Type: action, Ref: "target", PageID: "page", Text: "value"}, domain.InputPolicy{Mode: mode})
				var tracked interface{ DispatchedValue() bool }
				if !errors.As(err, &tracked) || tracked.DispatchedValue() || client.inputs != 0 {
					t.Fatalf("preparation dispatched input: metadata=%v inputs=%d error=%v", tracked, client.inputs, err)
				}
				assertDispatchWorkspaceOutcome(t, err, false, "session.act")
			})
		}
	}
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
	page := &pageState{id: "page", page: p, revision: 1, refs: map[string]*rod.Element{}}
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
					if !errors.As(err, &coded) || coded.CodeValue() != code {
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
