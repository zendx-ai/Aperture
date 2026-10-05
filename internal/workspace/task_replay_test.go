package workspace_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestTaskReplayReturnsFirstLookupErrorAndMissingDocuments(t *testing.T) {
	for _, missing := range []string{"profile-decode", "profile", "profile-and-checkpoint-decode", "checkpoint", "artifact"} {
		t.Run(missing, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, &collectingBrowser{fakeBrowser: newFake()})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Replay"})}, human).Data.Profile
			command := domain.Command{Type: "profile.enginePolicy", ProfileID: profile.ID, RequestID: "policy", Input: raw(domain.ProfileEnginePolicy{Family: "regular", Keychain: "system", Acknowledged: true})}
			kind, id := "profile", profile.ID
			if missing == "artifact" {
				task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Replay", "config": taskConfig(profile.ID)})}, human).Data.Task
				r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
				waitRun(t, w, r.ID, "completed")
				command = domain.Command{Type: "run.export", RunID: r.ID, RequestID: "export", Format: "json"}
				artifact := run(t, w, command, human).Data.Artifact
				kind, id = "artifact", artifact.ID
			} else {
				data := run(t, w, command, human).Data
				if missing == "profile-and-checkpoint-decode" {
					db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
					if e != nil {
						t.Fatal(e)
					}
					_, e = db.Exec(`UPDATE documents SET data='{' WHERE kind='checkpoint' AND id=?`, data.Checkpoint.ID)
					db.Close()
					if e != nil {
						t.Fatal(e)
					}
				}
				if missing == "checkpoint" {
					kind, id = "checkpoint", data.Checkpoint.ID
				}
			}
			db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if missing == "profile-decode" {
				_, err = db.Exec(`UPDATE documents SET data='{' WHERE kind=? AND id=?`, kind, id)
			} else {
				_, err = db.Exec(`DELETE FROM documents WHERE kind=? AND id=?`, kind, id)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.Execute(context.Background(), command, human)
			if missing == "profile-decode" {
				if err == nil {
					t.Fatal("profile lookup error was overwritten by successful checkpoint lookup")
				}
			} else if code(err) != kind+"_not_found" {
				t.Fatalf("missing %s replay: %v", missing, err)
			}
		})
	}
}

func TestBindingReplayRequiresItsOperationDocument(t *testing.T) {
	dir := t.TempDir()
	b := &bindingBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Binding replay"})}, human).Data.Profile
	session := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session
	value := "exact"
	command := domain.Command{Type: "session.bind", SessionID: session.ID, RequestID: "binding", Input: raw(domain.FieldBinding{Selector: "#filter", Value: domain.ValueRef{Kind: "text", Text: &value}})}
	receipt := run(t, w, command, human).Data.Binding
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`DELETE FROM documents WHERE kind='operation' AND id=?`, receipt.OperationID); err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), command, human)
	if code(err) != "operation_not_found" {
		t.Fatalf("missing operation replay: %v", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.actions) != 1 {
		t.Fatalf("replay dispatched %d actions", len(b.actions))
	}
}
