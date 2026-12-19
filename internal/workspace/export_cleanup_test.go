package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestExportCleanupRetriesAfterRestart(t *testing.T) {
	for _, command := range []string{"run.delete", "task.delete"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, &collectingBrowser{fakeBrowser: newFake()})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portal"})}, human).Data.Profile
			config := taskConfig(profile.ID)
			config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: "a.next"}
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Invoices", "config": config})}, human).Data.Task
			started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			waitRun(t, w, started.ID, "completed")
			a := run(t, w, domain.Command{Type: "run.export", RunID: started.ID, Format: "json", RequestID: "export"}, human).Data.Artifact
			deletion := domain.Command{Type: command}
			if command == "task.delete" {
				run(t, w, domain.Command{Type: "task.archive", TaskID: task.ID, RequestID: "archive", Input: raw(map[string]any{"archived": true, "expectedRevision": task.Revision})}, human)
				deletion.TaskID = task.ID
			} else {
				deletion.RunID = started.ID
			}
			// A non-empty directory at the file path makes unlink fail even as root.
			file := filepath.Join(dir, "artifacts", a.ID)
			if err := os.Rename(file, file+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
			blocked := filepath.Join(file, "blocked")
			if err := os.WriteFile(blocked, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = w.Execute(context.Background(), deletion, human); code(err) != "cleanup_pending" {
				t.Fatalf("expected pending cleanup, got %v", err)
			}
			if _, _, _, err = w.ArtifactFile(a.ID); code(err) != "artifact_not_found" {
				t.Fatalf("retained export in live state: %v", err)
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(blocked); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err = os.Rename(file+".saved", file); err != nil {
				t.Fatal(err)
			}
			restarted, err := workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			if _, err = os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("export survived deferred cleanup: %v", err)
			}
		})
	}
}
