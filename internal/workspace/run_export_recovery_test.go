package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

func TestRunExportPersistsRecoveryIntentBeforeCreatingTempFile(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &collectingBrowser{fakeBrowser: newFake()})
	if err != nil {
		t.Fatal(err)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Export recovery"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Collection.Next = domain.PaginationSpec{Kind: "none"}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save-export-recovery", Input: raw(map[string]any{"name": "Export recovery", "config": config})}, human).Data.Task
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start-export-recovery"}, human).Data.Run
	waitRun(t, w, started.ID, "completed")

	artifacts := filepath.Join(dir, "artifacts")
	if err = os.RemoveAll(artifacts); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(artifacts, []byte("blocks artifact paths"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(context.Background(), domain.Command{Type: "run.export", RunID: started.ID, RequestID: "blocked-export", Format: "json"}, human); err == nil {
		t.Fatal("export unexpectedly created a temp file under a regular file")
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	saved, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	var intents []struct {
		ID string `json:"id"`
	}
	if err = saved.List("run-export-intent", &intents); err != nil {
		t.Fatal(err)
	}
	if len(intents) != 1 {
		t.Fatalf("temp-file failure left %d recovery intents, want 1", len(intents))
	}
}

func TestRunExportRecoveryOnlyRemovesIntentNamedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	artifacts := filepath.Join(dir, "artifacts")
	if err := os.MkdirAll(artifacts, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workspace.key"), make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	intentID := "11111111-1111-4111-8111-111111111111"
	for _, name := range []string{intentID, intentID + ".tmp", "unrelated-result.json"} {
		if err := os.WriteFile(filepath.Join(artifacts, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err = saved.Set("run-export-intent", intentID, map[string]string{"id": intentID}, nil); err != nil {
		saved.Close()
		t.Fatal(err)
	}
	if err = saved.Close(); err != nil {
		t.Fatal(err)
	}

	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{intentID, intentID + ".tmp"} {
		if _, err = os.Stat(filepath.Join(artifacts, name)); !os.IsNotExist(err) {
			t.Fatalf("recovery retained intent-named orphan %q: %v", name, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(artifacts, "unrelated-result.json")); err != nil || string(got) != "unrelated-result.json" {
		t.Fatalf("recovery touched an unrelated artifact: %q %v", got, err)
	}
}
