package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"aperture/internal/api"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNamedClientsRouteWindowsAndHandoff(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &openRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	host := httptest.NewServer(service.Handler())
	t.Cleanup(host.Close)
	t.Setenv("APERTURE_URL", host.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "fallback")

	cli := func(owner string, args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		if owner != "" {
			args = append([]string{"--client", owner}, args...)
		}
		if err := RunCLI(t.Context(), dir, args, &out); err != nil {
			t.Fatal(args, err)
		}
		return out.Bytes()
	}
	check := func(owner string, ids ...string) {
		t.Helper()
		raw := cli(owner, "sessions", "--mine")
		var got struct {
			Client   string
			Sessions []struct {
				SessionID string
				Mine      bool
			}
		}
		if owner == "" {
			owner = "fallback"
		}
		if err := json.Unmarshal(raw, &got); err != nil || got.Client != owner || len(got.Sessions) != len(ids) || got.Sessions == nil {
			t.Fatalf("sessions for %s: %s, %v", owner, raw, err)
		}
		for _, row := range got.Sessions {
			if !row.Mine || !slices.Contains(ids, row.SessionID) {
				t.Errorf("unexpected session for %s: %+v", owner, row)
			}
		}
	}
	cli("writer", "quick")
	cli("reader", "quick")
	state, err := w.State(t.Context())
	if err != nil || len(state.Sessions) != 2 {
		t.Fatalf("sessions: %d %v", len(state.Sessions), err)
	}
	ids := map[string]string{}
	for _, s := range state.Sessions {
		if s.Owner != nil {
			ids[*s.Owner] = s.ID
		}
	}
	if len(ids) != 2 || ids["writer"] == "" || ids["reader"] == "" {
		t.Fatal("expected a window for each client")
	}
	check("")
	check("writer", ids["writer"])
	check("reader", ids["reader"])
	if err := RunCLI(t.Context(), dir, []string{"--client", "reader", "stop", ids["writer"]}, io.Discard); err == nil {
		t.Fatal("cross-client stop succeeded")
	}
	check("writer", ids["writer"])
	cli("writer", "release", ids["writer"])
	check("writer")
	cli("reader", "acquire", ids["writer"])
	check("reader", ids["writer"], ids["reader"])
	client, err := NewClient(dir, "reader", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	server, err := NewMCPServer(client).Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	peer, err := mcp.NewClient(&mcp.Implementation{Name: "routing-test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, view := range []string{"mine", "capacity", "invalid"} {
		result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_workspace", Arguments: map[string]any{"view": view}})
		if view == "invalid" {
			if err == nil && !result.IsError {
				t.Error("unexpected workspace view accepted")
			}
			continue
		}
		if err != nil || result.IsError {
			t.Fatalf("MCP %s: %v, %+v", view, err, result)
		}
		payload := result.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(payload, ids["reader"]) || !strings.Contains(payload, ids["writer"]) || strings.Contains(payload, "profiles") || strings.Contains(payload, "credentialId") || strings.Contains(payload, "token") {
			t.Fatalf("MCP %s: %s", view, payload)
		}
	}
}

func TestInvalidClientFlagsDoNotSilentlySelectAnotherClient(t *testing.T) {
	for _, args := range [][]string{
		{"--client"}, {"--client", "me"}, {"--client", "  ", "help"}, {"--client", " name", "help"},
		{"--client", "--help", "help"}, {"--client", "a", "--client", "b", "help"}, {"state", "--client", "other"},
	} {
		if err := RunCLI(t.Context(), t.TempDir(), args, io.Discard); err == nil || !strings.Contains(err.Error(), "--client") {
			t.Errorf("invalid arguments %v: %v", args, err)
		}
	}
}
