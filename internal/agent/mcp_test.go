package agent

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"aperture/internal/buildinfo"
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
			_ = json.NewEncoder(w).Encode(domain.WorkspaceState{Version: "0.1.0", Profiles: []domain.Profile{}, Collections: []domain.CollectionSummary{}, Operations: []domain.Operation{}})
		case "/api/command":
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Errorf("decode: %v", err)
			}
			_ = json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Profile: &domain.Profile{ID: "p-1", Name: "Research"}}, State: &domain.WorkspaceState{Version: "0.1.0"}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	client, err := NewClient(t.TempDir(), "mcp-test", false)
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
	if len(listed.Tools) != len(buildinfo.ShippedMCPTools()) {
		t.Fatalf("got %d MCP tools", len(listed.Tools))
	}
	for _, tool := range listed.Tools {
		if tool.Name == "aperture_control" {
			schema, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.ToLower(tool.Description), "resume") || strings.Contains(string(schema), `"resume"`) {
				t.Fatal("agent control advertises a human-only operation")
			}
		}
	}
	received = domain.Command{}
	resume, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"sessionId": "paused-session", "operation": "resume"}})
	if err != nil {
		t.Fatal(err)
	}
	if !resume.IsError || len(resume.Content) != 1 || !strings.Contains(resume.Content[0].(*mcp.TextContent).Text, "enum") || received.Type != "" {
		t.Fatalf("human-only resume did not fail at schema validation: result=%#v command=%#v", resume, received)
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
	for _, tc := range []struct {
		args        map[string]any
		kind, input string
	}{
		{map[string]any{"operation": "list", "limit": 25, "cursor": "page-2"}, "proxy.list", ""},
		{map[string]any{"operation": "check", "proxyId": "exit-1"}, "proxy.check", ""},
		{map[string]any{"operation": "bind", "profileId": "p-1", "proxyId": "exit-1", "expectedProxyIp": "203.0.113.4"}, "profile.update", `{"expectedProxyIp":"203.0.113.4","proxyId":"exit-1"}`},
		{map[string]any{"operation": "unpin", "profileId": "p-1"}, "profile.update", `{"expectedProxyIp":null}`},
	} {
		received = domain.Command{}
		result, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_proxy", Arguments: tc.args})
		if e != nil || result.IsError || received.Type != tc.kind {
			t.Fatalf("proxy %v: %v %#v", tc.args["operation"], e, result)
		}
		switch tc.kind {
		case "proxy.list":
			if received.Limit == nil || *received.Limit != 25 || received.Cursor != "page-2" {
				t.Fatal("proxy pagination lost")
			}
		case "proxy.check":
			if received.ProxyID != "exit-1" {
				t.Fatal("wrong saved proxy")
			}
		case "profile.update":
			if received.ProfileID != "p-1" || string(received.Input) != tc.input {
				t.Fatalf("unexpected binding payload %s", received.Input)
			}
		}
	}
	for _, args := range []map[string]any{
		{"operation": "bind", "profileId": "p-1", "proxyId": "exit-1"},
		{"operation": "bind", "profileId": "p-1", "proxyId": " ", "expectedProxyIp": "203.0.113.4"},
		{"operation": "unpin", "profileId": "p-1", "proxyId": "exit-1"},
		{"operation": "check", "proxyId": "exit-1", "profileId": "p-1"},
		{"operation": "list", "limit": 501},
		{"operation": "list", "password": "fixture"},
		{"operation": "acceptCountry", "proxyId": "exit-1"},
	} {
		received = domain.Command{}
		result, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_proxy", Arguments: args})
		if e != nil || !result.IsError || received.Type != "" {
			t.Fatalf("invalid %v reached a request: %s, %v", args["operation"], received.Type, e)
		}
	}
	run, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_run", Arguments: map[string]any{"operation": "start", "taskId": "task-1", "requestId": "retry-run-1"}})
	if err != nil || run.IsError || received.Type != "run.start" || received.TaskID != "task-1" || received.RequestID != "retry-run-1" {
		t.Fatalf("run command mismatch: %#v %#v %v", run, received, err)
	}
	rows, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_run_output", Arguments: map[string]any{"runId": "run-1", "view": "records", "cursor": "next-page"}})
	if err != nil || rows.IsError || received.Type != "run.records" || !strings.Contains(string(received.Input), "next-page") {
		t.Fatalf("run output mismatch: %#v %#v %v", rows, received, err)
	}
	for _, input := range []struct {
		name string
		args map[string]any
	}{
		{"aperture_tasks", map[string]any{"operation": "list"}},
		{"aperture_run_output", map[string]any{"view": "list"}},
		{"aperture_run_output", map[string]any{"view": "records", "runId": "run-1"}},
		{"aperture_run_output", map[string]any{"view": "events", "runId": "run-1"}},
		{"aperture_run_output", map[string]any{"view": "compare", "runId": "run-1"}},
	} {
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: input.name, Arguments: input.args})
		if err != nil || result.IsError {
			t.Fatalf("default page query: %v %#v", err, result)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(received.Input, &fields); err != nil {
			t.Fatal(err)
		}
		if _, exists := fields["limit"]; exists {
			t.Fatalf("omitted limit overrides server default: %s", received.Input)
		}
	}
	for _, input := range []struct {
		name string
		args map[string]any
	}{
		{"aperture_control", map[string]any{"operation": "invalid", "sessionId": "s"}},
		{"aperture_tasks", map[string]any{"operation": "invalid"}},
		{"aperture_run", map[string]any{"operation": "invalid"}},
		{"aperture_run_output", map[string]any{"view": "invalid"}},
	} {
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: input.name, Arguments: input.args})
		if err != nil || !result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s: %v %#v", input.name, err, result)
		}
		if input.name == "aperture_control" {
			text := result.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(text, "enum") {
				t.Fatalf("invalid control operation bypassed schema: %s", text)
			}
			continue
		}
		var problem map[string]string
		if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &problem); err != nil || problem["error"] == "" {
			t.Errorf("%s does not use the JSON MCP error shape: %v %#v", input.name, err, result)
		}
	}
}

func TestMCPToolsHaveCommandReferenceRows(t *testing.T) {
	ctx := context.Background()
	server := NewMCPServer(&Client{})
	peer := mcp.NewClient(&mcp.Implementation{Name: "docs-test", Version: "0.1.0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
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
	if len(listed.Tools) == 0 {
		t.Fatal("no MCP tools registered")
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	if got := slices.Sorted(maps.Keys(names)); len(names) != len(listed.Tools) || !slices.Equal(got, buildinfo.ShippedMCPTools()) {
		t.Errorf("registered MCP tools differ from the desktop release contract: %v", got)
	}
	for _, file := range []string{"../../docs/reference/commands.md", "../../.agents/skills/aperture-browser/references/mcp-tools.md"} {
		reference, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rows := map[string]bool{}
		for _, match := range regexp.MustCompile("(?m)^\\|\\s*`(aperture_[a-z_]+)`\\s*\\|").FindAllStringSubmatch(string(reference), -1) {
			if !names[match[1]] || rows[match[1]] {
				t.Errorf("%s: unknown or duplicate MCP tool %s", file, match[1])
			}
			rows[match[1]] = true
		}
		for name := range names {
			if !rows[name] {
				t.Errorf("%s: missing MCP tool %s", file, name)
			}
		}
	}
}

func TestMCPErrorRetainsOperationID(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		w.Write([]byte(`{"error":{"code":"page_closed","message":"Observe another page.","operationId":"operation-123"}}`))
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	client, err := NewClient(t.TempDir(), "mcp-test", false)
	if err != nil {
		t.Fatal(err)
	}
	server := NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": "session-1", "action": map[string]any{"type": "click", "selector": "#target"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "operation-123") {
		t.Fatalf("MCP lost operation ID: %+v", result)
	}
}

func TestMCPChallengeToolReadsSessionChallenge(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/state" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(domain.WorkspaceState{
			Version: "0.2.0",
			Sessions: []domain.Session{{ID: "session-one", Challenge: &domain.ChallengeState{
				Kind: "recaptcha", Label: "reCAPTCHA", Provider: "byok-llm", Model: "deepseek-flash", Phase: "solved", Attempts: 2, Detail: "verified",
			}}},
		})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	client, err := NewClient(t.TempDir(), "challenge-test", false)
	if err != nil {
		t.Fatal(err)
	}
	server := NewMCPServer(client)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.2.0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_challenge", Arguments: map[string]any{"sessionId": "session-one"}})
	if err != nil || result.IsError {
		t.Fatalf("challenge tool failed: %v %#v", err, result)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "byok-llm") || !strings.Contains(text, "deepseek-flash") || !strings.Contains(text, "solved") {
		t.Fatalf("challenge result missing attribution: %s", text)
	}
	missing, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_challenge", Arguments: map[string]any{"sessionId": "unknown"}})
	if err != nil || !missing.IsError {
		t.Fatalf("unknown session should be a tool error: %v %#v", err, missing)
	}
}
