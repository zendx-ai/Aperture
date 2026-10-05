package workspace_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestHTTPTokenRotationRevokesFailedStopCleanupLease(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	ws, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := api.New(ws, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	tokenBytes, err := os.ReadFile(filepath.Join(dir, "agent-token"))
	if err != nil {
		t.Fatal(err)
	}
	original := strings.TrimSpace(string(tokenBytes))
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	send := func(path, token string, value any, useHuman bool) (int, []byte) {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Aperture-Client", "same-agent-label")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if useHuman {
			request.AddCookie(cookie)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, data
	}
	profile := run(t, ws, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "HTTP rotation"})}, human).Data.Profile
	status, data := send("/api/command", original, domain.Command{Type: "session.start", ProfileID: profile.ID}, false)
	if status != 200 {
		t.Fatalf("start: %d %s", status, data)
	}
	var started domain.CommandResult
	if err = json.Unmarshal(data, &started); err != nil {
		t.Fatal(err)
	}
	command := domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID, Lease: started.Data.Lease}
	browser.stopFailure = true
	if status, data = send("/api/command", original, command, false); status == 200 {
		t.Fatal("fixture did not leave cleanup pending")
	}
	status, data = send("/api/connection/tokens/default/rotate", "", map[string]any{}, true)
	if status != 200 {
		t.Fatalf("rotate: %d %s", status, data)
	}
	var rotated struct {
		Token string `json:"token"`
	}
	if err = json.Unmarshal(data, &rotated); err != nil || rotated.Token == "" {
		t.Fatal("rotated credential missing", err)
	}
	browser.stopFailure = false
	if status, data = send("/api/command", rotated.Token, command, false); status == 200 || !strings.Contains(strings.ToLower(string(data)), "stale_lease") {
		t.Fatalf("replacement secret reused old cleanup lease: %d %s", status, data)
	}
	if status, _ = send("/api/command", original, command, false); status != http.StatusUnauthorized {
		t.Fatalf("old secret still authorized: %d", status)
	}
	if status, data = send("/api/command", "", domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, true); status != 200 {
		t.Fatalf("human recovery failed: %d %s", status, data)
	}
}
