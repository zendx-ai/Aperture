package api_test

import (
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/agent"
	"aperture/internal/api"
	"aperture/internal/launch"
	"aperture/internal/privatefs"
)

func TestWindowsWorkspaceServiceStartsAndReopens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Aperture 雪 #%2f data")
	t.Setenv("APERTURE_UI_SECRET", "")
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "windows-test")

	start := func() *launch.Service {
		t.Helper()
		service, err := launch.Start(api.Options{DataDir: dir}, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := service.Close(); err != nil {
				t.Error(err)
			}
		})
		t.Setenv("APERTURE_URL", service.URL)
		return service
	}
	state := func() string {
		t.Helper()
		client, err := agent.NewClient(dir, "windows-test", false)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		workspaceState, err := client.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return workspaceState.WorkspaceID
	}
	first := start()
	id := state()
	if id == "" {
		t.Fatal("state has no workspace ID")
	}
	for _, name := range []string{"workspace.key", "workspace.sqlite", "agent-token", "agent-tokens.json", "practice.sqlite"} {
		if err := privatefs.CheckFile(filepath.Join(dir, name), true); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	before, err := os.ReadFile(filepath.Join(dir, "agent-token"))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	start()
	if reopened := state(); reopened != id {
		t.Fatalf("workspace ID changed on reopen: %s", reopened)
	}
	after, err := os.ReadFile(filepath.Join(dir, "agent-token"))
	if err != nil || string(after) != string(before) {
		t.Fatal("default agent credential changed on reopen")
	}
}
