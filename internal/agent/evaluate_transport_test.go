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

type evaluateTransport12Runtime struct {
	*openRuntime
	calls int
}

func (b *evaluateTransport12Runtime) Evaluate(_ context.Context, _ string, in domain.EvaluateInput) (domain.EvaluationResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if in.BeforeDispatch != nil {
		if err := in.BeforeDispatch(); err != nil {
			return domain.EvaluationResult{}, err
		}
	}
	return domain.EvaluationResult{Type: "json", Value: json.RawMessage(`"Title through HTTP"`), Bytes: 20}, nil
}
func (b *evaluateTransport12Runtime) Console(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Items: []domain.DiagnosticEntry{{ID: 1, PageID: "page", Text: "redacted console"}}, NextCursor: "next-console"}, nil
}
func (b *evaluateTransport12Runtime) Network(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Items: []domain.DiagnosticEntry{{ID: 2, PageID: "page", URL: "https://example.test"}}, NextCursor: "next-network"}, nil
}
func TestEvaluate12CLIAndMCPThroughHTTPWorkspace(t *testing.T) {
	dir := t.TempDir()
	b := &evaluateTransport12Runtime{openRuntime: &openRuntime{}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	server, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	t.Setenv("APERTURE_URL", httpServer.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "evaluate12-client")
	var output bytes.Buffer
	if err := RunCLI(t.Context(), dir, []string{"quick"}, &output); err != nil {
		t.Fatal(err)
	}
	var start struct {
		Session domain.Session `json:"session"`
	}
	if err := json.Unmarshal(output.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		output.Reset()
		if err := RunCLI(t.Context(), dir, []string{"evaluate", start.Session.ID, "document.title", "--request-id", "cli-title"}, &output); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), "Title through HTTP") || strings.Contains(output.String(), `"token"`) {
			t.Fatalf("CLI response: %s", output.String())
		}
	}
	client, err := NewClient(dir, "evaluate12-client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	a, c := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	peer := mcp.NewClient(&mcp.Implementation{Name: "evaluate12", Version: "1"}, nil)
	cs, err := peer.Connect(t.Context(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for range 2 {
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_evaluate", Arguments: map[string]any{"sessionId": start.Session.ID, "expression": "document.title", "requestId": "mcp-title"}})
		if err != nil || result.IsError {
			t.Fatalf("MCP evaluation: %v %#v", err, result)
		}
	}
	for _, kind := range []string{"console", "network"} {
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_" + kind, Arguments: map[string]any{"sessionId": start.Session.ID}})
		if err != nil || result.IsError {
			t.Fatalf("MCP diagnostics: %v %#v", err, result)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.calls != 2 {
		t.Fatalf("replay evaluated %d times", b.calls)
	}
}
