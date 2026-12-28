package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"aperture/internal/domain"
)

type cleanupPlanTestBrowser struct {
	whiteboxTestBrowser
	stops, processChecks int
	processCheckErr      error
}

func (b *cleanupPlanTestBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	b.stops++
	return nil, nil
}

func (b *cleanupPlanTestBrowser) ConfirmProfileProcessesAbsent(context.Context, string) error {
	b.processChecks++
	return b.processCheckErr
}

func openCleanupPlanWorkspace(t *testing.T) (*Workspace, *cleanupPlanTestBrowser) {
	t.Helper()
	b := &cleanupPlanTestBrowser{}
	w, err := New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w, b
}

func putCleanupPlanRecord(t *testing.T, w *Workspace, kind, id string, record any) {
	t.Helper()
	if err := w.store.Set(kind, id, record, nil); err != nil {
		t.Fatal(err)
	}
}

func putCleanupPlanSession(t *testing.T, w *Workspace, s domain.Session) {
	t.Helper()
	if err := w.store.SaveSession(s.ID, s.ProfileID, s.Status, s, new("")); err != nil {
		t.Fatal(err)
	}
}

func readCleanupPlan(t *testing.T, w *Workspace, id string) *domain.ProfileCleanupPlan {
	t.Helper()
	p, err := w.profileCleanupPlan(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func assertCleanupPlanBlocker(t *testing.T, stage domain.ProfileCleanupStage, kind, id, reason, action string) {
	t.Helper()
	want := cleanupBlocker(kind, id, reason, action)
	for _, got := range stage.Blockers {
		if got == want {
			return
		}
	}
	t.Errorf("missing blocker %+v in %+v", want, stage)
}

func TestProfileCleanupPlanTracksReservationsWithoutChangingState(t *testing.T) {
	w, b := openCleanupPlanWorkspace(t)
	p := domain.Profile{ID: "saved", Name: "private profile name"}
	putCleanupPlanRecord(t, w, "profile", p.ID, p)
	dir := filepath.Join(w.dataDir, "profiles", p.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "private")
	if err := os.WriteFile(file, []byte("private file content"), 0600); err != nil {
		t.Fatal(err)
	}

	sessions := []domain.Session{
		{ID: "human-session", ProfileID: p.ID, Status: "running", Control: "human", Owner: new("private owner")},
		{ID: "pending-session", ProfileID: p.ID, Status: "crashed", Control: "attention", CleanupPending: true, AttentionReason: new("private attention reason")},
		{ID: "starting-session", ProfileID: "starting-profile", Status: "starting"},
		{ID: "external-session", ProfileID: "external-profile", Status: "running", Control: "external", External: &domain.ExternalControl{Connected: true}},
		{ID: "legacy-crash", ProfileID: p.ID, Status: "crashed"},
		{ID: "unrelated-session", ProfileID: "unrelated", Status: "running"},
	}
	for _, id := range []string{"starting-profile", "external-profile"} {
		putCleanupPlanRecord(t, w, "profile", id, domain.Profile{ID: id})
	}
	for _, s := range sessions {
		putCleanupPlanSession(t, w, s)
	}
	config := domain.TaskConfig{ProfileID: p.ID, Collection: domain.CollectionSpec{Next: domain.PaginationSpec{Kind: "none"}}}
	r := domain.Run{ID: "active-run", Name: "private run name", Status: domain.RunWaitingHuman, CleanupPending: true, Config: config}
	putCleanupPlanRecord(t, w, "run", r.ID, r)
	release := w.reserveProfile(p.ID)
	defer release()
	plan := readCleanupPlan(t, w, p.ID)
	if plan.ProfileState != "active" || plan.Trash.Status != "blocked" || plan.Restore.Status != "unavailable" || plan.Purge.Status != "unavailable" {
		t.Fatalf("unexpected plan %+v", plan)
	}
	if plan.BrowserProcessCheck != "not_checked" || plan.AuthorizesChange {
		t.Fatalf("plan implied process proof or authorization: %+v", plan)
	}
	if got := len(plan.Trash.Blockers); got != 5 {
		t.Errorf("expected five trash prerequisites, got %d: %+v", got, plan.Trash.Blockers)
	}
	assertCleanupPlanBlocker(t, plan.Trash, "session", "human-session", "human_controlled", "ask_human_controller")
	assertCleanupPlanBlocker(t, plan.Trash, "session", "pending-session", "cleanup_pending", "retry_authorized_stop")
	starting := readCleanupPlan(t, w, "starting-profile")
	assertCleanupPlanBlocker(t, starting.Trash, "session", "starting-session", "starting", "wait_for_session_start")
	external := readCleanupPlan(t, w, "external-profile")
	assertCleanupPlanBlocker(t, external.Trash, "session", "external-session", "externally_controlled", "coordinate_external_control_release")
	assertCleanupPlanBlocker(t, plan.Trash, "session", "legacy-crash", "crashed_cleanup_unconfirmed", "confirm_browser_cleanup")
	assertCleanupPlanBlocker(t, plan.Trash, "profile", p.ID, "profile_reserved", "wait_for_profile_operation")
	assertCleanupPlanBlocker(t, plan.Trash, "run", r.ID, "waiting-human", "finish_or_cancel_run")
	assertCleanupPlanBlocker(t, plan.Purge, "run", r.ID, "cleanup_pending", "confirm_run_cleanup")
	assertCleanupPlanBlocker(t, plan.Purge, "run", r.ID, "uncertain_or_unresolved", "resolve_run_attention")
	assertCleanupPlanBlocker(t, plan.Purge, "profile", p.ID, "profile_not_trashed", "move_to_trash")

	if b.stops != 0 || b.processChecks != 0 {
		t.Fatalf("plan called the runtime: stops=%d, checks=%d", b.stops, b.processChecks)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "private file content" {
		t.Fatalf("profile file changed: err=%v", err)
	}
	if got, err := w.profile(p.ID); err != nil || !reflect.DeepEqual(got, p) {
		t.Fatalf("profile changed: %+v, err=%v", got, err)
	}
	for _, s := range sessions {
		if got, err := w.session(s.ID); err != nil || !reflect.DeepEqual(got, s) {
			t.Fatalf("session %s changed: %+v, err=%v", s.ID, got, err)
		}
	}
	if got, err := w.getRun(r.ID); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("run changed: %+v, err=%v", got, err)
	}
}

func TestProfileCleanupPlanMatchesPurgeDependenciesAndRedactsMetadata(t *testing.T) {
	w, _ := openCleanupPlanWorkspace(t)
	p := domain.Profile{ID: "trashed", Name: "private-name", TrashedAt: new(now())}
	putCleanupPlanRecord(t, w, "profile", p.ID, p)
	s := domain.Session{ID: "ended", ProfileID: p.ID, Status: "stopped"}
	putCleanupPlanSession(t, w, s)
	other := domain.Session{ID: "other", ProfileID: "other-profile", Status: "stopped"}
	putCleanupPlanSession(t, w, other)
	config := domain.TaskConfig{ProfileID: p.ID, Collection: domain.CollectionSpec{Next: domain.PaginationSpec{Kind: "none"}}}
	r := domain.Run{ID: "uncertain-run", Name: "private-name", Status: domain.RunUncertain, CleanupPending: true, Config: config}
	task := domain.Task{ID: "task", Name: "private-name", Config: r.Config, Archived: true, AcceptedRunID: r.ID}
	putCleanupPlanRecord(t, w, "run", r.ID, r)
	putCleanupPlanRecord(t, w, "task", task.ID, task)
	putCleanupPlanRecord(t, w, "collection", "collection", domain.Collection{ID: "collection", ProfileID: p.ID, Name: "private-name"})
	putCleanupPlanRecord(t, w, "checkpoint", "checkpoint", domain.Checkpoint{ID: "checkpoint", ProfileID: p.ID, ProfileName: "private-name"})
	for _, a := range []domain.Artifact{
		{ID: "session-artifact", Name: "private-name", Kind: "private-kind", Owner: &domain.ArtifactOwner{Kind: "session", ID: s.ID}},
		{ID: "profile-artifact", Kind: "recording", Owner: &domain.ArtifactOwner{Kind: "profile", ID: p.ID}},
		{ID: "legacy-artifact", Kind: "png", ProfileID: &p.ID},
		{ID: "legacy-run-export", Kind: "run-result", ProfileID: &p.ID},
		{ID: "collection-export", ProfileID: &p.ID, Owner: &domain.ArtifactOwner{Kind: "collection", ID: "collection"}},
		{ID: "unrelated-artifact", Owner: &domain.ArtifactOwner{Kind: "session", ID: other.ID}},
	} {
		putCleanupPlanRecord(t, w, "artifact", a.ID, a)
	}
	proposal := domain.Proposal{
		ID: "proposal", ProfileID: p.ID, SessionID: s.ID, Status: "pending",
		Title: "private-name https://private.test/", Action: domain.BrowserAction{Type: "click", Selector: "#private"},
	}
	putCleanupPlanRecord(t, w, "proposal", proposal.ID, proposal)
	for _, op := range []domain.Operation{
		{ID: "operation", Type: "session.act", Status: "uncertain", SessionID: &s.ID, Summary: "private-summary"},
		{ID: "evaluation-1", Type: "session.evaluate", Status: "uncertain", SessionID: &s.ID},
		{ID: "evaluation-2", Type: "session.evaluate", Status: "uncertain", SessionID: &s.ID},
		{ID: "unrelated-operation", Type: "session.act", Status: "uncertain", SessionID: &other.ID},
	} {
		putCleanupPlanRecord(t, w, "operation", op.ID, op)
	}

	plan := readCleanupPlan(t, w, p.ID)
	if plan.ProfileState != "trashed" || plan.Trash.Status != "already_trashed" || plan.Restore.Status != "available" || plan.Purge.Status != "blocked" {
		t.Fatalf("unexpected plan %+v", plan)
	}
	wantBlockers := []domain.ProfileCleanupBlocker{
		cleanupBlocker("accepted_baseline", r.ID, "accepted_run_baseline", "unaccept_run"),
		cleanupBlocker("artifact", "legacy-artifact", "artifact", "delete_artifact"),
		cleanupBlocker("artifact", "profile-artifact", "artifact", "delete_artifact"),
		cleanupBlocker("artifact", "session-artifact", "artifact", "delete_artifact"),
		cleanupBlocker("checkpoint", "checkpoint", "checkpoint", "delete_checkpoint"),
		cleanupBlocker("collection", "collection", "collection", "delete_collection"),
		cleanupBlocker("operation", "evaluation-1", "uncertain_evaluation", "reconcile_outcome"),
		cleanupBlocker("operation", "evaluation-2", "uncertain_evaluation", "reconcile_outcome"),
		cleanupBlocker("operation", "operation", "uncertain", "reconcile_outcome"),
		cleanupBlocker("proposal", proposal.ID, "pending", "review_proposal"),
		cleanupBlocker("run", r.ID, "cleanup_pending", "confirm_run_cleanup"),
		cleanupBlocker("run", r.ID, "uncertain_or_unresolved", "resolve_run_attention"),
		cleanupBlocker("task", task.ID, "task", "delete_task"),
	}
	if !reflect.DeepEqual(plan.Purge.Blockers, wantBlockers) {
		t.Fatalf("purge plan blockers = %+v, want %+v", plan.Purge.Blockers, wantBlockers)
	}
	wire, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"label", "private-name", "private-kind", "private-summary", "https://"} {
		if strings.Contains(string(wire), private) {
			t.Errorf("plan contains private metadata %q: %s", private, wire)
		}
	}

	cmd := domain.Command{Type: "profile.purge", ProfileID: p.ID, RequestID: "blocked-purge"}
	_, err = w.Execute(context.Background(), cmd, domain.Principal{Kind: "human", ID: "local-user"})
	var blocked *Error
	if !errors.As(err, &blocked) || blocked.Code != "purge_blocked" || blocked.Details == nil {
		t.Fatalf("purge did not return structured blockers: %v", err)
	}
	wantLegacy := map[[2]string]string{}
	for _, blocker := range wantBlockers {
		key := [2]string{blocker.Kind, blocker.ID}
		switch blocker.ID {
		case "evaluation-1", "evaluation-2":
			key[1] = "evaluations:" + s.ID
		case "session-artifact":
			blocker.Reason = "private-kind"
		case "profile-artifact":
			blocker.Reason = "recording"
		case "legacy-artifact":
			blocker.Reason = "png"
		}
		if _, ok := wantLegacy[key]; !ok {
			wantLegacy[key] = blocker.Reason
		}
	}
	if len(blocked.Details.Blockers) != len(wantLegacy) {
		t.Fatalf("unexpected purge blockers: %+v", blocked.Details.Blockers)
	}
	for _, got := range blocked.Details.Blockers {
		key := [2]string{got.Kind, got.ID}
		if want, ok := wantLegacy[key]; !ok || want != got.Reason {
			t.Errorf("unexpected purge blocker: %+v", got)
		}
		delete(wantLegacy, key)
	}
}

func TestProfileCleanupPlanDistinguishesStoppedTrashedAndPurging(t *testing.T) {
	w, b := openCleanupPlanWorkspace(t)
	ctx := context.Background()
	p := domain.Profile{ID: "saved"}
	putCleanupPlanRecord(t, w, "profile", p.ID, p)
	disposable := domain.Profile{ID: "quick", Disposable: true}
	putCleanupPlanRecord(t, w, "profile", disposable.ID, disposable)

	stopped := readCleanupPlan(t, w, p.ID)
	if stopped.ProfileState != "stopped" || stopped.Trash.Status != "requires_process_check" || len(stopped.Trash.Blockers) != 0 || stopped.Purge.Status != "unavailable" {
		t.Fatalf("unexpected stopped plan %+v", stopped)
	}
	if got, err := w.profileCleanupPlan(ctx, disposable.ID); err != nil || got.ProfileState != "disposable" || got.Purge.Status != "unavailable" || got.Trash.Status != "unavailable" || got.Restore.Status != "unavailable" {
		t.Fatalf("disposable profile needs Stop or workspace recovery: %+v, %v", got, err)
	}
	if got, err := w.profileCleanupPlan(ctx, "missing"); err == nil || got != nil {
		t.Fatalf("missing profile returned a plan: %+v, %v", got, err)
	}

	p.TrashedAt = new(now())
	putCleanupPlanRecord(t, w, "profile", p.ID, p)
	b.processCheckErr = errors.New("test process still open")
	trashed := readCleanupPlan(t, w, p.ID)
	if trashed.Purge.Status != "requires_process_check" || trashed.Restore.Status != "available" || b.processChecks != 0 {
		t.Fatalf("plan did not distinguish persisted state from runtime proof: %+v, checks=%d", trashed, b.processChecks)
	}
	cmd := domain.Command{Type: "profile.purge", ProfileID: p.ID, RequestID: "guarded-purge"}
	_, err := w.Execute(ctx, cmd, domain.Principal{Kind: "human", ID: "local-user"})
	var blocked *Error
	if !errors.As(err, &blocked) || blocked.Code != "cleanup_unconfirmed" || b.processChecks != 1 {
		t.Fatalf("purge skipped the runtime guard: %v, checks=%d", err, b.processChecks)
	}

	p.Purging = true
	putCleanupPlanRecord(t, w, "profile", p.ID, p)
	pending := readCleanupPlan(t, w, p.ID)
	if pending.ProfileState != "purging" || pending.Trash.Status != "unavailable" || pending.Restore.Status != "unavailable" || pending.Purge.Status != "purge_pending" {
		t.Fatalf("unexpected pending purge plan %+v", pending)
	}
	b.processCheckErr = nil
	human := domain.Principal{Kind: "human", ID: "local-user"}
	if _, err := w.Execute(ctx, cmd, human); err != nil {
		t.Fatalf("guarded purge did not resume: %v", err)
	}
	if _, err := w.profile(p.ID); err == nil {
		t.Fatal("profile remains after purge")
	}
	beforeReplay := b.processChecks
	if _, err := w.Execute(ctx, cmd, human); err != nil || b.processChecks != beforeReplay {
		t.Fatalf("purge receipt replay dispatched again or failed: checks=%d, err=%v", b.processChecks, err)
	}
}
