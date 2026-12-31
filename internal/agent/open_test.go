package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type nilBaseRuntime struct{ domain.BrowserRuntime }

type openRuntime struct {
	nilBaseRuntime
	domain.UnimplementedWave3Runtime
	mu      sync.Mutex
	actions []domain.BrowserAction
}

func (b *openRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{}, nil
}
func (b *openRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return map[string]domain.EngineAvailability{}, nil
}
func (b *openRuntime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{Version: "fake", Pages: []domain.PageInfo{{ID: "page", URL: "https://example.test"}}}, nil
}
func (b *openRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return b.Info(ctx, in.SessionID)
}
func (b *openRuntime) Act(_ context.Context, _ string, a domain.BrowserAction, _ ...domain.InputPolicy) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.actions = append(b.actions, a)
	return nil
}
func (b *openRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (b *openRuntime) Close() error { return nil }

func TestCLIAndMCPOpenUseOwnedProfileGrant(t *testing.T) {
	dir := t.TempDir()
	b := &openRuntime{}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile, err := w.Execute(t.Context(), domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Adapter open"}`)}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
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
	t.Setenv("APERTURE_CLIENT", "open-client")
	var output bytes.Buffer
	if err := RunCLI(t.Context(), dir, []string{"start", profile.Data.Profile.ID}, &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := RunCLI(t.Context(), dir, []string{"open", profile.Data.Profile.ID, "https://example.test/record", "--request-id", "cli-record"}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "operationId") || strings.Contains(output.String(), "\"token\"") {
		t.Fatalf("public CLI reply: %s", output.String())
	}
	if err := RunCLI(t.Context(), dir, []string{"open", profile.Data.Profile.ID, "https://example.test/record", "--request-id", "cli-record"}, &output); err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(dir, "open-client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	peer := mcp.NewClient(&mcp.Implementation{Name: "open-test", Version: "1"}, nil)
	cs, err := peer.Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for range 2 {
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_open", Arguments: map[string]any{"profileId": profile.Data.Profile.ID, "url": "https://example.test/mcp-record", "requestId": "mcp-record"}})
		if err != nil || result.IsError {
			t.Fatalf("MCP open: %v %#v", err, result)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	count := 0
	for _, a := range b.actions {
		if a.Type == "newPage" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("CLI/MCP replay opened %d tabs, want two distinct requests", count)
	}
}

func TestProfileOpenRejectedGrantLookupPurgesWithoutDeadlock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "open-credential"})
		case "/api/command":
			json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "open-client", Generation: 1, Token: "private-grant"}}})
		case "/api/state":
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"AUTH_REQUIRED","message":"Reconnect this client."}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	dir := t.TempDir()
	client, err := NewClient(dir, "open-client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	_, err = client.Send(t.Context(), domain.Command{Type: "profile.open", ProfileID: "profile", URL: "https://example.test/record", RequestID: "revoked"})
	if err == nil || !strings.Contains(err.Error(), "AUTH_REQUIRED") {
		t.Fatalf("rejected grant lookup: %v", err)
	}
	grantPath := filepath.Join(dir, "clients", "open-credential", "6f70656e2d636c69656e74.json")
	if _, err := os.Stat(grantPath); !os.IsNotExist(err) {
		t.Fatalf("authentication rejection retained grants: %v", err)
	}
}
