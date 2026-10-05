package launch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestDispatchCLIUsesResolvedWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent-token"), []byte("resolved-workspace-token"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer resolved-workspace-token" {
			http.Error(w, "wrong workspace", 401)
			return
		}
		_ = json.NewEncoder(w).Encode(domain.WorkspaceState{})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_DATA_DIR", t.TempDir())
	resolve := func() (string, error) { return dir, nil }
	if err := Shared("Aperture", resolve, resolve)["cli"]([]string{"state"}); err != nil {
		t.Fatal(err)
	}
}

func TestDispatchReturnsCLIError(t *testing.T) {
	t.Setenv("APERTURE_URL", "http://example.test")
	resolve := func() (string, error) { return t.TempDir(), nil }
	err := Shared("Aperture", resolve, resolve)["cli"]([]string{"state"})
	if err == nil || !strings.Contains(err.Error(), "only to your local workspace") {
		t.Fatalf("lost CLI error: %v", err)
	}
}
