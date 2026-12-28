package workspace_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/privatefs"
	"aperture/internal/workspace"
)

func TestWindowsWorkspaceRejectsHardlinkedAndMissingKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "workspace")
	opened, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "workspace.key")
	alias := filepath.Join(dir, "alias")
	if err := os.Link(key, alias); err != nil {
		t.Fatal(err)
	}
	if opened, err := workspace.New(dir, newFake()); code(err) != "invalid_workspace_key" {
		if opened != nil {
			opened.Close()
		}
		t.Fatalf("hardlinked key gave %v", err)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if opened, err := workspace.New(dir, newFake()); code(err) != "workspace_key_missing" {
		if opened != nil {
			opened.Close()
		}
		t.Fatalf("existing workspace without its key gave %v", err)
	}
	if _, err := os.Stat(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing key was replaced: %v", err)
	}
	if err := os.Rename(alias, key); err != nil {
		t.Fatal(err)
	}
	if err := privatefs.CheckFile(key, true); err != nil {
		t.Fatal(err)
	}
	opened, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatalf("original key could not recover the workspace: %v", err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
}
