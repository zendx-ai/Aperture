package workspace_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestRunIsNotLeftRunningWhenItsOutcomeCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &collectingBrowser{fakeBrowser: newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Reject every Run outcome write; progress while running still commits.
	if _, err = db.Exec(`CREATE TRIGGER reject_run_outcome BEFORE UPDATE ON documents
		WHEN NEW.kind = 'run' AND json_extract(NEW.data, '$.status') <> 'running'
		BEGIN SELECT RAISE(ABORT, 'injected outcome failure'); END`); err != nil {
		t.Fatal(err)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Supervised"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Supervised", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	until := time.Now().Add(5 * time.Second)
	for run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records.Total == 0 {
		if time.Now().After(until) {
			t.Fatal("page never committed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Outlast any bounded retry: settlement must survive a lasting outage.
	time.Sleep(3500 * time.Millisecond)
	if _, err = db.Exec(`DROP TRIGGER reject_run_outcome`); err != nil {
		t.Fatal(err)
	}
	until = time.Now().Add(5 * time.Second)
	for {
		got := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
		if got.Status == "waiting-human" && got.Result.StopReason == "worker_stopped" {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("Run without a worker stayed %s (%s)", got.Status, got.Result.StopReason)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
