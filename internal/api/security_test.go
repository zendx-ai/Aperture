package api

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

	"aperture/internal/api/apitest"
	"aperture/internal/browser"
	"aperture/internal/workspace"
)

func TestTokenScopesRotationAndDiagnostics(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	request := func(method, path, body, token string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token == "" {
			req.AddCookie(cookie)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}
	status, raw := request("POST", "/api/connection/tokens", `{"name":"Research reader","scope":"read"}`, "")
	if status != 200 {
		t.Fatalf("create token %d: %s", status, raw)
	}
	var created struct {
		Token    string `json:"token"`
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
	}
	if err = json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if status, raw = request("GET", "/api/state", "", created.Token); status != 200 {
		t.Fatalf("read state %d: %s", status, raw)
	}
	if status, raw = request("POST", "/api/command", `{"type":"settings.update","input":{"maxSessions":2}}`, created.Token); status != 403 {
		t.Fatalf("read token mutated settings %d: %s", status, raw)
	}
	if status, raw = request("POST", "/api/connection/tokens/"+created.Metadata.ID+"/rotate", "{}", ""); status != 200 {
		t.Fatalf("rotate %d: %s", status, raw)
	}
	var rotated struct {
		Token string `json:"token"`
	}
	json.Unmarshal(raw, &rotated)
	if status, raw = request("GET", "/api/state", "", created.Token); status != 401 {
		t.Fatalf("old token accepted %d: %s", status, raw)
	}
	if status, _ = request("GET", "/api/state", "", rotated.Token); status != 200 {
		t.Fatal("new token rejected")
	}
	if status, raw = request("POST", "/api/connection/tokens/"+created.Metadata.ID+"/revoke", "{}", ""); status != 200 {
		t.Fatalf("revoke %d: %s", status, raw)
	}
	if status, _ = request("GET", "/api/state", "", rotated.Token); status != 401 {
		t.Fatal("revoked token accepted")
	}
	if status, raw = request("POST", "/api/command", `{"type":"profile.create","input":{"name":"SECRET profile content"}}`, ""); status != 200 {
		t.Fatalf("create profile %d: %s", status, raw)
	}
	if status, raw = request("GET", "/api/diagnostics/preview", "", ""); status != 200 {
		t.Fatalf("diagnostics %d: %s", status, raw)
	}
	for _, private := range []string{"SECRET", dir, created.Token, rotated.Token, "hash", "query"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatalf("diagnostics exposed %q: %s", private, raw)
		}
	}
	registry, err := os.ReadFile(filepath.Join(dir, "agent-tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(registry, []byte(created.Token)) || bytes.Contains(registry, []byte(rotated.Token)) {
		t.Fatal("token registry contains plaintext")
	}
}

func TestRejectsUnsafePrivateTokenFiles(t *testing.T) {
	for _, kind := range []string{"permissions", "symlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := privateTempDir(t)
			path := filepath.Join(dir, "agent-token")
			switch kind {
			case "permissions":
				if err := os.WriteFile(path, []byte(strings.Repeat("x", 32)), 0600); err != nil {
					t.Fatal(err)
				}
				// A private umask must not turn this intentionally unsafe fixture into a safe file.
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "token")
				os.WriteFile(target, []byte(strings.Repeat("x", 32)), 0600)
				os.Symlink(target, path)
			case "directory":
				os.Mkdir(path, 0700)
			}
			service, err := New(&fakeWorkspace{}, Options{DataDir: dir})
			if err == nil {
				service.Close()
				t.Fatal("unsafe token file accepted")
			}
		})
	}
}

func TestRevokedDefaultTokenStaysRevokedAfterServerRestart(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	secret := apitest.GeneratedToken(t, dir)
	server := httptest.NewServer(service.Handler())
	cookie := bootstrapUI(t, service, server.URL)
	revoke, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/default/revoke", strings.NewReader(`{}`))
	revoke.AddCookie(cookie)
	response, err := http.DefaultClient.Do(revoke)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("revoke: %d", response.StatusCode)
	}
	server.Close()
	service.Close()
	if _, err = os.Stat(filepath.Join(dir, "agent-token")); !os.IsNotExist(err) {
		t.Fatalf("default credential not removed: %v", err)
	}
	service, err = New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server = httptest.NewServer(service.Handler())
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL+"/api/state", nil)
	req.Header.Set("Authorization", "Bearer "+string(secret))
	response, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("default credential resurrected after restart")
	}
	cookie = bootstrapUI(t, service, server.URL)
	rotate, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/default/rotate", strings.NewReader(`{}`))
	rotate.AddCookie(cookie)
	response, err = http.DefaultClient.Do(rotate)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("human recovery failed: %d %s", response.StatusCode, body)
	}
}

func TestAPIRejectsExposedDirectoryWithoutRepairingItSilently(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	service, err := New(&fakeWorkspace{}, Options{DataDir: dir})
	if err == nil {
		service.Close()
		t.Fatal("exposed existing directory accepted")
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatal("unsafe directory was silently changed instead of rejected")
	}
}

func TestRepeatedAuthenticationRemainsDeniedUntilTokenPersistenceRecovers(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	secret := apitest.GeneratedToken(t, dir)
	registry := filepath.Join(dir, "agent-tokens.json")
	if err := os.Chmod(registry, 0644); err != nil {
		t.Fatal(err)
	}
	request := func() int {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/connection", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+string(secret))
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
		return response.StatusCode
	}
	for attempt := 1; attempt <= 3; attempt++ {
		if status := request(); status != http.StatusServiceUnavailable {
			t.Fatalf("authentication attempt %d accepted while the token registry remained nonprivate: HTTP %d", attempt, status)
		}
	}
	if err := os.Chmod(registry, 0600); err != nil {
		t.Fatal(err)
	}
	// The recovered credential authenticates as an agent and reaches the
	// connection endpoint's separate human-only check, without launching a browser.
	if status := request(); status != http.StatusForbidden {
		t.Fatalf("authentication did not recover after restoring private persistence: HTTP %d", status)
	}
}
