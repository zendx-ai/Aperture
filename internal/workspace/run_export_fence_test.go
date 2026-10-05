package workspace_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestExportDiscardsStagingWhenMetadataOrEmptySnapshotChanges(t *testing.T) {
	for _, change := range []string{"metadata", "empty-record-snapshot", "cancellation"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Fence"})}, human).Data.Profile
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Fence", "config": taskConfig(profile.ID)})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			run(t, w, domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "pause"}, human)
			db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			workspace.SetExportSchedulingForTest(w, func() {
				switch change {
				case "metadata":
					_, err = db.Exec(`UPDATE documents SET data=json_set(data,'$.lastError','changed while staging') WHERE kind='run' AND id=?`, r.ID)
				case "empty-record-snapshot":
					_, err = db.Exec(`INSERT INTO run_records(run_id,record_id,source_key,digest,data) VALUES(?,?,?,?,?)`, r.ID, "new", "key", "digest", `{"id":"new","fields":{}}`)
				case "cancellation":
					cancel()
				}
			})
			_, exportErr := w.Execute(ctx, domain.Command{Type: "run.export", RunID: r.ID, RequestID: "export", Format: "json"}, human)
			if err != nil {
				t.Fatal(err)
			}
			if change == "cancellation" {
				if exportErr == nil {
					t.Fatal("cancelled export committed")
				}
			} else if code(exportErr) != "run_state_conflict" {
				t.Fatalf("changed snapshot export: %v", exportErr)
			}
			entries, err := os.ReadDir(filepath.Join(dir, "artifacts"))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("discard retained %d staged files", len(entries))
			}
			var intents int
			if err = db.QueryRow(`SELECT count(*) FROM documents WHERE kind IN ('artifact','run-export-intent','run-export')`).Scan(&intents); err != nil {
				t.Fatal(err)
			}
			if intents != 0 {
				t.Fatalf("discard retained %d export documents", intents)
			}
		})
	}
}
