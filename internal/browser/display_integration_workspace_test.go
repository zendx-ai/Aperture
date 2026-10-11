package browser_test

import (
	"context"
	"errors"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type unsupportedShowRuntime struct{ displayRuntime }

func (r *unsupportedShowRuntime) Show(context.Context, string) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, &browser.Error{Code: "DISPLAY_UNSUPPORTED", Message: "This engine has no native window. Use the workspace preview."}
}

func TestRuntimeShowUnsupportedDisplayReturnsConflict(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &unsupportedShowRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "operator"}
	started, err := w.Execute(context.Background(), domain.Command{Type: "session.quick", Engine: "fingerprint", Display: domain.DisplayWindow}, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.show", SessionID: started.Data.Session.ID}, human)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "display_unsupported" || coded.StatusCode != 409 {
		t.Fatalf("runtime Show rejection must be a display conflict: %v", err)
	}
}

type takeoverGeometryRuntime struct{ displayRuntime }

func (r *takeoverGeometryRuntime) WindowTakenOver(string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	geometry := *r.geometry
	geometry.Verified = false
	geometry.Reason = "user_window_state"
	r.geometry = &geometry
}

func TestFailedReopenCleansDisposableProfileAfterConfirmedReplacementCleanup(t *testing.T) {
	for _, disposable := range []bool{true, false} {
		t.Run(map[bool]string{true: "quick", false: "saved"}[disposable], func(t *testing.T) {
			r := &displayRuntime{}
			w, err := workspace.New(t.TempDir(), r)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			human := domain.Principal{Kind: "human", ID: "operator"}
			command := domain.Command{Type: "session.quick", Display: domain.DisplayHeadless}
			if !disposable {
				profile, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"Saved identity"}}`, human)
				if err != nil {
					t.Fatal(err)
				}
				command.Type, command.ProfileID = "session.start", profile.Data.Profile.ID
			}
			started, err := w.Execute(context.Background(), command, human)
			if err != nil {
				t.Fatal(err)
			}
			r.mu.Lock()
			r.launchError = errors.New("replacement engine failed")
			r.mu.Unlock()
			_, err = w.Execute(context.Background(), domain.Command{Type: "session.reopen", SessionID: started.Data.Session.ID, Display: domain.DisplayWindow}, human)
			if err == nil {
				t.Fatal("failed replacement launch succeeded")
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if disposable {
				if len(state.Profiles) != 0 || len(state.Sessions) != 0 {
					t.Fatalf("confirmed failed Reopen left an orphan Quick identity: %+v, %+v", state.Profiles, state.Sessions)
				}
			} else if len(state.Profiles) != 1 || state.Profiles[0].ID != started.Data.Session.ProfileID || state.Profiles[0].Disposable {
				t.Fatalf("failed Reopen deleted a saved identity: %+v", state.Profiles)
			}
		})
	}
}

func TestHumanControlInvalidatesVerifiedWindowGeometry(t *testing.T) {
	for _, command := range []string{"session.takeover", "session.resume"} {
		t.Run(command, func(t *testing.T) {
			r := &takeoverGeometryRuntime{displayRuntime{geometry: &domain.SessionGeometry{
				Requested: domain.Viewport{Width: 1280, Height: 720},
				Observed:  domain.ObservedGeometry{InnerWidth: 1280, InnerHeight: 720},
				Verified:  true,
			}}}
			w, err := workspace.New(t.TempDir(), r)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			agent := domain.Principal{Kind: "agent", ID: "client"}
			started, err := w.Execute(context.Background(), domain.Command{Type: "session.quick", Display: domain.DisplayWindow}, agent)
			if err != nil {
				t.Fatal(err)
			}
			if started.Data.Session.Geometry == nil || !started.Data.Session.Geometry.Verified {
				t.Fatal("fixture did not start with verified geometry")
			}
			if command == "session.resume" {
				_, err = w.Execute(context.Background(), domain.Command{Type: "session.attention", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Reason: "Human review"}, agent)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err = w.Execute(context.Background(), domain.Command{Type: command, SessionID: started.Data.Session.ID}, agent); err == nil {
				t.Fatal("agent acquired human control")
			}
			before, err := w.State(context.Background())
			if err != nil || len(before.Sessions) != 1 || !before.Sessions[0].Geometry.Verified {
				t.Fatalf("rejected control change invalidated geometry: %+v, %v", before.Sessions, err)
			}
			result, err := w.Execute(context.Background(), domain.Command{Type: command, SessionID: started.Data.Session.ID}, domain.Principal{Kind: "human", ID: "operator"})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.State.Sessions) != 1 || result.State.Sessions[0].Control != "human" || result.State.Sessions[0].Geometry == nil || result.State.Sessions[0].Geometry.Verified || result.State.Sessions[0].Geometry.Reason != "user_window_state" {
				t.Fatalf("human control retained automatic geometry verification: %+v", result.State.Sessions)
			}
		})
	}
}
