package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type archiveBrowser struct {
	*collectingBrowser
	archive    *captureFixture
	failExport bool
}

func (b *archiveBrowser) CaptureEvidence(ctx context.Context, id string, export bool) (*domain.ResponseEvidence, error) {
	if b.failExport && export {
		return nil, errors.New("private browser failure")
	}
	return b.archive.CaptureEvidence(ctx, id, export)
}

func newArchiveBrowser() *archiveBrowser {
	return &archiveBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, archive: &captureFixture{}}
}

func saveArchiveTask(t *testing.T, w *workspace.Workspace) *domain.Task {
	t.Helper()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Evidence"})}, human).Data.Profile
	var config map[string]any
	if err := json.Unmarshal(raw(taskConfig(profile.ID)), &config); err != nil {
		t.Fatal(err)
	}
	save := func(policy any) domain.Command {
		config["capture"] = policy
		return domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Archive", "config": config})}
	}
	for _, bad := range []any{nil, map[string]any{"enabled": false}, map[string]any{"enabled": true, "captureBodies": "unspecified"}, map[string]any{"enabled": true, "maxTotalBytes": -4}, map[string]any{"enabled": true, "includeMimeTypes": []string{}}} {
		if _, err := w.Execute(t.Context(), save(bad), human); err == nil {
			t.Fatalf("saved invalid evidence policy: %v", bad)
		}
	}
	return run(t, w, save(map[string]any{"enabled": true, "captureBodies": "documents", "variant": "test"}), human).Data.Task
}

func TestRunArchivePolicyAndReceipt(t *testing.T) {
	b := newArchiveBrowser()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	task := saveArchiveTask(t, w)
	start := domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approved"}
	if _, err := w.Execute(t.Context(), start, agent); code(err) != "capture_approval_required" {
		t.Fatalf("run-only caller could authorize evidence: %v", err)
	}
	start.CaptureRevision = new(task.Revision + 1)
	if _, err := w.Execute(t.Context(), start, human); code(err) != "task_revision_conflict" {
		t.Fatalf("stale revision: %v", err)
	}
	start.CaptureRevision = new(task.Revision)
	r := run(t, w, start, human).Data.Run
	finished := waitRun(t, w, r.ID, "completed")
	if finished.Progress.Records != 1 || b.archive.exports.Load() != 1 {
		t.Fatal("completion did not collect and export once")
	}
	if r.Result.Archive == nil || r.Result.Archive.Status != "pending" || task.Config.Capture.MaxTotalBytes != 8<<20 {
		t.Fatal("approval or normalized policy not saved")
	}
	a := finished.Result.Archive
	if a == nil || a.Status != "saved" || a.Complete != 1 || a.Records != 1 || a.ArtifactID == "" || a.OperationID == "" || a.StoredBytes == 0 || len(finished.Result.ArtifactIDs) != 0 {
		t.Fatalf("bad evidence result: %+v", a)
	}
	retry := run(t, w, start, human).Data.Run
	if retry.ID != r.ID || retry.Result.Archive.ArtifactID != a.ArtifactID || b.archive.exports.Load() != 1 {
		t.Fatal("retry repeated capture")
	}
	if _, err := w.Execute(t.Context(), domain.Command{Type: "run.repeat", RunID: r.ID, RequestID: "repeat"}, human); code(err) != "capture_approval_required" {
		t.Fatalf("repeat used old approval: %v", err)
	}
	if _, err := w.Execute(t.Context(), domain.Command{Type: "artifact.delete", ArtifactID: a.ArtifactID}, human); code(err) != "artifact_owned" {
		t.Fatalf("detached evidence: %v", err)
	}
	if scope, err := w.ArtifactAuthority(a.ArtifactID); err != nil || scope != domain.AuthorityAdmin {
		t.Fatalf("download authority %v: %v", scope, err)
	}
	replay := run(t, w, domain.Command{Type: "capture.replay", ArtifactID: a.ArtifactID}, human).Data.CaptureReplay
	if replay == nil || !replay.CacheOnly || len(replay.Entries) != 1 || replay.Variant != "test" {
		t.Fatalf("unreadable evidence: %+v", replay)
	}
	state, err := w.State(t.Context())
	if err != nil || strings.Contains(string(raw(state)), "synthetic-example-body") || len(state.Artifacts) != 1 {
		t.Fatal("bad public state")
	}
	artifact := state.Artifacts[0]
	if artifact.Owner == nil || artifact.Owner.Kind != "run" || artifact.Owner.ID != r.ID || artifact.CaptureSessionID != finished.SessionID {
		t.Fatalf("wrong ownership: %+v", artifact)
	}
	path, _, _, err := w.ArtifactFile(a.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	run(t, w, domain.Command{Type: "run.delete", RunID: r.ID}, human)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleting the Run left archived bytes")
	}
	if _, err := w.Execute(t.Context(), domain.Command{Type: "capture.replay", ArtifactID: a.ArtifactID}, human); err == nil {
		t.Fatal("deleted archive still readable")
	}
}

func TestRunArchiveFailurePreservesRows(t *testing.T) {
	for _, reason := range []string{"archive_failed", "capture_quota"} {
		t.Run(reason, func(t *testing.T) {
			b := newArchiveBrowser()
			dir := t.TempDir()
			if reason == "capture_quota" {
				seedCaptureQuota(t, dir)
			} else {
				b.failExport = true
			}
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			task := saveArchiveTask(t, w)
			start := domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approved", CaptureRevision: new(task.Revision)}
			r := run(t, w, start, human).Data.Run
			finished := waitRun(t, w, r.ID, "completed")
			a := finished.Result.Archive
			if a == nil || a.Status != "failed" || a.Reason != reason || a.ArtifactID != "" || strings.Contains(string(raw(finished)), "private browser failure") {
				t.Fatalf("incorrect public status: %+v", a)
			}
			if finished.Result.StopReason != "single_page" || finished.Result.Completeness != "partial" || len(run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records.Items) != 1 {
				t.Fatal("evidence error lost collected rows")
			}
			if entries, err := os.ReadDir(filepath.Join(dir, "artifacts")); err != nil || len(entries) != 0 {
				t.Fatalf("unpublished files: %v %v", entries, err)
			}
		})
	}
}

func TestRunArchiveFencesControlChanges(t *testing.T) {
	for _, command := range []string{"run.pause", "run.cancel", "session.takeover", "revoke"} {
		t.Run(command, func(t *testing.T) {
			b := newArchiveBrowser()
			b.archive.entered = make(chan struct{})
			b.archive.resume = make(chan struct{})
			dir := t.TempDir()
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			task := saveArchiveTask(t, w)
			p := domain.Principal{Kind: "agent", ID: "approved", CredentialID: "archive-owner"}
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approved", CaptureRevision: new(task.Revision)}, p).Data.Run
			select {
			case <-b.archive.entered:
			case <-time.After(6 * time.Second):
				t.Fatal("export did not start")
			}
			current := run(t, w, domain.Command{Type: "run.get", RunID: r.ID, OmitState: true}, human).Data.Run
			want := "cancelled"
			switch command {
			case "session.takeover":
				want = "completed"
				run(t, w, domain.Command{Type: command, SessionID: current.SessionID}, human)
			case "revoke":
				if err := w.RevokeCredential(t.Context(), p.CredentialID); err != nil {
					t.Fatal(err)
				}
			default:
				if command == "run.pause" {
					want = "paused"
				}
				run(t, w, domain.Command{Type: command, RunID: r.ID, RequestID: "stop"}, human)
			}
			close(b.archive.resume)
			stopped := waitRun(t, w, r.ID, want)
			if command == "session.takeover" && (stopped.Result.StopReason != "single_page" || stopped.Result.Archive == nil || stopped.Result.Archive.Reason != "control_changed") {
				t.Fatal("handoff after collection changed collection outcome")
			}
			if a := stopped.Result.Archive; a == nil || a.Status != "skipped" || a.ArtifactID != "" || stopped.Progress.Records != 1 {
				t.Fatalf("interrupted outcome: %+v", stopped.Result)
			}
			state, err := w.State(t.Context())
			if err != nil || len(state.Artifacts) != 0 {
				t.Fatal("published after losing control")
			}
			if entries, err := os.ReadDir(filepath.Join(dir, "artifacts")); err != nil || len(entries) != 0 {
				t.Fatalf("partial export: %v %v", entries, err)
			}
		})
	}
}

func reviseArchiveTask(t *testing.T, w *workspace.Workspace, task *domain.Task, config domain.TaskConfig) *domain.Task {
	t.Helper()
	return run(t, w, domain.Command{Type: "task.save", RequestID: "edit", Input: raw(map[string]any{
		"id": task.ID, "expectedRevision": task.Revision, "name": task.Name, "config": config,
	})}, human).Data.Task
}

func TestRunArchiveRepeatUsesOriginalRevision(t *testing.T) {
	b := newArchiveBrowser()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	task := saveArchiveTask(t, w)
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "original", CaptureRevision: new(task.Revision)}, human).Data.Run
	initial := waitRun(t, w, r.ID, "completed")
	config := task.Config
	config.Capture = nil
	next := reviseArchiveTask(t, w, task, config)
	ordinary := domain.Command{Type: "run.start", TaskID: next.ID, RequestID: "ordinary", CaptureRevision: new(next.Revision)}
	if _, err = w.Execute(t.Context(), ordinary, human); code(err) != "task_revision_conflict" {
		t.Fatal("accepted archive approval on an ordinary Task")
	}
	ordinary.CaptureRevision = nil
	plain := run(t, w, ordinary, agent).Data.Run
	done := waitRun(t, w, plain.ID, "completed")
	if done.Cursor == nil || done.Cursor.CollectionStop != "single_page" {
		t.Fatal("ordinary collection lost its terminal marker")
	}
	if done.Result.Archive != nil || b.archive.exports.Load() != 1 {
		t.Fatal("ordinary run retained evidence")
	}
	repeat := domain.Command{Type: "run.repeat", RunID: initial.ID, RequestID: "repeat", CaptureRevision: new(next.Revision)}
	if _, err = w.Execute(t.Context(), repeat, human); code(err) != "task_revision_conflict" {
		t.Fatal("repeat accepted current Task revision instead of reviewed historical snapshot")
	}
	repeat.CaptureRevision = new(initial.TaskRevision)
	again := run(t, w, repeat, human).Data.Run
	finished := waitRun(t, w, again.ID, "completed")
	if finished.Config.Capture == nil || finished.Result.Archive == nil || finished.Result.Archive.Status != "saved" || finished.Result.Archive.ArtifactID == initial.Result.Archive.ArtifactID || finished.ConfigDigest != initial.ConfigDigest || b.archive.exports.Load() != 2 {
		t.Fatal("repeat did not retain a separate archive of the approved snapshot")
	}
}

func TestRunArchiveExpiresWithoutPublishing(t *testing.T) {
	b := newArchiveBrowser()
	b.archive.entered = make(chan struct{})
	b.archive.resume = make(chan struct{})
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	task := saveArchiveTask(t, w)
	config := task.Config
	config.Limits.AuthorizationSeconds = 2
	task = reviseArchiveTask(t, w, task, config)
	runID := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "expires", CaptureRevision: new(task.Revision)}, human).Data.Run.ID
	select {
	case <-b.archive.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("did not start archive")
	}
	finished := waitRun(t, w, runID, "failed")
	if finished.Result.Archive == nil || finished.Result.Archive.Status != "skipped" || finished.Result.StopReason != "authority_expired" || finished.Progress.Records != 1 {
		t.Fatalf("unexpected expiry: %+v", finished.Result)
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Artifacts) != 0 {
		t.Fatal("retained evidence after permission expired")
	}
}

func TestArchiveTimeoutPreservesExhaustedCollection(t *testing.T) {
	b := newArchiveBrowser()
	b.archive.entered = make(chan struct{})
	b.archive.resume = make(chan struct{})
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	task := saveArchiveTask(t, w)
	config := task.Config
	config.Limits.ActiveSeconds = 2
	config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: "a.next"}
	task = reviseArchiveTask(t, w, task, config)
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approved", CaptureRevision: new(task.Revision)}, human).Data.Run
	select {
	case <-b.archive.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("archive did not start")
	}
	result := waitRun(t, w, r.ID, "completed").Result
	if result.Completeness != "complete-within-scope" || result.StopReason != "source_exhausted" || result.Archive == nil || result.Archive.Status != "failed" || result.Archive.Reason != "archive_timeout" || result.Archive.ArtifactID != "" {
		t.Fatalf("archive timeout changed the collection: %s %s, archive %+v", result.Completeness, result.StopReason, result.Archive)
	}
}

func TestRunArchiveRestartDiscardsUnpublishedEvidence(t *testing.T) {
	dir := t.TempDir()
	b := newArchiveBrowser()
	b.archive.entered = make(chan struct{})
	b.archive.resume = make(chan struct{})
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	task := saveArchiveTask(t, w)
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approval", CaptureRevision: new(task.Revision)}, human).Data.Run
	select {
	case <-b.archive.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("archive did not start")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	next := newArchiveBrowser()
	reopened, err := workspace.New(dir, next)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result := run(t, reopened, domain.Command{Type: "run.get", RunID: r.ID}, human)
	current := result.Data.Run
	if current.Epoch == r.Epoch || current.Progress.Records != 1 || current.Result.Archive == nil || current.Result.Archive.Status != "skipped" || current.Result.Archive.ArtifactID != "" || len(result.State.Artifacts) != 0 || next.archive.exports.Load() != 0 {
		t.Fatalf("recovery must preserve rows without granting another export: %s, %+v", current.Status, current.Result)
	}
	if current.Cursor == nil || current.Cursor.CollectionStop != "single_page" {
		t.Fatal("missing durable marker for a fully collected Run")
	}
	done := run(t, reopened, domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "finalize", Input: raw(map[string]any{"expectedEpoch": current.Epoch})}, human).Data.Run
	next.mu.Lock()
	defer next.mu.Unlock()
	if done.Status != domain.RunCompleted || done.Result.StopReason != "single_page" || done.Result.Archive == nil || done.Result.Archive.Status != "skipped" || len(next.launches) != 0 || len(next.actions) != 0 || next.archive.exports.Load() != 0 {
		t.Fatal("resume after recovery must finalize without reopening the site or reauthorizing evidence")
	}
}

func TestRunArchiveStopsBeforeFollowingLinkPastPageBudget(t *testing.T) {
	b := newArchiveBrowser()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	task := saveArchiveTask(t, w)
	config := task.Config
	config.Limits.MaxPages = 1
	config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: "a.next"}
	task = reviseArchiveTask(t, w, task, config)
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "one-page", CaptureRevision: new(task.Revision)}, human).Data.Run
	finished := waitRun(t, w, r.ID, "completed")
	if finished.Result.StopReason != "page_limit" || finished.Result.Archive == nil || finished.Result.Archive.Status != "saved" {
		t.Fatalf("wrong page-limit outcome: %+v", finished.Result)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.actions {
		if strings.Contains(a.URL, "?page=2") {
			t.Fatal("visited an extra page beyond the approved budget")
		}
	}
}

func TestRunArchiveResumeNeverRevisitsACompletedPage(t *testing.T) {
	for _, reason := range []string{"page_limit", "record_limit", "single_page", "source_exhausted"} {
		t.Run(reason, func(t *testing.T) {
			b := newArchiveBrowser()
			b.archive.entered = make(chan struct{})
			b.archive.resume = make(chan struct{})
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			task := saveArchiveTask(t, w)
			config := task.Config
			if reason != "single_page" {
				config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: "a.next"}
			}
			if reason == "page_limit" {
				config.Limits.MaxPages = 1
			}
			if reason == "record_limit" {
				config.Limits.MaxRecords = 1
			}
			task = reviseArchiveTask(t, w, task, config)
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "approved", CaptureRevision: new(task.Revision)}, human).Data.Run
			select {
			case <-b.archive.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("export did not start")
			}
			run(t, w, domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "pause"}, human)
			paused := waitRun(t, w, r.ID, "paused")
			b.mu.Lock()
			actions, launches := len(b.actions), len(b.launches)
			b.mu.Unlock()
			close(b.archive.resume)
			resume := domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "resume", Input: raw(map[string]any{"expectedEpoch": paused.Epoch})}
			finished := run(t, w, resume, human).Data.Run
			if finished.Status != domain.RunCompleted || finished.Result.StopReason != reason || finished.Result.Archive == nil || finished.Result.Archive.Status != "skipped" {
				t.Fatalf("resume should finalize already collected rows, got %s %q", finished.Status, finished.Result.StopReason)
			}
			if again := run(t, w, resume, human).Data.Run; again.ID != r.ID || again.Status != domain.RunCompleted || again.Epoch != finished.Epoch {
				t.Fatal("non-idempotent completion")
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.actions) != actions || len(b.launches) != launches || b.archive.exports.Load() != 1 {
				t.Fatal("resume repeated a navigation, launch, or export")
			}
		})
	}
}
