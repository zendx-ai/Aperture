package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type external13Runtime struct{ *openRuntime }

func (external13Runtime) CDPEndpoint(context.Context, string) (string, error) {
	return "ws://127.0.0.1:9222/devtools/browser/private", nil
}
func (external13Runtime) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, nil
}
func TestExternalCLIAndMCPThroughHTTPWorkspace(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, external13Runtime{&openRuntime{}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "external-client")
	var out bytes.Buffer
	if err := RunCLI(t.Context(), dir, []string{"quick"}, &out); err != nil {
		t.Fatal(err)
	}
	var started struct {
		Session domain.Session `json:"session"`
	}
	if err := json.Unmarshal(out.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := RunCLI(t.Context(), dir, []string{"attach", started.Session.ID, "--request-id", "cli-attach"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), server.URL+"/cdp/") || !strings.Contains(out.String(), `"ticket"`) {
		t.Fatalf("CLI lost private attachment: %s", out.String())
	}
	out.Reset()
	if err := RunCLI(t.Context(), dir, []string{"detach", started.Session.ID}, &out); err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(dir, "external-client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	a, b := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	peer := mcp.NewClient(&mcp.Implementation{Name: "external-test", Version: "1"}, nil)
	cs, err := peer.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, operation := range []string{"attach", "detach"} {
		arguments := map[string]any{"sessionId": started.Session.ID, "operation": operation}
		if operation == "attach" {
			arguments["requestId"] = "mcp-attach"
		}
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_control", Arguments: arguments})
		if err != nil || result.IsError {
			t.Fatalf("MCP %s: %v %+v", operation, err, result)
		}
	}
}
