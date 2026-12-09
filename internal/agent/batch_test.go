package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestBatchMCPAndCLIClientOptimizations(t *testing.T) {
	var whoamiCalls atomic.Int32
	var received []domain.Command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/whoami":
			whoamiCalls.Add(1)
			_ = json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "cred-1"})
		case "/api/state":
			_ = json.NewEncoder(w).Encode(domain.WorkspaceState{
				Sessions: []domain.Session{{ID: "s-1", ProfileID: "p-1", Status: "running", Generation: 1}},
			})
		case "/api/command":
			var c domain.Command
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				t.Fatalf("decode command: %v", err)
			}
			received = append(received, c)
			_ = json.NewEncoder(w).Encode(domain.CommandResult{
				Data: domain.CommandData{
					OperationID: "op-1",
					Batch:       &domain.BatchResult{Completed: 1, Total: 1},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent-token"), []byte("tok-file-secret-value-123456\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_URL", server.URL)

	ctx := t.Context()
	var out bytes.Buffer
	if err := RunCLI(ctx, dir, []string{"batch", "s-1", `{"actions":[{"type":"click","selector":"#go"}],"observe":{"interactiveOnly":true}}`, "--request-id", "req-batch-1"}, &out); err != nil {
		t.Fatalf("cli batch: %v", err)
	}
	if err := RunCLI(ctx, dir, []string{"act", "s-1", `{"type":"click","selector":"#go"}`, "--request-id", "req-act-1"}, &out); err != nil {
		t.Fatalf("cli act: %v", err)
	}
	if whoamiCalls.Load() != 1 {
		t.Fatalf("expected second CLI call to reuse cached credential ID without /api/whoami, got %d calls", whoamiCalls.Load())
	}
	if len(received) != 2 || !received[0].OmitState || received[0].Type != "session.batch" || received[0].RequestID != "req-batch-1" || received[1].Type != "session.act" || received[1].RequestID != "req-act-1" {
		t.Fatalf("unexpected CLI commands: %+v", received)
	}

	client, err := NewClient(dir, "mcp-batch", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	s := NewMCPServer(client)
	cT, sT := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, sT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "aperture_batch",
		Arguments: map[string]any{
			"sessionId": "s-1",
			"actions":   []map[string]any{{"type": "click", "selector": "#btn"}},
			"observe":   map[string]any{"interactiveOnly": true},
			"requestId": "mcp-batch-1",
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("aperture_batch failed: res=%#v err=%v", res, err)
	}
	if len(received) != 3 || received[2].Type != "session.batch" || !received[2].OmitState || received[2].RequestID != "mcp-batch-1" {
		t.Fatalf("unexpected MCP batch command: %+v", received)
	}
}

func TestProfileOpenDeliversRecoveryResumeNotes(t *testing.T) {
	var stage int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/state" {
			_ = json.NewEncoder(w).Encode(domain.WorkspaceState{
				Sessions: []domain.Session{{ID: "s-open", ProfileID: "p-open", Status: "running", Generation: 1}},
			})
			return
		}
		var c domain.Command
		_ = json.NewDecoder(r.Body).Decode(&c)
		stage++
		switch stage {
		case 1:
			w.WriteHeader(409)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "stale_lease", "message": "stale"}})
		case 2:
			_ = json.NewEncoder(w).Encode(domain.CommandResult{
				Data: domain.CommandData{
					Lease:       &domain.Lease{SessionID: "s-open", Owner: "open-test", Generation: 2, Token: "tok-2"},
					ResumeNotes: []domain.ResumeNote{{ID: "note-1", Note: "Ready", ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}},
				},
			})
		}
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")

	client, err := NewClient(t.TempDir(), "open-test", false)
	if err != nil {
		t.Fatal(err)
	}
	client.leases["s-open"] = domain.Lease{SessionID: "s-open", Owner: "open-test", Generation: 1, Token: "tok-1"}
	_, err = client.Send(context.Background(), domain.Command{Type: "profile.open", ProfileID: "p-open", URL: "https://example.test", RequestID: "open-1"})
	if err == nil || len(client.takeResumeNotes("s-open")) != 0 {
		t.Fatalf("expected resume notes to be delivered on error and drained from client cache, err=%v", err)
	}
}

func TestBatchErrorPreservesProgressInCLIAndMCP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/whoami" {
			_ = json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "cred-err"})
			return
		}
		w.WriteHeader(409)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"operationId": "op-partial-7",
				"batch":       map[string]any{"completed": 2, "total": 5},
			},
			"error": map[string]any{
				"code":        "target_not_found",
				"message":     "Missing step 3.",
				"operationId": "op-partial-7",
			},
		})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "batch-err-token")

	var out bytes.Buffer
	cliErr := RunCLI(t.Context(), t.TempDir(), []string{"batch", "s-1", `{"actions":[{"type":"click","selector":"#a"}]}`}, &out)
	if cliErr == nil || !containsAll(cliErr.Error(), "op-partial-7", "Completed 2 of 5 actions.") {
		t.Fatalf("expected CLI batch error to include operationId and progress, got: %v", cliErr)
	}

	client, err := NewClient(t.TempDir(), "mcp-batch-err", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	s := NewMCPServer(client)
	cT, sT := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), sT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), cT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "aperture_batch",
		Arguments: map[string]any{
			"sessionId": "s-1",
			"actions":   []map[string]any{{"type": "click", "selector": "#a"}},
		},
	})
	if err != nil || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected MCP toolError result, got res=%#v err=%v", res, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !containsAll(text, `"operationId":"op-partial-7"`, `"completed":2`, `"total":5`) {
		t.Fatalf("expected MCP toolError JSON to preserve operationId and batch progress, got: %s", text)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !bytes.Contains([]byte(s), []byte(p)) {
			return false
		}
	}
	return true
}
