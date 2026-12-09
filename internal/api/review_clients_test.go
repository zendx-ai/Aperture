package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/workspace"
)

func reviewClientAPI(t *testing.T) (*Server, string, func(string, string) (int, map[string]json.RawMessage)) {
	t.Helper()
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	service, err := New(ws, Options{DataDir: dir, MCPCommand: "/opt/aperture"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	cookie := bootstrapUI(t, service, server.URL)
	call := func(path, body string) (int, map[string]json.RawMessage) {
		t.Helper()
		req, _ := http.NewRequest("POST", server.URL+path, strings.NewReader(body))
		req.AddCookie(cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var data map[string]json.RawMessage
		if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, data
	}
	return service, dir, call
}

func TestClientRotationRepairsUnsafeFiles(t *testing.T) {
	for _, kind := range []string{"mode", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			_, _, call := reviewClientAPI(t)
			status, data := call("/api/connection/tokens/clients", `{"client":"codex"}`)
			var client connectedClient
			json.Unmarshal(data["client"], &client)
			if status != 200 {
				t.Fatalf("connect: %d %s", status, data)
			}
			external := filepath.Join(t.TempDir(), "external")
			os.WriteFile(external, []byte("preserve-external"), 0600)
			if kind == "mode" {
				os.Chmod(client.TokenFile, 0644)
			} else {
				os.Remove(client.TokenFile)
				os.Symlink(external, client.TokenFile)
			}
			status, data = call("/api/connection/tokens/"+client.CredentialID+"/rotate", `{}`)
			info, err := os.Lstat(client.TokenFile)
			if status != 200 || err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
				t.Fatalf("rotation failed repair: %d %s %v", status, data, err)
			}
			bytes, _ := os.ReadFile(external)
			if string(bytes) != "preserve-external" {
				t.Fatal("rotation followed a symlink")
			}
		})
	}
}

func TestRevokedClientReconnectUsesRequestedScope(t *testing.T) {
	_, _, call := reviewClientAPI(t)
	status, data := call("/api/connection/tokens/clients", `{"client":"codex","scope":"admin"}`)
	var old connectedClient
	json.Unmarshal(data["client"], &old)
	if status != 200 {
		t.Fatal(status)
	}
	if status, _ := call("/api/connection/tokens/clients", `{"client":"codex","scope":"run"}`); status != 409 {
		t.Fatalf("live scope changed: %d", status)
	}
	if status, _ := call("/api/connection/tokens/"+old.CredentialID+"/revoke", `{}`); status != 200 {
		t.Fatal(status)
	}
	status, data = call("/api/connection/tokens/clients", `{"client":"codex","scope":"run"}`)
	var fresh connectedClient
	json.Unmarshal(data["client"], &fresh)
	if status != 200 || fresh.Scope != "run" || fresh.CredentialID == old.CredentialID {
		t.Fatalf("reconnect did not replace revoked credential: %d %s", status, data)
	}
}

func TestTokenRevokeRemovesOnlyItsGrantDirectory(t *testing.T) {
	_, dir, call := reviewClientAPI(t)
	var clients []connectedClient
	for _, kind := range []string{"codex", "cursor"} {
		status, data := call("/api/connection/tokens/clients", `{"client":"`+kind+`"}`)
		var client connectedClient
		json.Unmarshal(data["client"], &client)
		if status != 200 {
			t.Fatal(status)
		}
		clients = append(clients, client)
		path := filepath.Join(dir, "clients", client.CredentialID)
		os.Mkdir(path, 0700)
		os.WriteFile(filepath.Join(path, "grant.json"), []byte("private-grant"), 0600)
	}
	if status, _ := call("/api/connection/tokens/"+clients[0].CredentialID+"/revoke", `{}`); status != 200 {
		t.Fatal(status)
	}
	if _, err := os.Stat(filepath.Join(dir, "clients", clients[0].CredentialID)); !os.IsNotExist(err) {
		t.Fatalf("revoked grants remain: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "clients", clients[1].CredentialID, "grant.json")); err != nil {
		t.Fatalf("other grants removed: %v", err)
	}
}

func TestAuthenticationPersistenceFailureIsUnavailable(t *testing.T) {
	service, dir, _ := reviewClientAPI(t)
	secret, _, err := service.tokens.Create("persistence-test", "run")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent-tokens.json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	res := httptest.NewRecorder()
	service.Handler().ServeHTTP(res, req)
	if res.Code != 503 || !strings.Contains(res.Body.String(), `"code":"unavailable"`) {
		t.Fatalf("storage failure rejected credential: %d %s", res.Code, res.Body.String())
	}
}
