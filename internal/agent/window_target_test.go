package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentWindowTargetAndCollectionOptions(t *testing.T) {
	const targetJSON = `{"generation":3,"pageId":"selected-page","revision":0}`
	const actionJSON = `{"type":"scroll","y":120}`
	target := domain.ExpectedTarget{Generation: 3, PageID: "selected-page"}
	var mu sync.Mutex
	var requests []domain.Command
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "test"})
		case "/api/state":
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
		case "/api/command":
			var cmd domain.Command
			if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
				t.Errorf("bad command: %v", err)
				http.Error(w, "bad command", 400)
				return
			}
			mu.Lock()
			requests = append(requests, cmd)
			mu.Unlock()
			if cmd.ExpectedTarget == nil || *cmd.ExpectedTarget != target || cmd.SessionID != "s" || !cmd.OmitState {
				t.Error("guard or session identity was lost")
			}
			if cmd.Type == "session.rows" {
				var input domain.RowQuery
				if err := json.Unmarshal(cmd.Input, &input); err != nil || input.Selector != "main li" || input.Limit == nil || *input.Limit != 15 || input.Offset != 9 || cmd.RequestID != "" {
					t.Error("transient rows options lost")
				}
			} else if cmd.Type == "session.extract" {
				var input domain.ExtractInput
				if err := json.Unmarshal(cmd.Input, &input); err != nil || input.Selector != "main li" || input.Limit == nil || *input.Limit != 23 || input.ExpectedCount == nil || *input.ExpectedCount != 0 || input.CollectionID != "dest" || input.Name != "Research" || input.Query != "local query" {
					t.Error("collection flags were lost")
				}
			} else if cmd.Type != "session.act" || cmd.RequestID != "retry-id" || cmd.Action == nil || cmd.Action.Type != "scroll" {
				t.Error("action or request ID lost")
			}
			json.NewEncoder(w).Encode(domain.CommandResult{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()
	t.Setenv("APERTURE_URL", service.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic-cli-test")
	dir := t.TempDir()
	for _, args := range [][]string{
		{"act", "s", actionJSON, "--expected-target", targetJSON, "--request-id", "retry-id"},
		{"rows", "s", "main li", "--limit", "15", "--offset", "9", "--expected-target", targetJSON},
		{"collect", "s", "main li", "--name", "Research", "--query", "local query", "--expected-count", "0", "--limit", "23", "--append", "dest", "--expected-target", targetJSON},
	} {
		if err := RunCLI(t.Context(), dir, args, io.Discard); err != nil {
			t.Errorf("%s: %v", args[0], err)
		}
	}
	for _, args := range [][]string{
		{"act", "s", actionJSON, "--expected-target", "null"},
		{"rows", "s"},
		{"rows", "s", "--limit", "10"},
		{"rows", "s", "p", "--limit", "0"},
		{"rows", "s", "p", "--offset", "-4"},
		{"rows", "s", "p", "--limit", "1", "--limit", "2"},
		{"rows", "s", "p", "--append", "hidden-write"},
		{"collect", "s", "--limit", "501"},
		{"collect", "s", "--expected-count", "-5"},
		{"collect", "s", "--append"},
		{"collect", "s", "--unsupported", "test"},
		{"collect", "s", "--limit", "1", "--limit", "20"},
		{"collect", "s", "--expected-target", targetJSON, "--expected-target", targetJSON},
	} {
		if err := RunCLI(t.Context(), dir, args, io.Discard); err == nil {
			t.Errorf("accepted invalid %q", args)
		}
	}
	client, err := NewClient(t.TempDir(), "test-window", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	st, ct := mcp.NewInMemoryTransports()
	server, err := NewMCPServer(client).Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	peer, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, tool := range []string{"aperture_act", "aperture_collect", "aperture_rows"} {
		args := map[string]any{"sessionId": "s", "expectedTarget": target, "action": json.RawMessage(actionJSON), "requestId": "retry-id"}
		if tool == "aperture_rows" {
			args = map[string]any{"sessionId": "s", "expectedTarget": target, "selector": "main li", "limit": 15, "offset": 9}
		} else if tool == "aperture_collect" {
			args = map[string]any{"sessionId": "s", "expectedTarget": target, "selector": "main li", "limit": 23, "name": "Research", "query": "local query", "collectionId": "dest", "expectedCount": 0}
		}
		result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || result.IsError {
			t.Errorf("%s rejected the target: %v, %v", tool, err, result)
		}
		for _, invalid := range []any{nil, map[string]any{"generation": 3, "pageId": "missing-revision"}} {
			args["expectedTarget"] = invalid
			result, err = peer.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
			if err == nil && !result.IsError {
				t.Errorf("%s accepted incomplete guard", tool)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 6 {
		t.Errorf("got %d calls, want six valid commands", len(requests))
	}
}
