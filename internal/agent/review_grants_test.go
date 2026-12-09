package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReviewMCPProcess(t *testing.T) {
	if os.Getenv("APERTURE_REVIEW_MCP_HELPER") != "1" {
		return
	}
	if err := RunMCP(context.Background(), os.Getenv("APERTURE_DATA_DIR")); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestMCPStartsWhileWorkspaceIsDown(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", "http://127.0.0.1:1")
	t.Setenv("APERTURE_TOKEN", "offline-token")
	t.Setenv("APERTURE_DATA_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^TestReviewMCPProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_REVIEW_MCP_HELPER=1")
	peer := mcp.NewClient(&mcp.Implementation{Name: "offline", Version: "test"}, nil)
	session, err := peer.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("MCP exited before the handshake: %v", err)
	}
	defer session.Close()
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil || len(listed.Tools) == 0 {
		t.Fatalf("tools unavailable: %v", err)
	}
}

func TestMCPStartsWhenIdentityEndpointDoesNotRespond(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer api.Close()
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	t.Setenv("APERTURE_DATA_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^TestReviewMCPProcess$")
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()
	cmd.Env = append(os.Environ(), "APERTURE_REVIEW_MCP_HELPER=1")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := mcp.NewClient(&mcp.Implementation{Name: "unresponsive", Version: "test"}, nil)
	session, err := peer.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatalf("unresponsive workspace blocked MCP handshake: %v", err)
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil || len(listed.Tools) == 0 {
		t.Fatalf("unresponsive workspace hid tools: %v", err)
	}
}

func TestMCPStartupBudgetDefersWaitingForCLI(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			time.Sleep(2 * time.Second)
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		close(started)
		<-release
		json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer api.Close()
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	t.Setenv("APERTURE_DATA_DIR", dir)
	t.Setenv("APERTURE_CLIENT", "client")
	cli, _ := NewClient(dir, "client", true)
	done := make(chan error, 1)
	go func() {
		_, err := cli.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"})
		done <- err
	}()
	<-started
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	cmd := exec.Command(os.Args[0], "-test.run=^TestReviewMCPProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_REVIEW_MCP_HELPER=1")
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	peer := mcp.NewClient(&mcp.Implementation{Name: "busy-cli", Version: "test"}, nil)
	session, err := peer.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatalf("startup budget killed MCP waiting for CLI: %v", err)
	}
	defer session.Close()
	if listed, err := session.ListTools(ctx, nil); err != nil || len(listed.Tools) == 0 {
		t.Fatalf("busy CLI hid tools: %v", err)
	}
}

func TestMCPStartsWithRejectedCredentialAndExplainsRepair(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"code":"auth_required","message":"Invalid token."}}`))
	}))
	defer api.Close()
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "rejected-token")
	t.Setenv("APERTURE_DATA_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^TestReviewMCPProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_REVIEW_MCP_HELPER=1")
	peer := mcp.NewClient(&mcp.Implementation{Name: "rejected", Version: "test"}, nil)
	session, err := peer.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("rejected credential killed MCP: %v", err)
	}
	defer session.Close()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"operation": "recover", "sessionId": "session"}})
	data, _ := json.Marshal(result)
	if err != nil || !result.IsError || !strings.Contains(string(data), "credential was rejected") || !strings.Contains(string(data), "Connections") {
		t.Fatalf("repair instruction: %s %v", data, err)
	}
}

func TestMCPStartupRecoveryKeepsEligibleSessions(t *testing.T) {
	var starting atomic.Bool
	var used *domain.Lease
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		case "/api/state":
			json.NewEncoder(w).Encode(domain.WorkspaceState{Sessions: []domain.Session{{ID: "busy", Status: "running", Control: "agent", Owner: new("client")}, {ID: "eligible", Status: "running", Control: "agent", Owner: new("client")}}})
			return
		}
		var command domain.Command
		json.NewDecoder(r.Body).Decode(&command)
		if starting.Load() && command.Type == "session.recover" && command.SessionID == "busy" {
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"control_busy","message":"Another credential owns it."}}`))
			return
		}
		result := domain.CommandResult{}
		if command.Type == "session.acquire" || command.Type == "session.recover" {
			generation := 1
			if starting.Load() {
				generation = 2
			}
			result.Data.Lease = &domain.Lease{SessionID: command.SessionID, Owner: "client", Generation: generation, Token: "grant"}
		}
		if command.Type == "session.act" {
			used = command.Lease
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	previous, _ := NewClient(dir, "client", true)
	for _, id := range []string{"busy", "eligible"} {
		if _, err := previous.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: id}); err != nil {
			t.Fatal(err)
		}
	}
	starting.Store(true)
	client, _ := NewClient(dir, "client", true)
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatalf("one ineligible session stopped startup: %v", err)
	}
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": "eligible", "action": map[string]any{"type": "reload"}}})
	data, _ := json.Marshal(result)
	if err != nil || result.IsError || used == nil || used.Generation != 2 || !strings.Contains(string(data), "control_busy") {
		t.Fatalf("startup lost grant or notice: %s lease=%+v err=%v", data, used, err)
	}
	var out discardJSON
	client.Close()
	if err := RunCLI(t.Context(), dir, []string{"act", "busy", `{"type":"reload"}`}, &out); err != nil {
		t.Fatal(err)
	}
	if used != nil {
		t.Fatalf("ineligible saved lease retained: %+v", used)
	}
}

func TestMCPUploadIncludesPendingRecoveryNotice(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{Sessions: []domain.Session{{ID: "busy", Status: "running", Control: "agent", Owner: new("client")}}})
			return
		}
		if r.URL.Path == "/api/uploads" {
			io.Copy(io.Discard, r.Body)
			w.Write([]byte(`{"fileId":"staged","name":"draft.txt","bytes":1,"sha256":"digest"}`))
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		if c.Type == "session.recover" {
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"control_busy","message":"Another credential owns it."}}`))
			return
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "busy", Owner: "client", Generation: 1, Token: "grant"}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	previous, _ := NewClient(dir, "client", true)
	if _, err := previous.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "busy"}); err != nil {
		t.Fatal(err)
	}
	client, _ := NewClient(dir, "client", true)
	defer client.Close()
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "draft.txt")
	os.WriteFile(path, []byte("x"), 0600)
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_upload", Arguments: map[string]any{"path": path}})
	data, _ := json.Marshal(result)
	if err != nil || result.IsError || !strings.Contains(string(data), "control_busy") {
		t.Fatalf("upload swallowed recovery notice: %s %v", data, err)
	}
}

func TestMCPStartupDropsStoppedSavedGrants(t *testing.T) {
	var used *domain.Lease
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
			return
		}
		var command domain.Command
		json.NewDecoder(r.Body).Decode(&command)
		result := domain.CommandResult{}
		if command.Type == "session.acquire" {
			result.Data.Lease = &domain.Lease{SessionID: "stopped", Owner: "client", Generation: 1, Token: "grant"}
		}
		if command.Type == "session.act" {
			used = command.Lease
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	previous, _ := NewClient(dir, "client", true)
	if _, err := previous.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "stopped"}); err != nil {
		t.Fatal(err)
	}
	client, _ := NewClient(dir, "client", true)
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	client.Close()
	var out discardJSON
	if err := RunCLI(t.Context(), dir, []string{"act", "stopped", `{"type":"reload"}`}, &out); err != nil {
		t.Fatal(err)
	}
	if used != nil {
		t.Fatalf("startup kept a stopped session grant: %+v", used)
	}
}

func TestRejectedNonOwnerStatePreservesReissuedOwnerGrants(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer old-token" && r.URL.Path == "/api/state" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"auth_required","message":"Reconnect."}}`))
			return
		}
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
			return
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 2, Token: "current-grant"}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "old-token")
	dir := t.TempDir()
	stale, _ := NewClient(dir, "client", true)
	if err := stale.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	stale.Close()
	// A second instance learned the old credential before its replacement.
	stale, _ = NewClient(dir, "client", true)
	if err := stale.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	stale.Close()
	t.Setenv("APERTURE_TOKEN", "new-token")
	current, _ := NewClient(dir, "client", true)
	if _, err := current.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "clients", "credential", "636c69656e74.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_TOKEN", "old-token")
	if _, err := stale.State(t.Context()); err == nil {
		t.Fatal("rejected credential accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("non-owner purged current grants: %v", err)
	}
}

func TestDelayedAuthenticationRejectionDoesNotPurgeRotatedGrants(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			close(started)
			<-release
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"auth_required","message":"Rejected old token."}}`))
			return
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 2, Token: "current-grant"}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "old-token")
	dir := t.TempDir()
	old, _ := NewClient(dir, "client", true)
	if _, err := old.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := old.State(t.Context()); done <- err }()
	<-started
	t.Setenv("APERTURE_TOKEN", "new-token")
	current, _ := NewClient(dir, "client", true)
	if _, err := current.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "clients", "credential", "636c69656e74.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("old credential was not rejected")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("delayed old-token rejection purged replacement grants: %v", err)
	}
}

func TestStaleEndingControlDoesNotRecover(t *testing.T) {
	for _, kind := range []string{"session.release", "session.stop", "session.attention"} {
		t.Run(kind, func(t *testing.T) {
			var recoveries atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/whoami" {
					json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
					return
				}
				var command domain.Command
				json.NewDecoder(r.Body).Decode(&command)
				if command.Type == "session.recover" {
					recoveries.Add(1)
				}
				if command.Type == kind {
					w.WriteHeader(409)
					w.Write([]byte(`{"error":{"code":"stale_lease","message":"Lease expired."}}`))
					return
				}
				json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "grant"}}})
			}))
			defer api.Close()
			t.Setenv("APERTURE_URL", api.URL)
			t.Setenv("APERTURE_TOKEN", "token")
			client, _ := NewClient(t.TempDir(), "client", true)
			if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
				t.Fatal(err)
			}
			command := domain.Command{Type: kind, SessionID: "session"}
			if kind == "session.attention" {
				command.Reason = "help"
			}
			_, err := client.Send(t.Context(), command)
			if err == nil || recoveries.Load() != 0 {
				t.Fatalf("ending control recovered it: %v recoveries=%d", err, recoveries.Load())
			}
		})
	}
}

func TestMCPOwnershipWaitsForCLIAndRetriesAfterOwnerExit(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var acquisitions atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		if c.Type == "session.acquire" && acquisitions.Add(1) == 1 {
			close(started)
			<-release
		}
		json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	cli, _ := NewClient(dir, "client", true)
	cliDone := make(chan error, 1)
	go func() {
		_, err := cli.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"})
		cliDone <- err
	}()
	<-started
	first, _ := NewClient(dir, "client", true)
	defer first.Close()
	owned := make(chan error, 1)
	go func() { owned <- first.OwnGrants(t.Context()) }()
	time.Sleep(50 * time.Millisecond)
	close(release)
	if err := <-cliDone; err != nil {
		t.Fatal(err)
	}
	if err := <-owned; err != nil {
		t.Fatalf("MCP did not wait for a CLI transaction: %v", err)
	}
	second, _ := NewClient(dir, "client", true)
	defer second.Close()
	if err := second.OwnGrants(t.Context()); err == nil {
		t.Fatal("second MCP bypassed ownership")
	}
	first.Close()
	if _, err := second.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatalf("MCP never retried ownership: %v", err)
	}
}

func TestAutomaticRecoveryReplaysLostReplyWithSameRequestID(t *testing.T) {
	var actions, recoveries atomic.Int32
	var requests []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		var command domain.Command
		json.NewDecoder(r.Body).Decode(&command)
		if command.Type == "session.act" {
			actions.Add(1)
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"stale_lease","message":"Recover."}}`))
			return
		}
		generation := 1
		if command.Type == "session.recover" {
			requests = append(requests, command.RequestID)
			generation = 2
			if recoveries.Add(1) == 1 {
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
				return
			}
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: generation, Token: "grant"}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	_, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "reload"}, RequestID: "original"})
	if err == nil || !strings.Contains(err.Error(), "Control recovered") || actions.Load() != 1 || len(requests) != 2 || requests[0] == "" || requests[0] != requests[1] {
		t.Fatalf("recovery replay lost: %v actions=%d requests=%v", err, actions.Load(), requests)
	}
}

func TestRecoveryAdaptersPreserveRequestID(t *testing.T) {
	var ids []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		var command domain.Command
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Error(err)
		}
		ids = append(ids, command.RequestID)
		json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", false)
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"sessionId": "session", "operation": "recover", "requestId": "lost-reply"}})
	if err != nil || result.IsError {
		t.Fatalf("MCP recover: %+v %v", result, err)
	}
	var out discardJSON
	if err := RunCLI(t.Context(), client.DataDir, []string{"recover", "session", "--request-id", "lost-reply"}, &out); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "lost-reply" || ids[1] != "lost-reply" {
		t.Fatalf("request IDs lost: %v", ids)
	}
}

func TestAutomaticRecoveryReplaysTruncatedSuccessBody(t *testing.T) {
	var requests []string
	var actions atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		var command domain.Command
		json.NewDecoder(r.Body).Decode(&command)
		if command.Type == "session.act" {
			actions.Add(1)
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"stale_lease","message":"Recover."}}`))
			return
		}
		if command.Type == "session.recover" {
			requests = append(requests, command.RequestID)
			if len(requests) == 1 {
				w.Header().Set("Content-Length", "4096")
				w.Write([]byte(`{"data":{"lease":`))
				return
			}
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 2, Token: "grant"}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	_, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "reload"}, RequestID: "original"})
	if err == nil || !strings.Contains(err.Error(), "Control recovered") || actions.Load() != 1 || len(requests) != 2 || requests[0] == "" || requests[0] != requests[1] {
		t.Fatalf("truncated recovery was not replayed: %v requests=%v", err, requests)
	}
}
