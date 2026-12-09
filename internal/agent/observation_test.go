package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestObserveAdaptersPreserveFilters(t *testing.T) {
	var received domain.Command
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/command" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	t.Setenv("APERTURE_CLIENT", "observe-test")
	root := t.TempDir()
	client, err := NewClient(root, "observe-test", false)
	if err != nil {
		t.Fatal(err)
	}
	server := NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "observe-test", Version: "test"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	reply, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_observe", Arguments: map[string]any{"sessionId": "s", "find": "Submit", "scope": map[string]any{"selector": "main"}, "maxElements": 5, "diff": true, "toFile": true}})
	if err != nil || reply.IsError {
		t.Fatalf("observe: %#v %v", reply, err)
	}
	assertObserve := func() {
		t.Helper()
		if received.Type != "session.observe" || received.Find != "Submit" || received.Scope == nil || received.Scope.Selector != "main" || received.MaxElements == nil || *received.MaxElements != 5 || received.InteractiveOnly == nil || !*received.InteractiveOnly || received.Diff == nil || !*received.Diff || received.ToFile == nil || !*received.ToFile {
			t.Fatalf("filters lost: %#v", received)
		}
	}
	assertObserve()
	received = domain.Command{}
	var out bytes.Buffer
	err = RunCLI(ctx, root, []string{"observe", "s", "--find", "Submit", "--scope-selector", "main", "--max-elements", "5", "--diff", "--to-file"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	assertObserve()
}

func TestObserveMCPSchemaRejectsInvalidBounds(t *testing.T) {
	ctx := context.Background()
	server := NewMCPServer(&Client{})
	peer := mcp.NewClient(&mcp.Implementation{Name: "schema", Version: "test"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name == "aperture_observe" {
			wire, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			var schema struct {
				Properties map[string]struct {
					Minimum *float64
					Maximum *float64
					Default json.RawMessage
				}
			}
			if err = json.Unmarshal(wire, &schema); err != nil {
				t.Fatal(err)
			}
			cap := schema.Properties["maxElements"]
			if cap.Minimum == nil || *cap.Minimum != 1 || cap.Maximum == nil || *cap.Maximum != 500 || string(schema.Properties["interactiveOnly"].Default) != "true" || bytes.Contains(wire, []byte(`"oneOf"`)) || bytes.Contains(wire, []byte(`"not"`)) {
				t.Fatalf("schema lacks observe contract: %s", wire)
			}
			return
		}
	}
	t.Fatal("observe tool missing")
}

func TestObserveMCPScopeRejectsUnsupportedFields(t *testing.T) {
	var requests atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.Write([]byte(`{}`)) }))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, err := NewClient(t.TempDir(), "scope", false)
	if err != nil {
		t.Fatal(err)
	}
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_observe", Arguments: map[string]any{"sessionId": "session", "scope": map[string]any{"selector": "main", "frames": []string{"iframe"}}}})
	if err != nil || !result.IsError || requests.Load() != 0 {
		t.Fatalf("unsupported scope silently narrowed before dispatch: %+v %v requests=%d", result, err, requests.Load())
	}
}
