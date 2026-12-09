package workspace_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	agentclient "aperture/internal/agent"
	"aperture/internal/api"
	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAttentionThroughCLIAndMCP(t *testing.T) {
	w, _, dir := summaryFixture(t, 0)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	run(t, w, domain.Command{Type: "session.attention", SessionID: s.ID, Reason: "Review the session."}, human)
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	client, err := agentclient.NewClient(dir, "inbox-reader", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var output bytes.Buffer
	if err := agentclient.RunCLI(context.Background(), dir, []string{"command", `{"type":"attention.list"}`}, &output); err != nil {
		t.Fatal(err)
	}
	var cli struct {
		Attention domain.AttentionPage `json:"attention"`
	}
	if err := json.Unmarshal(output.Bytes(), &cli); err != nil || cli.Attention.Total != 1 || len(cli.Attention.Items[0].Actions) != 0 {
		t.Fatalf("CLI inbox: %s %v", output.Bytes(), err)
	}
	mcpServer := agentclient.NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "inbox-test", Version: "1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := mcpServer.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	result, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_attention", Arguments: map[string]any{"limit": 1}})
	if err != nil || result.IsError {
		t.Fatalf("MCP inbox: %+v %v", result, err)
	}
	encoded, err := json.Marshal(result.StructuredContent)
	var mcpReply struct {
		Attention domain.AttentionPage `json:"attention"`
	}
	if err != nil || json.Unmarshal(encoded, &mcpReply) != nil || mcpReply.Attention.Total != 1 {
		t.Fatalf("MCP attention: %s %v", encoded, err)
	}
	request, _ := http.NewRequest("POST", server.URL+"/api/command", bytes.NewReader(raw(domain.Command{Type: "outcome.reconcile", Kind: "operation", ID: "missing", Outcome: domain.OutcomeUnresolved, Reason: "Check", ExpectedRevision: new(1), RequestID: "agent"})))
	token, err := os.ReadFile(filepath.Join(dir, "agent-token"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+string(bytes.TrimSpace(token)))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("admin agent reconciliation status: %d", response.StatusCode)
	}
}
