package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type failedStopRuntime struct {
	*openRuntime
	stops atomic.Int32
}

func (b *failedStopRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	if b.stops.Add(1) == 1 {
		return nil, errors.New("synthetic browser cleanup failed")
	}
	return nil, nil
}

func TestMCPRestartPreservesStopOnlyCleanupGrant(t *testing.T) {
	dir := t.TempDir()
	browser := &failedStopRuntime{openRuntime: &openRuntime{}}
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	server, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	t.Setenv("APERTURE_URL", httpServer.URL)
	t.Setenv("APERTURE_DATA_DIR", dir)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))

	connect := func(owner string) *mcp.ClientSession {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReviewMCPProcess$")
		cmd.Env = append(os.Environ(), "APERTURE_REVIEW_MCP_HELPER=1", "APERTURE_CLIENT="+owner)
		peer := mcp.NewClient(&mcp.Implementation{Name: owner, Version: "test"}, nil)
		session, err := peer.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	callTool := func(peer *mcp.ClientSession, name string, args map[string]any, wantCode string) *mcp.CallToolResult {
		t.Helper()
		result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var problem struct{ Code string }
		if result.IsError && len(result.Content) > 0 {
			content, ok := result.Content[0].(*mcp.TextContent)
			if ok {
				_ = json.Unmarshal([]byte(content.Text), &problem)
			}
		}
		if result.IsError != (wantCode != "") || problem.Code != wantCode {
			t.Fatalf("%s %v: want error code %q, got %q (isError=%v)", name, args, wantCode, problem.Code, result.IsError)
		}
		return result
	}
	readSession := func(result *mcp.CallToolResult) *domain.Session {
		t.Helper()
		var data domain.CommandData
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil || json.Unmarshal(raw, &data) != nil || data.Session == nil {
			t.Fatal("MCP result has no session")
		}
		return data.Session
	}

	const owner = "cleanup-owner"
	before := connect(owner)
	started := readSession(callTool(before, "aperture_start", nil, ""))
	stop := map[string]any{"sessionId": started.ID, "operation": "stop"}
	callTool(before, "aperture_control", stop, "browser_stop_failed")
	if err := before.Close(); err != nil {
		t.Fatal(err)
	}

	after := connect(owner)
	callTool(after, "aperture_control", map[string]any{"sessionId": started.ID, "operation": "recover"}, "session_not_running")
	callTool(after, "aperture_act", map[string]any{"sessionId": started.ID, "action": map[string]any{"type": "reload"}}, "session_not_running")
	callTool(connect("another-client"), "aperture_control", stop, "lease_required")
	if n := browser.stops.Load(); n != 1 {
		t.Fatalf("browser Stop was invoked before the owner retried: %d calls", n)
	}
	stopped := readSession(callTool(after, "aperture_control", stop, ""))
	if stopped.Status != "stopped" || stopped.CleanupPending || browser.stops.Load() != 2 {
		t.Fatalf("retry did not finish cleanup: status=%q pending=%v stops=%d", stopped.Status, stopped.CleanupPending, browser.stops.Load())
	}
}
