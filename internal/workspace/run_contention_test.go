package workspace_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestExportStagingDoesNotBlockRunControl(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &collectingBrowser{fakeBrowser: newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Export"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Export", "config": taskConfig(profile.ID)})}, human).Data.Task
	saved := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "saved"}, human).Data.Run
	waitRun(t, w, saved.ID, "completed")
	other := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "other"}, human).Data.Run
	run(t, w, domain.Command{Type: "run.pause", RunID: other.ID, RequestID: "pause"}, human)
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseGate()
	workspace.SetExportSchedulingForTest(w, func() { close(entered); <-release })
	exported := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "run.export", RunID: saved.ID, RequestID: "export", Format: "json"}, human)
		exported <- e
	}()
	awaitAuthority(t, entered, "export staging")
	controlled := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "run.cancel", RunID: other.ID, RequestID: "cancel"}, human)
		controlled <- e
	}()
	select {
	case e := <-controlled:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Error("Run control blocked behind export streaming")
	}
	// Let the exporter and any failed-before control call drain before Close.
	defer func() {
		select {
		case <-exported:
		case <-time.After(5 * time.Second):
			t.Error("export did not drain")
		}
	}()
	defer releaseGate()
}

type deletingBrowser struct {
	*fakeBrowser
	entered, release chan struct{}
	once             sync.Once
}

func (b *deletingBrowser) Stop(ctx context.Context, id string) ([]domain.RuntimeArtifact, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return b.fakeBrowser.Stop(ctx, id)
}

func TestProfileDeletionReservesBeforeBrowserCleanupAndReleasesRunLock(t *testing.T) {
	dir := t.TempDir()
	b := &deletingBrowser{fakeBrowser: newFake(), entered: make(chan struct{}), release: make(chan struct{})}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(b.release) }) }
	defer releaseGate()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Delete"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Delete", "config": taskConfig(profile.ID)})}, human).Data.Task
	session := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE sessions SET status='crashed',data=json_set(data,'$.status','crashed','$.cleanupPending',json('false'),'$.stoppedAt',NULL) WHERE id=?`, session.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "profile.delete", ProfileID: profile.ID}, human)
		deleted <- e
	}()
	awaitAuthority(t, b.entered, "deletion browser cleanup")
	started := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "reserved"}, human)
		started <- e
	}()
	select {
	case e := <-started:
		if code(e) != "profile_busy" {
			t.Errorf("enqueue against deletion reservation: %v", e)
		}
	case <-time.After(3 * time.Second):
		t.Error("Run admission blocked behind profile browser cleanup")
	}
	defer func() {
		select {
		case <-deleted:
		case <-time.After(5 * time.Second):
			t.Error("deletion did not drain")
		}
	}()
	defer releaseGate()
}
