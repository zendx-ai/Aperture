package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPInputPacingUsesTheCurrentControlGrant(t *testing.T) {
	commands := make(chan map[string]json.RawMessage, 8)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/command" || r.Header.Get("X-Aperture-Client") != "pacing-test" || r.Header.Get("Authorization") != "Bearer pacing-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var command map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Errorf("invalid command JSON: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		commands <- command
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"lease":{"sessionId":"pacing-session","owner":"pacing-test","generation":1,"token":"private-pacing-grant"}},"state":{"version":"0.1.0"}}`))
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "pacing-token")
	t.Setenv("APERTURE_DATA_DIR", t.TempDir())
	client, err := NewClient(t.TempDir(), "pacing-test", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server, err := NewMCPServer(client).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	peer, err := mcp.NewClient(&mcp.Implementation{Name: "pacing-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	call := func(name string, arguments map[string]any) map[string]json.RawMessage {
		t.Helper()
		result, err := peer.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		if err != nil || result.IsError {
			t.Fatalf("%s failed: %v %#v", name, err, result)
		}
		public, _ := json.Marshal(result)
		if strings.Contains(string(public), "private-pacing-grant") {
			t.Fatal("private control grant leaked in the tool result")
		}
		select {
		case command := <-commands:
			return command
		case <-ctx.Done():
			t.Fatal("tool did not reach the command interface")
			return nil
		}
	}
	started := call("aperture_start", map[string]any{"profileId": "profile-1", "inputMode": "instant"})
	if string(started["type"]) != `"session.start"` || string(started["inputMode"]) != `"instant"` {
		t.Fatalf("start lost the explicit Fast preference: %s", started)
	}
	changed := call("aperture_set_input_mode", map[string]any{"sessionId": "pacing-session", "inputMode": "natural"})
	if string(changed["type"]) != `"session.pacing"` || string(changed["inputMode"]) != `"natural"` || !strings.Contains(string(changed["lease"]), "private-pacing-grant") {
		t.Fatalf("pacing command lost its preference or current grant: %s", changed)
	}
	reset := call("aperture_set_input_mode", map[string]any{"sessionId": "pacing-session", "inputMode": "rules"})
	if string(reset["inputMode"]) != `"rules"` {
		t.Fatal("could not restore website/profile rules")
	}
	invalid, err := peer.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"sessionId": "pacing-session", "operation": "release", "inputMode": "natural"}})
	if err == nil && !invalid.IsError {
		t.Fatal("release silently ignored an input preference")
	}
	if len(commands) != 0 {
		t.Fatal("invalid control options reached the command interface")
	}
	acquired := call("aperture_control", map[string]any{"sessionId": "pacing-session", "operation": "acquire", "inputMode": "instant"})
	if string(acquired["inputMode"]) != `"instant"` || string(acquired["owner"]) != `"pacing-test"` {
		t.Fatal("acquire lost its explicit preference or authenticated owner")
	}
	quick := call("aperture_start", map[string]any{"url": "https://example.test", "inputMode": "rules"})
	if string(quick["type"]) != `"session.quick"` || string(quick["inputMode"]) != `"rules"` {
		t.Fatal("quick session lost its explicit rule preference")
	}
}
