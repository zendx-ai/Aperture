package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPToolsUseLocalCommandContract(t *testing.T) {
	var received domain.Command
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-Aperture-Client") != "mcp-test" {
			t.Errorf("missing agent headers")
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/state":
			_ = json.NewEncoder(w).Encode(domain.WorkspaceState{Version: "0.1.0", Profiles: []domain.Profile{}, Collections: []domain.Collection{}, Operations: []domain.Operation{}})
		case "/api/command":
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Errorf("decode: %v", err)
			}
			_ = json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Profile: &domain.Profile{ID: "p-1", Name: "Research"}}, State: domain.WorkspaceState{Version: "0.1.0"}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	client, err := NewClient("mcp-test", false)
	if err != nil {
		t.Fatal(err)
	}
	server := NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.1.0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 12 {
		t.Fatalf("got %d MCP tools", len(listed.Tools))
	}
	state, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_workspace", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if state.IsError || !strings.Contains(state.Content[0].(*mcp.TextContent).Text, "uncertainOperations") {
		t.Fatalf("unexpected workspace result: %#v", state)
	}
	created, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_create_profile", Arguments: map[string]any{"name": "Research"}})
	if err != nil {
		t.Fatal(err)
	}
	if created.IsError || received.Type != "profile.create" || !strings.Contains(string(received.Input), "Research") {
		t.Fatalf("MCP command mismatch: %#v %#v", created, received)
	}
}
