package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
)

func TestWindowsGrantLockAndOwnerLabel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "grants")
	if err := privatefs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	s := grantStore{path: filepath.Join(dir, "client.json")}
	owner, err := s.lock(t.Context(), true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseGrantOwner(owner)
	if other, err := s.lock(t.Context(), true, false); !errors.Is(err, errOwnerBusy) {
		releaseGrantOwner(other)
		t.Fatalf("CLI did not see the MCP owner: %v", err)
	}
	releaseGrantOwner(owner)
	again, err := s.lock(t.Context(), true, false)
	if err != nil {
		t.Fatal(err)
	}
	releaseGrantOwner(again)
}

func TestWindowsCLIPersistsPrivateGrants(t *testing.T) {
	sessionID, owner := "session", "windows-cli"
	got := make(chan *domain.Lease, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-credential" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/whoami" {
			_ = json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "default"})
			return
		}
		var command domain.Command
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var result domain.CommandResult
		if command.Type == "session.acquire" {
			result.Data.Lease = &domain.Lease{SessionID: sessionID, Owner: owner, Generation: 1, Token: "synthetic-grant"}
		}
		if command.Type == "session.act" {
			got <- command.Lease
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()

	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_CLIENT", owner)
	dir := filepath.Join(t.TempDir(), "workspace")
	tokenPath := filepath.Join(dir, "agent-token")
	if err := privatefs.WriteFile(tokenPath, []byte("synthetic-credential")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_TOKEN_FILE", tokenPath)
	var output discardJSON
	if err := RunCLI(t.Context(), dir, []string{"acquire", sessionID}, &output); err != nil {
		t.Fatal(err)
	}
	if err := RunCLI(t.Context(), dir, []string{"act", sessionID, `{"type":"reload"}`}, &output); err != nil {
		t.Fatal(err)
	}
	select {
	case lease := <-got:
		if lease == nil || lease.SessionID != sessionID || lease.Generation != 1 {
			t.Fatal("CLI did not reopen its persisted grant")
		}
	case <-time.After(time.Second):
		t.Fatal("CLI did not send an action")
	}
	if err := doctorClientFiles(dir); err != nil {
		t.Fatalf("doctor rejected CLI files: %v", err)
	}
}
