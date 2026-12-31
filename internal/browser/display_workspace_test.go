package browser_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// This boundary runtime never spawns a browser. Run this file alone to keep
// workspace regressions separate from this directory's browser suites.
type nilBaseRuntime struct{ domain.BrowserRuntime }

type displayRuntime struct {
	nilBaseRuntime
	domain.UnimplementedWave3Runtime
	mu             sync.Mutex
	launches       []domain.RuntimeLaunch
	captureStarted chan struct{}
	stopError      error
	launchError    error
	identity       domain.IdentityCoverage
	geometry       *domain.SessionGeometry
}

func (r *displayRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{{ID: "chromium", Available: true}}, nil
}
func (r *displayRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (r *displayRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	r.mu.Lock()
	r.launches = append(r.launches, in)
	launchError := r.launchError
	r.mu.Unlock()
	info, err := r.Info(ctx, in.SessionID)
	if err != nil {
		return info, err
	}
	return info, launchError
}
func (r *displayRuntime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return domain.RuntimeSessionInfo{Identity: r.identity, Geometry: r.geometry, Version: "fixture", ActivePageID: new("page"), Pages: []domain.PageInfo{{ID: "page", URL: "https://example.test/research"}}}, nil
}
func (r *displayRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return nil, r.stopError
}
func (r *displayRuntime) Close() error                                        { return nil }
func (r *displayRuntime) SetRunScope(context.Context, string, []string) error { return nil }
func (r *displayRuntime) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return nil
}
func (r *displayRuntime) Observe(_ context.Context, id, _ string, _ ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{SessionID: id, PageID: "page", URL: "https://example.test/research", Revision: 1}, nil
}
func (r *displayRuntime) PageInfo(_ context.Context, _, _ string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "page", URL: "https://example.test/research", Revision: 1}, nil
}
func (r *displayRuntime) CapturePage(ctx context.Context, _ string, _ domain.PageCaptureInput) (domain.PageCapture, error) {
	close(r.captureStarted)
	<-ctx.Done()
	return domain.PageCapture{}, ctx.Err()
}
func (r *displayRuntime) Show(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	return r.Info(ctx, id)
}

func displayExecute(t *testing.T, w *workspace.Workspace, raw string, p domain.Principal) (domain.CommandResult, error) {
	t.Helper()
	var c domain.Command
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return domain.CommandResult{}, err
	}
	return w.Execute(context.Background(), c, p)
}

func TestDisplayDefaultsAndLegacyMapping(t *testing.T) {
	for _, tc := range []struct{ kind, fields, want string }{
		{"agent", "", "headless"}, {"human", "", "window"},
		{"human", `,"headless":true`, "headless"}, {"agent", `,"headless":false`, "window"},
	} {
		for _, command := range []string{"session.start", "session.quick"} {
			t.Run(command+"/"+tc.kind+tc.fields, func(t *testing.T) {
				r := &displayRuntime{}
				w, err := workspace.New(t.TempDir(), r)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				profileField := ""
				if command == "session.start" {
					profile, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"Saved identity"}}`, domain.Principal{Kind: "human", ID: "operator"})
					if err != nil {
						t.Fatal(err)
					}
					profileField = `,"profileId":"` + profile.Data.Profile.ID + `"`
				}
				result, err := displayExecute(t, w, `{"type":"`+command+`"`+profileField+tc.fields+`}`, domain.Principal{Kind: tc.kind, ID: "display-test"})
				if err != nil {
					t.Fatal(err)
				}
				encoded, _ := json.Marshal(result.Data.Session)
				var session struct {
					Display string `json:"display"`
				}
				_ = json.Unmarshal(encoded, &session)
				if session.Display != tc.want {
					t.Fatalf("want %s session, got %s", tc.want, encoded)
				}
			})
		}
	}
}

func TestReopenDoesNotDeleteQuickProfileWhenCleanupFails(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "operator"}
	started, err := w.Execute(context.Background(), domain.Command{Type: "session.quick", Display: domain.DisplayHeadless}, human)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.stopError = errors.New("cleanup not confirmed")
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.stopError = nil; r.mu.Unlock() }()
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.reopen", SessionID: started.Data.Session.ID, Display: domain.DisplayWindow}, human)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "browser_stop_failed" {
		t.Fatalf("unconfirmed cleanup reopened a browser: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profiles) != 1 || !state.Profiles[0].Disposable || len(state.Sessions) != 1 || !state.Sessions[0].CleanupPending {
		t.Fatalf("failed reopen lost its profile or started replacement: %+v, %+v", state.Profiles, state.Sessions)
	}
}

func TestFailedStartRetainsObservedIdentityGap(t *testing.T) {
	r := &displayRuntime{launchError: errors.New("identity setup failed"), identity: domain.IdentityCoverage{Coverage: "partial", Gaps: []domain.IdentityGap{{Context: "page", Field: "timezone", Reason: "verification_failed", At: "2026-10-10T00:00:00Z"}}}}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "operator"}
	profile, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"Identity"}}`, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: profile.Data.Profile.ID}, human)
	if err == nil {
		t.Fatal("identity setup failure was ignored")
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].Status == "running" || state.Sessions[0].FailureReason == nil || state.Sessions[0].EngineVersion != "fixture" || state.Sessions[0].Identity.Coverage != "partial" || len(state.Sessions[0].Identity.Gaps) != 1 || state.Sessions[0].Identity.Gaps[0].Field != "timezone" {
		t.Fatalf("failed launch discarded its observed identity gap: %+v", state.Sessions)
	}
}

func TestDisplayConflictRejectedBeforeLaunch(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.quick", Display: domain.DisplayBackground, Headless: new(true)}, domain.Principal{Kind: "human", ID: "display-test"})
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "validation_error" || !strings.Contains(coded.Message, "display") {
		t.Fatalf("expected display validation_error, got %v", err)
	}
	if len(r.launches) != 0 {
		t.Fatal("invalid display launched a browser")
	}
}

func TestUnsupportedDisplayRecordsFailedStart(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.quick", Engine: "fingerprint", Display: domain.DisplayBackground}, domain.Principal{Kind: "human", ID: "display-test"})
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "display_unsupported" {
		t.Fatalf("expected display_unsupported, got %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.launches) != 0 || len(state.Operations) != 1 || state.Operations[0].Status != "failed" {
		t.Fatalf("unsupported display was not a failed pre-launch operation: %+v", state.Operations)
	}
}

func TestReopenQuickKeepsProfileAndTakesHumanControl(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start, err := displayExecute(t, w, `{"type":"session.quick"}`, domain.Principal{Kind: "agent", ID: "client"})
	if err != nil {
		t.Fatal(err)
	}
	s := start.Data.Session
	result, err := displayExecute(t, w, `{"type":"session.reopen","sessionId":"`+s.ID+`","display":"window"}`, domain.Principal{Kind: "human", ID: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Data.Session.ID == s.ID || result.Data.Session.ProfileID != s.ProfileID || result.Data.Session.Control != "human" || result.Data.Session.Owner == nil || *result.Data.Session.Owner != "operator" {
		t.Fatalf("reopen did not replace the session with human control: %+v", result.Data.Session)
	}
	if len(result.State.Profiles) != 1 || !result.State.Profiles[0].Disposable {
		t.Fatal("reopen lost or persisted the Quick profile")
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: result.Data.Session.ID}, domain.Principal{Kind: "human", ID: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profiles) != 0 {
		t.Fatal("ordinary Stop no longer deletes Quick profile")
	}
}

func TestProfileTimezoneCanonicalAndExplicit(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "human", ID: "operator"}
	result, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"Identity","timezone":"Asia/Calcutta"}}`, p)
	if err != nil {
		t.Fatal(err)
	}
	if result.Data.Profile.Timezone != "Asia/Kolkata" {
		t.Fatalf("alias stayed %s", result.Data.Profile.Timezone)
	}
	for _, zone := range []string{"Local", ""} {
		_, err = displayExecute(t, w, `{"type":"profile.update","profileId":"`+result.Data.Profile.ID+`","input":{"timezone":"`+zone+`"}}`, p)
		if err == nil {
			t.Fatalf("ambiguous timezone %q accepted", zone)
		}
	}
}

func TestProfileUTCAliasesSaveCanonicalTimezone(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "human", ID: "operator"}
	for _, zone := range []string{"GMT", "Etc/GMT", "Etc/UTC", "Etc/Universal", "Universal", "Zulu", "UTC", "GMT0", "Greenwich", "Etc/Greenwich", "Etc/GMT0", "Etc/GMT+0", "Etc/GMT-0", "GMT+0", "GMT-0", "Etc/Zulu"} {
		t.Run(zone, func(t *testing.T) {
			result, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"UTC alias","timezone":"`+zone+`"}}`, p)
			if err != nil || result.Data.Profile.Timezone != "UTC" {
				t.Fatalf("saved %s: %+v, %v", zone, result.Data.Profile, err)
			}
			result, err = displayExecute(t, w, `{"type":"profile.update","profileId":"`+result.Data.Profile.ID+`","input":{"timezone":"`+zone+`"}}`, p)
			if err != nil || result.Data.Profile.Timezone != "UTC" {
				t.Fatalf("updated %s: %+v, %v", zone, result.Data.Profile, err)
			}
		})
	}
}

func TestShowRequiresHumanAndHeadedSession(t *testing.T) {
	r := &displayRuntime{}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "operator"}
	agent := domain.Principal{Kind: "agent", ID: "client"}
	start, err := displayExecute(t, w, `{"type":"session.quick","display":"background"}`, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.show", SessionID: start.Data.Session.ID}, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.show", SessionID: start.Data.Session.ID}, agent)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "human_required" {
		t.Fatalf("agent show: %v", err)
	}
}

func TestTaskRunsKeepWindowAndCannotReopen(t *testing.T) {
	r := &displayRuntime{captureStarted: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "operator"}
	profile, err := displayExecute(t, w, `{"type":"profile.create","input":{"name":"Portal"}}`, human)
	if err != nil {
		t.Fatal(err)
	}
	config := domain.TaskConfig{Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.Data.Profile.ID, Parameters: map[string]string{}, Source: domain.SourceSpec{URL: "https://example.test/research"}, Collection: domain.CollectionSpec{Rows: "[data-record]", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"}}, Next: domain.PaginationSpec{Kind: "none"}}, Limits: domain.DefaultRunLimits(), AllowedOrigins: []string{"https://example.test"}, InputMode: "rules", Formats: []string{"json"}}
	raw, _ := json.Marshal(map[string]any{"name": "Portal records", "config": config})
	saved, err := w.Execute(context.Background(), domain.Command{Type: "task.save", Input: raw, RequestID: "save"}, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "run.start", TaskID: saved.Data.Task.ID, RequestID: "start"}, human)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.captureStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not reach browser boundary")
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].Display != domain.DisplayWindow {
		t.Fatalf("Run changed display: %+v", state.Sessions)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.reopen", SessionID: state.Sessions[0].ID, Display: domain.DisplayWindow}, human)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "run_controls_session" {
		t.Fatalf("Run browser reopen: %v", err)
	}
}
