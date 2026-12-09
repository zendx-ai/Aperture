package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"bytes"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCLIGrantsAreCredentialScopedAndReusedWithoutRotation(t *testing.T) {
	var attached *domain.Lease
	var recoveries int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			credential := "credential-a"
			if r.Header.Get("Authorization") == "Bearer token-b" {
				credential = "credential-b"
			}
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: credential, Client: "stable-client"})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		if c.Type == "session.recover" {
			recoveries++
		}
		result := domain.CommandResult{}
		if c.Type == "session.acquire" {
			result.Data.Lease = &domain.Lease{SessionID: c.SessionID, Owner: "stable-client", Generation: 1, Token: "private-grant"}
		}
		if c.Type == "session.act" {
			attached = c.Lease
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token-a")
	t.Setenv("APERTURE_CLIENT", "stable-client")
	dir := t.TempDir()
	var out discardJSON
	if err := RunCLI(t.Context(), dir, []string{"acquire", "session"}, &out); err != nil {
		t.Fatal(err)
	}
	if err := RunCLI(t.Context(), dir, []string{"act", "session", `{"type":"reload"}`}, &out); err != nil {
		t.Fatal(err)
	}
	if attached == nil || attached.Token != "private-grant" || recoveries != 0 {
		t.Fatalf("CLI did not reuse its grant: %+v recoveries=%d", attached, recoveries)
	}
	path := filepath.Join(dir, "clients", "credential-a", "737461626c652d636c69656e74.json")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("credential-scoped private grant missing: %v", err)
	}
	t.Setenv("APERTURE_TOKEN", "token-b")
	attached = nil
	if err := RunCLI(context.Background(), dir, []string{"act", "session", `{"type":"reload"}`}, &out); err != nil {
		t.Fatal(err)
	}
	if attached != nil {
		t.Fatal("another credential borrowed the grant")
	}
}

func TestRevokedCredentialPurgesGrantsAfterClientRestart(t *testing.T) {
	var rejected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejected.Load() {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"AUTH_REQUIRED","message":"Reconnect this client."}}`))
			return
		}
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "secret"}}})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	t.Setenv("APERTURE_CLIENT", "client")
	dir := t.TempDir()
	var out discardJSON
	if err := RunCLI(t.Context(), dir, []string{"acquire", "session"}, &out); err != nil {
		t.Fatal(err)
	}
	rejected.Store(true)
	if err := RunCLI(t.Context(), dir, []string{"act", "session", `{"type":"reload"}`}, &out); err == nil {
		t.Fatal("revoked token was accepted")
	}
	path := filepath.Join(dir, "clients", "credential", "636c69656e74.json")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("revoked credential retained grants: %v", err)
	}
}

func TestStaleLeaseRecoversWithoutReplayingFailedAction(t *testing.T) {
	var actions, recoveries atomic.Int32
	var generation atomic.Int32
	generation.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		if c.Type == "session.act" {
			actions.Add(1)
			if c.Lease == nil || c.Lease.Generation != int(generation.Load()) {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":{"code":"stale_lease","message":"Recover control.","operationId":"original-operation"}}`))
				return
			}
		}
		result := domain.CommandResult{}
		if c.Type == "session.recover" {
			recoveries.Add(1)
		}
		if c.Type == "session.acquire" || c.Type == "session.recover" {
			result.Data.Lease = &domain.Lease{SessionID: "session", Owner: "client", Generation: int(generation.Load()), Token: "secret"}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	generation.Store(2)
	_, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", RequestID: "failed-action", Action: &domain.BrowserAction{Type: "reload"}})
	if err == nil || !strings.Contains(err.Error(), "action was not retried") || !strings.Contains(err.Error(), "failed-action") || !strings.Contains(err.Error(), "original-operation") || actions.Load() != 1 || recoveries.Load() != 1 {
		t.Fatalf("stale action was lost or replayed: %v actions=%d recoveries=%d", err, actions.Load(), recoveries.Load())
	}
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", RequestID: "new-action", Action: &domain.BrowserAction{Type: "reload"}}); err != nil {
		t.Fatal(err)
	}
	if actions.Load() != 2 || recoveries.Load() != 1 {
		t.Fatal("new action did not use the recovered grant")
	}
}

type discardJSON struct{}

func (*discardJSON) Write(data []byte) (int, error) { return len(data), nil }

func TestGrantCLIProcess(t *testing.T) {
	if os.Getenv("APERTURE_GRANT_TEST_PROCESS") != "cli" {
		return
	}
	var out discardJSON
	if err := RunCLI(t.Context(), os.Getenv("APERTURE_DATA_DIR"), []string{"acquire", os.Getenv("APERTURE_GRANT_TEST_SESSION")}, &out); err != nil {
		t.Fatal(err)
	}
}

func TestParallelCLIProcessesPreserveEachOthersGrants(t *testing.T) {
	var inFlight, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		current := inFlight.Add(1)
		defer inFlight.Add(-1)
		if current > peak.Load() {
			peak.Store(current)
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		time.Sleep(80 * time.Millisecond)
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: c.SessionID, Owner: "parallel", Generation: 1, Token: "secret"}}})
	}))
	defer server.Close()
	dir := t.TempDir()
	commands := []*exec.Cmd{}
	for _, session := range []string{"one", "two"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestGrantCLIProcess$", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), "APERTURE_GRANT_TEST_PROCESS=cli", "APERTURE_GRANT_TEST_SESSION="+session, "APERTURE_URL="+server.URL, "APERTURE_DATA_DIR="+dir, "APERTURE_TOKEN=token", "APERTURE_CLIENT=parallel")
		commands = append(commands, cmd)
	}
	errors := make(chan error, len(commands))
	for _, cmd := range commands {
		go func() {
			output, err := cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%w: %s", err, output)
			}
			errors <- err
		}()
	}
	for range commands {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	if peak.Load() != 1 {
		t.Fatalf("CLI load-request-save transactions overlapped: peak=%d", peak.Load())
	}
	data, err := os.ReadFile(filepath.Join(dir, "clients", "credential", "706172616c6c656c.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved grantFile
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Leases) != 2 || saved.Leases["one"].Token != "secret" || saved.Leases["two"].Token != "secret" {
		t.Fatalf("parallel CLI lost grants: %s", data)
	}
}

func TestTransportFailureDoesNotPurgeGrants(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			connection.Close()
			return
		}
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "secret"}}})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	client, _ := NewClient(dir, "client", true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "reload"}}); err == nil {
		t.Fatal("transport fixture succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "clients", "credential", "636c69656e74.json")); err != nil {
		t.Fatalf("transport failure purged grants: %v", err)
	}
}

func TestDoctorAcceptsCredentialScopedGrantDirectoriesWithoutTakingOwnership(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	credential := filepath.Join(dir, "clients", "doctor-credential")
	if err := os.MkdirAll(credential, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credential, "636c69656e74.json"), []byte(`{"leases":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(dir, "doctor", false)
	a, b := mcp.NewInMemoryTransports()
	s, err := NewMCPServer(client).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out bytes.Buffer
	project := t.TempDir()
	path := filepath.Join(project, "local-token")
	os.WriteFile(path, []byte("local-token"), 0600)
	writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, server.URL, path)
	err = Doctor(t.Context(), DoctorOptions{DataDir: dir, HomeDir: t.TempDir(), ProjectDir: project, Transport: b}, &out)
	if err != nil || !strings.Contains(out.String(), "PASS private-files") {
		t.Fatalf("doctor rejected private grant directories: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(credential, "646f63746f72.owner")); !os.IsNotExist(err) {
		t.Fatal("doctor took an owner lock")
	}
}

func TestDelayedMCPRecoveryCannotReplaceNewerGrant(t *testing.T) {
	oldStarted, releaseOld := make(chan struct{}), make(chan struct{})
	var usedGeneration atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		result := domain.CommandResult{}
		switch c.Type {
		case "session.recover":
			generation := 3
			if c.RequestID == "older" {
				generation = 2
				close(oldStarted)
				<-releaseOld
			}
			result.Data.Lease = &domain.Lease{SessionID: "session", Owner: "client", Generation: generation, Token: fmt.Sprintf("secret-%d", generation)}
		case "session.act":
			if c.Lease != nil {
				usedGeneration.Store(int32(c.Lease.Generation))
			}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	oldDone := make(chan error, 1)
	go func() {
		_, err := client.Send(t.Context(), domain.Command{Type: "session.recover", SessionID: "session", RequestID: "older"})
		oldDone <- err
	}()
	<-oldStarted
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.recover", SessionID: "session", RequestID: "newer"}); err != nil {
		t.Fatal(err)
	}
	close(releaseOld)
	if err := <-oldDone; err != nil {
		t.Fatal(err)
	}
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "reload"}}); err != nil {
		t.Fatal(err)
	}
	if usedGeneration.Load() != 3 {
		t.Fatalf("late reply replaced generation 3 with %d", usedGeneration.Load())
	}
}

func TestAutomaticMCPRecoveryDeliversNotesWithoutRetryingAction(t *testing.T) {
	var actions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		if c.Type == "session.act" {
			actions.Add(1)
			w.WriteHeader(409)
			w.Write([]byte(`{"error":{"code":"stale_lease","message":"Recover control.","operationId":"failed-operation"}}`))
			return
		}
		result := domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "secret"}}}
		if c.Type == "session.recover" {
			result.Data.Lease.Generation = 2
			result.Data.ResumeNotes = []domain.ResumeNote{{ID: "stable-note", Note: "Signed in", Generation: 2, ExpiresAt: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)}}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": "session", "requestId": "original-action", "action": map[string]any{"type": "reload"}}})
	if err != nil || !result.IsError {
		t.Fatalf("lost failed outcome: %+v %v", result, err)
	}
	var value struct {
		Error       string              `json:"error"`
		ResumeNotes []domain.ResumeNote `json:"resumeNotes"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &value); err != nil {
		t.Fatal(err)
	}
	if len(value.ResumeNotes) != 1 || value.ResumeNotes[0].ID != "stable-note" || value.ResumeNotes[0].Note != "Signed in" || !strings.Contains(value.Error, "action was not retried") || !strings.Contains(value.Error, "original-action") || !strings.Contains(value.Error, "failed-operation") || actions.Load() != 1 {
		t.Fatalf("automatic recovery swallowed note or repeated action: %+v actions=%d", value, actions.Load())
	}
}

func TestMCPStartupRecoveryDeliversNotesOnNextTool(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{Sessions: []domain.Session{{ID: "session", Control: "agent", Status: "running", Owner: new("client")}}})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		result := domain.CommandResult{}
		if c.Type == "session.acquire" || c.Type == "session.recover" {
			result.Data.Lease = &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "secret"}
		}
		if c.Type == "session.recover" {
			result.Data.Lease.Generation = 2
			result.Data.ResumeNotes = []domain.ResumeNote{{ID: "startup-note", Note: "Signed in before restart", Generation: 2, ExpiresAt: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)}}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	previous, _ := NewClient(dir, "client", true)
	if _, err := previous.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	client, _ := NewClient(dir, "client", true)
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, peer := grantMCPPeer(t, client)
	result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": "session", "action": map[string]any{"type": "reload"}}})
	if err != nil || result.IsError {
		t.Fatalf("startup grant could not act: %+v %v", result, err)
	}
	var value struct {
		ResumeNotes []domain.ResumeNote `json:"resumeNotes"`
	}
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &value); err != nil {
		t.Fatal(err)
	}
	if len(value.ResumeNotes) != 1 || value.ResumeNotes[0].ID != "startup-note" || value.ResumeNotes[0].Note != "Signed in before restart" {
		t.Fatalf("startup recovery swallowed note: %+v", value)
	}
}

func TestDelayedReleaseCannotDeleteReacquiredGrant(t *testing.T) {
	releaseStarted, acknowledgeRelease := make(chan struct{}), make(chan struct{})
	var acquisitions, usedGeneration atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		result := domain.CommandResult{}
		switch c.Type {
		case "session.acquire":
			generation := 1
			if acquisitions.Add(1) > 1 {
				generation = 3
			}
			result.Data.Lease = &domain.Lease{SessionID: "session", Owner: "client", Generation: generation, Token: fmt.Sprintf("secret-%d", generation)}
		case "session.release":
			close(releaseStarted)
			<-acknowledgeRelease
			result.Data.Session = &domain.Session{ID: "session", Generation: 3, Owner: new("client")}
		case "session.act":
			if c.Lease != nil {
				usedGeneration.Store(int32(c.Lease.Generation))
			}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, _ := NewClient(t.TempDir(), "client", true)
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	oldDone := make(chan error, 1)
	go func() {
		_, err := client.Send(t.Context(), domain.Command{Type: "session.release", SessionID: "session"})
		oldDone <- err
	}()
	<-releaseStarted
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	close(acknowledgeRelease)
	if err := <-oldDone; err != nil {
		t.Fatal(err)
	}
	if _, err := client.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "reload"}}); err != nil {
		t.Fatal(err)
	}
	if usedGeneration.Load() != 3 {
		t.Fatalf("delayed release deleted generation-3 grant: got %d", usedGeneration.Load())
	}
}

func TestMCPRestartRecoversPersistedGrantsAndExplicitRecovery(t *testing.T) {
	generation := 1
	var commands []domain.Command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		case "/api/state":
			json.NewEncoder(w).Encode(domain.WorkspaceState{Sessions: []domain.Session{{ID: "session", Status: "running", Control: "agent", Owner: new("client")}}})
			return
		}
		var c domain.Command
		json.NewDecoder(r.Body).Decode(&c)
		commands = append(commands, c)
		result := domain.CommandResult{}
		if c.Type == "session.recover" {
			generation++
		}
		if c.Type == "session.recover" || c.Type == "session.acquire" {
			result.Data.Lease = &domain.Lease{SessionID: "session", Owner: "client", Generation: generation, Token: "private"}
		}
		json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	dir := t.TempDir()
	initial, _ := NewClient(dir, "client", true)
	if _, err := initial.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	for restart := 0; restart < 2; restart++ {
		client, _ := NewClient(dir, "client", true)
		if err := client.OwnGrants(t.Context()); err != nil {
			t.Fatal(err)
		}
		serverSession, peer := grantMCPPeer(t, client)
		result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": "session", "action": map[string]any{"type": "reload"}}})
		if err != nil || result.IsError {
			t.Fatalf("restarted MCP cannot act: %+v %v", result, err)
		}
		last := commands[len(commands)-1]
		if last.Lease == nil || last.Lease.Generation != generation {
			t.Fatalf("MCP used stale grant: %+v", last)
		}
		recovered, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"sessionId": "session", "operation": "recover"}})
		if err != nil || recovered.IsError {
			t.Fatalf("explicit recover unavailable: %+v %v", recovered, err)
		}
		peer.Close()
		serverSession.Close()
		client.Close()
	}
}

func grantMCPPeer(t *testing.T, client *Client) (*mcp.ServerSession, *mcp.ClientSession) {
	t.Helper()
	a, b := mcp.NewInMemoryTransports()
	s, err := NewMCPServer(client).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mcp.NewClient(&mcp.Implementation{Name: "grant-test", Version: "test"}, nil).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(); s.Close() })
	return s, p
}

func TestConflictingMCPReadsStateButCannotBorrowGrants(t *testing.T) {
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		sent = append(sent, c.Type)
		json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	t.Setenv("APERTURE_CLIENT", "client")
	dir := t.TempDir()
	first, _ := NewClient(dir, "client", true)
	if err := first.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, _ := NewClient(dir, "client", true)
	if err := second.OwnGrants(t.Context()); err == nil {
		t.Fatal("second MCP owns the same client")
	}
	defer second.Close()
	_, peer := grantMCPPeer(t, second)
	state, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_workspace", Arguments: map[string]any{}})
	if err != nil || state.IsError {
		t.Fatalf("conflicting MCP cannot read state: %+v %v", state, err)
	}
	for _, operation := range []string{"acquire", "recover", "release", "stop"} {
		result, err := peer.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_control", Arguments: map[string]any{"operation": operation, "sessionId": "session"}})
		if err != nil || !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "APERTURE_CLIENT") {
			t.Fatalf("%s did not explain owner conflict: %+v %v", operation, result, err)
		}
	}
	var out discardJSON
	if err := RunCLI(t.Context(), dir, []string{"acquire", "session"}, &out); err == nil || !strings.Contains(err.Error(), "APERTURE_CLIENT") {
		t.Fatalf("CLI borrowed a live MCP's grants: %v", err)
	}
	if len(sent) != 0 {
		t.Fatalf("conflicting instance dispatched leased work: %v", sent)
	}
}
