package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestEvaluate12MCPAndCLICommands(t *testing.T) {
	received := make(chan domain.Command, 8)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential12"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
			return
		}
		var c domain.Command
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		received <- c
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Evaluation: &domain.EvaluationResult{Type: "number", Value: json.RawMessage(`7`), Bytes: 1}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token12")
	t.Setenv("APERTURE_CLIENT", "client12")
	client, err := NewClient(t.TempDir(), "client12", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"aperture_evaluate", "aperture_console", "aperture_network"} {
		found := false
		for _, tool := range listed.Tools {
			if tool.Name != name {
				continue
			}
			found = true
			raw, _ := json.Marshal(tool.InputSchema)
			if name == "aperture_evaluate" && (!strings.Contains(string(raw), `"page"`) || !strings.Contains(string(raw), `30000`)) {
				t.Fatalf("evaluate schema: %s", raw)
			}
			if name != "aperture_evaluate" && (!tool.Annotations.ReadOnlyHint || !strings.Contains(string(raw), `200`)) {
				t.Fatalf("read schema: %s", raw)
			}
		}
		if !found {
			t.Fatalf("tool missing: %s", name)
		}
	}
	started, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_start", Arguments: map[string]any{"consoleCapture": true}})
	if err != nil || started.IsError {
		t.Fatalf("console start: %v %#v", err, started)
	}
	if command := <-received; !command.ConsoleCapture {
		t.Fatal("MCP dropped console opt-in")
	}
	evaluated, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_evaluate", Arguments: map[string]any{"sessionId": "s", "expression": "Promise.resolve(7)", "world": "page", "frame": []string{"#frame"}}})
	if err != nil || evaluated.IsError {
		t.Fatalf("evaluate: %v %#v", err, evaluated)
	}
	command := <-received
	if command.Type != "session.evaluate" || command.World != "page" || len(command.Frame) != 1 || command.RequestID == "" {
		t.Fatalf("command: %#v", command)
	}
	for _, kind := range []string{"console", "network"} {
		result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_" + kind, Arguments: map[string]any{"sessionId": "s", "limit": 100}})
		if err != nil || result.IsError {
			t.Fatalf("read: %v %#v", err, result)
		}
		c := <-received
		if c.Type != "session."+kind || c.Limit == nil || *c.Limit != 100 {
			t.Fatalf("read command: %#v", c)
		}
	}
	for _, args := range [][]string{{"quick", "--console-capture"}, {"evaluate", "s", "document.title", "--world", "page", "--timeout", "200", "--frame", "#frame"}, {"console", "s", "--limit", "100", "--cursor", "next"}, {"network", "s", "--page", "p"}} {
		var output bytes.Buffer
		if err := RunCLI(context.Background(), t.TempDir(), args, &output); err != nil {
			t.Fatal(err)
		}
		c := <-received
		if c.Type != "session."+args[0] || args[0] == "quick" && !c.ConsoleCapture {
			t.Fatalf("CLI command: %#v", c)
		}
	}
}
