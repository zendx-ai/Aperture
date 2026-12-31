package browser

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestBrowserDispatchErrorsDetermineWorkspaceOutcome(t *testing.T) {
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
					var tracked interface{ DispatchedValue() bool }
					if !errors.As(err, &tracked) || tracked.DispatchedValue() != after {
						t.Fatalf("dispatched=%v, metadata=%v, error=%v", after, tracked, err)
					}
					for _, command := range []string{"session.act", "proposal.approve", "session.bind"} {
						assertDispatchWorkspaceOutcome(t, err, after, command)
					}
				})
			}
		}
	}
}

type nilBaseRuntime struct{ domain.BrowserRuntime }

type dispatchOutcomeRuntime struct {
	nilBaseRuntime
	domain.UnimplementedWave3Runtime
	err error
}

func (r dispatchOutcomeRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{{ID: "chromium", Available: true}}, nil
}
func (r dispatchOutcomeRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (r dispatchOutcomeRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return r.Info(ctx, in.SessionID)
}
func (r dispatchOutcomeRuntime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	page := "page"
	return domain.RuntimeSessionInfo{Version: "test", ActivePageID: &page, Pages: []domain.PageInfo{{ID: page, URL: "https://example.test"}}}, nil
}
func (r dispatchOutcomeRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (r dispatchOutcomeRuntime) Close() error { return nil }
func (r dispatchOutcomeRuntime) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return r.err
}
func (r dispatchOutcomeRuntime) Observe(_ context.Context, session, _ string, options ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{SessionID: session, PageID: "page", URL: "https://example.test", Revision: 1}, nil
}
func (r dispatchOutcomeRuntime) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "page", URL: "https://example.test", Revision: 1}, nil
}
func (r dispatchOutcomeRuntime) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return "draft", nil
}
func (r dispatchOutcomeRuntime) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{}, nil
}
func (r dispatchOutcomeRuntime) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{PageID: "page", Revision: 1, Kind: "text"}, nil
}

func assertDispatchWorkspaceOutcome(t *testing.T, browserErr error, after bool, command string) {
	t.Helper()
	w, err := workspace.New(t.TempDir(), dispatchOutcomeRuntime{err: browserErr})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "dispatch-test"}
	execute := func(c domain.Command) domain.CommandResult {
		t.Helper()
		result, err := w.Execute(context.Background(), c, human)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	quick := execute(domain.Command{Type: "session.quick"})
	action := &domain.BrowserAction{Type: "press", Key: "Enter"}
	if command == "proposal.approve" {
		prepared := execute(domain.Command{Type: "proposal.create", SessionID: quick.Data.Session.ID, Title: "Send input", Action: action, Verification: &domain.Verification{Text: "Input received"}})
		execute(domain.Command{Type: "proposal.approve", ProposalID: prepared.Data.Proposal.ID})
	} else if command == "session.bind" {
		input, err := json.Marshal(domain.FieldBinding{Selector: "#field", Value: domain.ValueRef{Kind: "text", Text: new("value")}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = w.Execute(context.Background(), domain.Command{Type: command, SessionID: quick.Data.Session.ID, Input: input, RequestID: "binding"}, human)
		if err == nil {
			t.Fatal("binding failure was lost")
		}
	} else {
		_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: quick.Data.Session.ID, Action: action}, human)
		if err == nil {
			t.Fatal("input failure was lost")
		}
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "failed"
	if after {
		want = "uncertain"
	}
	if len(state.Operations) != 1 || state.Operations[0].Status != want {
		t.Fatalf("command=%s, expected %s receipt, got %+v", command, want, state.Operations)
	}
	if command == "proposal.approve" && (len(state.Proposals) != 1 || state.Proposals[0].Status != want) {
		t.Fatalf("expected %s proposal, got %+v", want, state.Proposals)
	}
}
