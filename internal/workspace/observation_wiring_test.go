package workspace_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type observationRuntime struct {
	*fakeBrowser
	dir     string
	options domain.ObserveOptions
	page    string
	failure error
}

const observationFile = `{"snapshotId":"full-snapshot","elements":[{"ref":"node","name":"Submit"}],"text":"Complete filtered snapshot"}`

func (b *observationRuntime) Observe(_ context.Context, sid, page string, options ...domain.ObserveOptions) (domain.Observation, error) {
	b.page = page
	if len(options) == 1 {
		b.options = options[0]
		b.options.RegisterArtifact = nil
	}
	if b.failure != nil {
		return domain.Observation{}, b.failure
	}
	if err := os.WriteFile(filepath.Join(b.dir, "artifacts", "observation-output"), []byte(observationFile), 0600); err != nil {
		return domain.Observation{}, err
	}
	observation := domain.Observation{SessionID: sid, PageID: "page-1", SnapshotID: "full-snapshot", Diff: &domain.ObservationDiff{}, Artifact: &domain.Artifact{ID: "observation-output", Kind: "observation", Name: "observation.json", MIMEType: "application/json", Bytes: int64(len(observationFile))}}
	if len(options) != 1 || options[0].RegisterArtifact == nil {
		return domain.Observation{}, fmt.Errorf("artifact registration was not supplied")
	}
	if err := options[0].RegisterArtifact(observation.Artifact); err != nil {
		_ = os.Remove(filepath.Join(b.dir, "artifacts", observation.Artifact.ID))
		return domain.Observation{}, err
	}
	return observation, nil
}

func TestObservationOptionsAndFullArtifactThroughWorkspace(t *testing.T) {
	for _, registrationFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "published", true: "registration failure"}[registrationFailure], func(t *testing.T) {
			dir := t.TempDir()
			b := &observationRuntime{fakeBrowser: newFake(), dir: dir}
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			started := run(t, w, domain.Command{Type: "session.quick"}, agent)
			if registrationFailure {
				db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err = db.Exec(`CREATE TRIGGER reject_observation_path BEFORE INSERT ON documents WHEN NEW.kind='artifact-path' BEGIN SELECT RAISE(ABORT,'artifact registration failed'); END`); err != nil {
					t.Fatal(err)
				}
			}
			unrelated := filepath.Join(dir, "artifacts", "existing-output")
			if err := os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			command := domain.Command{Type: "session.observe", SessionID: started.Data.Session.ID, PageID: "requested-page", Find: "Submit", Scope: &domain.ObservationScope{Ref: "scope-node"}, InteractiveOnly: new(true), MaxElements: new(5), Diff: new(true), ToFile: new(true)}
			result, err := w.Execute(context.Background(), command, agent)
			want := domain.ObserveOptions{Find: "Submit", Scope: &domain.ObservationScope{Ref: "scope-node"}, InteractiveOnly: new(true), MaxElements: new(5), Diff: new(true), ToFile: new(true)}
			if code(err) == "not_implemented" || !reflect.DeepEqual(b.options, want) || b.page != "requested-page" {
				t.Fatalf("observation options did not reach runtime: options=%+v page=%q error=%v", b.options, b.page, err)
			}
			if registrationFailure {
				if err == nil {
					t.Fatal("failed registration was acknowledged")
				}
				if _, err := os.Stat(filepath.Join(dir, "artifacts", "observation-output")); !os.IsNotExist(err) {
					t.Fatalf("failed registration retained its file: %v", err)
				}
				if _, _, _, err := w.ArtifactFile("observation-output"); err == nil {
					t.Fatal("failed transaction published an artifact")
				}
			} else {
				if err != nil || result.Data.Observation == nil || result.Data.Observation.Diff == nil {
					t.Fatalf("diff response: %+v %v", result.Data, err)
				}
				path, _, mime, err := w.ArtifactFile("observation-output")
				if err != nil || mime != "application/json" {
					t.Fatalf("registered observation: %s %v", mime, err)
				}
				content, err := os.ReadFile(path)
				if err != nil || string(content) != observationFile {
					t.Fatalf("full snapshot was replaced by inline diff: %s %v", content, err)
				}
				if result.Data.Observation.Artifact.ProfileID == nil || *result.Data.Observation.Artifact.ProfileID != started.Data.Session.ProfileID {
					t.Fatal("artifact profile missing")
				}
			}
			if content, err := os.ReadFile(unrelated); err != nil || string(content) != "keep" {
				t.Fatalf("registration touched another artifact: %s %v", content, err)
			}
		})
	}
}

func TestObservationScopeViolationRevokesControl(t *testing.T) {
	b := &observationRuntime{fakeBrowser: newFake(), failure: &workspace.Error{Code: "scope_violation", Message: "Review allowed origins.", StatusCode: 403}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	sid := started.Data.Session.ID
	if _, err = w.Execute(context.Background(), domain.Command{Type: "session.observe", SessionID: sid}, agent); code(err) != "scope_violation" {
		t.Fatalf("scope rejection: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].Control != "attention" || state.Sessions[0].Generation <= started.Data.Session.Generation || state.Sessions[0].Owner != nil {
		t.Fatalf("scope violation retained mediated control: %+v", state.Sessions[0])
	}
	if _, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, agent); code(err) != "stale_lease" {
		t.Fatalf("scope violation retained lease: %v", err)
	}
}

func TestHumanObservationScopeViolationPreservesControl(t *testing.T) {
	b := &observationRuntime{fakeBrowser: newFake(), failure: &workspace.Error{Code: "scope_violation", Message: "Review allowed origins.", StatusCode: 403}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, human)
	taken := run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
	if _, err := w.Execute(t.Context(), domain.Command{Type: "session.observe", SessionID: started.Data.Session.ID}, human); code(err) != "scope_violation" {
		t.Fatalf("scope error: %v", err)
	}
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].Control != "human" || state.Sessions[0].Generation != taken.Data.Session.Generation {
		t.Fatalf("scope error revoked a person's control: %+v", state.Sessions[0])
	}
}

type scopeWriteRuntime struct{ *outcomeBrowser }

func (b *scopeWriteRuntime) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{PageID: "page-1", Revision: 1, Value: "draft", Kind: "text"}, nil
}

func TestDispatchedScopeFailureRevokesControlAcrossWrites(t *testing.T) {
	for _, commandType := range []string{"session.act", "session.bind", "proposal.approve", "proposal.create"} {
		t.Run(commandType, func(t *testing.T) {
			failure := dispatchFailure{error: &workspace.Error{Code: "scope_violation", Message: "Review allowed origins.", StatusCode: 403}, dispatched: true}
			b := &scopeWriteRuntime{outcomeBrowser: &outcomeBrowser{fakeBrowser: newFake(), failure: failure}}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Scope write", "allowUnattendedWrites": commandType == "proposal.create"})}, human).Data.Profile
			started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
			sid := started.Data.Session.ID
			generation := started.Data.Session.Generation
			command := domain.Command{Type: commandType, SessionID: sid, Lease: started.Data.Lease}
			actor := agent
			switch commandType {
			case "session.act":
				command.Action = &domain.BrowserAction{Type: "click", Selector: "#submit"}
			case "session.bind":
				command.RequestID = "scope-binding"
				command.Input = raw(domain.FieldBinding{Selector: "#draft", Value: domain.ValueRef{Kind: "text", Text: new("draft")}})
			case "proposal.approve", "proposal.create":
				prepared := domain.Command{Type: "proposal.create", SessionID: sid, Lease: started.Data.Lease, Title: "Reviewed write", Action: &domain.BrowserAction{Type: "click", Selector: "#submit"}, Verification: &domain.Verification{Selector: "#receipt"}}
				if commandType == "proposal.approve" {
					proposal := run(t, w, prepared, agent).Data.Proposal
					taken := run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
					generation = taken.Data.Session.Generation
					command = domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}
					actor = human
				} else {
					command = prepared
				}
			}
			result, err := w.Execute(context.Background(), command, actor)
			if commandType == "session.act" || commandType == "session.bind" {
				if code(err) != "scope_violation" {
					t.Fatalf("write error: %v", err)
				}
			} else if err != nil || result.Data.Proposal == nil || result.Data.Proposal.Status != "uncertain" {
				t.Fatalf("proposal lost dispatched uncertainty: %+v %v", result.Data, err)
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if actor.Kind == "human" {
				if state.Sessions[0].Control != "human" || state.Sessions[0].Generation != generation {
					t.Fatalf("scope failure revoked human control: %+v", state.Sessions[0])
				}
			} else if state.Sessions[0].Control != "attention" || state.Sessions[0].Generation <= generation || state.Sessions[0].Owner != nil {
				t.Fatalf("scope failure retained control: %+v", state.Sessions[0])
			}
			if len(state.Operations) != 1 || state.Operations[0].Status != "uncertain" {
				t.Fatalf("scope transition changed operation evidence: %+v", state.Operations)
			}
			if _, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, agent); code(err) != "stale_lease" {
				t.Fatalf("scope failure retained lease: %v", err)
			}
		})
	}
}

type scopeBindingRunRuntime struct{ *collectingBrowser }

func (b *scopeBindingRunRuntime) Act(ctx context.Context, sid string, action domain.BrowserAction, policies ...domain.InputPolicy) error {
	if action.Type == "fill" {
		return dispatchFailure{error: &workspace.Error{Code: "scope_violation", Message: "Review allowed origins.", StatusCode: 403}, dispatched: true}
	}
	return b.collectingBrowser.Act(ctx, sid, action, policies...)
}

func TestRunBindingScopeFailureKeepsScopeCause(t *testing.T) {
	b := &scopeBindingRunRuntime{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Scoped Run"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Source.Bindings = []domain.FieldBinding{{Selector: "#draft", Value: domain.ValueRef{Kind: "parameter", Name: "query"}}}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "scope-task", Input: raw(map[string]any{"name": "Scoped bindings", "config": config})}, human).Data.Task
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "scope-run"}, agent).Data.Run
	waiting := waitRun(t, w, started.ID, "waiting-human")
	if waiting.Result.StopReason != "scope_violation" || waiting.LastError != "Review allowed origins." || waiting.Attention == nil || waiting.Attention.Code != "scope_violation" {
		t.Fatalf("Run lost binding scope cause: %+v", waiting)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].Control != "attention" || state.Sessions[0].Owner != nil {
		t.Fatalf("Run scope failure retained session control: %+v", state.Sessions)
	}
	bindings := 0
	for _, operation := range state.Operations {
		if operation.Type == "session.bind" {
			bindings++
			if operation.Status != "uncertain" {
				t.Fatalf("Run scope failure lost binding uncertainty: %+v", operation)
			}
		}
	}
	if bindings != 1 {
		t.Fatalf("Run scope failure lost binding receipt: %+v", state.Operations)
	}
}

type scopeTakeoverRuntime struct {
	*fakeBrowser
	entered chan struct{}
}

func (b *scopeTakeoverRuntime) Act(ctx context.Context, _ string, _ domain.BrowserAction, _ ...domain.InputPolicy) error {
	close(b.entered)
	<-ctx.Done()
	return dispatchFailure{error: &workspace.Error{Code: "scope_violation", Message: "Review allowed origins.", StatusCode: 403}, dispatched: true}
}

func TestTakeoverCancellationPreservesScopeViolation(t *testing.T) {
	b := &scopeTakeoverRuntime{fakeBrowser: newFake(), entered: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	sid := started.Data.Session.ID
	finished := make(chan error, 1)
	go func() {
		_, err := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#submit"}}, agent)
		finished <- err
	}()
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("input did not start")
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	err = <-finished
	state, stateErr := w.State(context.Background())
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	if code(err) != "scope_violation" || state.Sessions[0].Control != "human" {
		t.Fatalf("takeover hid scope violation: code=%s control=%s", code(err), state.Sessions[0].Control)
	}
}
