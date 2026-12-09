package api

import (
	"aperture/internal/workspace"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectClientCreatesPrivateRunCredential(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir, MCPCommand: "/opt/aperture"})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	project := t.TempDir()
	input, _ := json.Marshal(map[string]string{"client": "claude-code", "projectDir": project})
	req, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/clients", bytes.NewReader(input))
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var result struct {
		Client struct{ ID, CredentialID, Scope, TokenFile string }
		Config struct{ Content string }
	}
	if err = json.NewDecoder(res.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || result.Client.Scope != "run" || result.Client.CredentialID == "" {
		t.Fatalf("connect status=%d client=%+v", res.StatusCode, result.Client)
	}
	secret, err := os.ReadFile(result.Client.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(secret) < 30 || strings.Contains(result.Config.Content, string(secret)) {
		t.Fatal("configuration disclosed or omitted credential")
	}
	for path, mode := range map[string]os.FileMode{result.Client.TokenFile: 0600, filepath.Dir(result.Client.TokenFile): 0700} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("private mode %s: %v", path, err)
		}
	}
	req, _ = http.NewRequest("GET", server.URL+"/api/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+string(secret))
	req.Header.Set("X-Aperture-Client", result.Client.ID)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var identity map[string]string
	json.NewDecoder(res.Body).Decode(&identity)
	if res.StatusCode != 200 || identity["scope"] != "run" || identity["credentialId"] != result.Client.CredentialID {
		t.Fatalf("whoami %d %+v", res.StatusCode, identity)
	}
}
func TestClientReconnectRotateAndRevoke(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir, MCPCommand: "/opt/aperture"})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	call := func(path, body string) map[string]json.RawMessage {
		t.Helper()
		req, _ := http.NewRequest("POST", server.URL+path, strings.NewReader(body))
		req.AddCookie(cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v map[string]json.RawMessage
		json.NewDecoder(res.Body).Decode(&v)
		if res.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, v)
		}
		return v
	}
	var a, b struct{ ID, CredentialID, Scope, TokenFile string }
	first := call("/api/connection/tokens/clients", `{"client":"claude-desktop"}`)
	json.Unmarshal(first["client"], &a)
	old, _ := os.ReadFile(a.TokenFile)
	before, _ := os.Stat(a.TokenFile)
	second := call("/api/connection/tokens/clients", `{"client":"claude-desktop"}`)
	json.Unmarshal(second["client"], &b)
	again, _ := os.ReadFile(b.TokenFile)
	if a != b || !bytes.Equal(old, again) {
		t.Fatal("reconnect did not reuse credential")
	}
	other := call("/api/connection/tokens/clients", `{"client":"cursor"}`)
	json.Unmarshal(other["client"], &b)
	otherSecret, _ := os.ReadFile(b.TokenFile)
	rotated := call("/api/connection/tokens/"+a.CredentialID+"/rotate", `{}`)
	if _, ok := rotated["token"]; ok {
		t.Fatal("client rotation returned its private secret")
	}
	fresh, err := os.ReadFile(a.TokenFile)
	after, _ := os.Stat(a.TokenFile)
	if err != nil || bytes.Equal(old, fresh) || os.SameFile(before, after) {
		t.Fatalf("rotation did not atomically replace file: %v", err)
	}
	for _, tc := range []struct {
		secret string
		status int
	}{{string(old), 401}, {string(fresh), 200}} {
		req, _ := http.NewRequest("GET", server.URL+"/api/whoami", nil)
		req.Header.Set("Authorization", "Bearer "+tc.secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Errorf("credential status=%d want=%d", res.StatusCode, tc.status)
		}
	}
	call("/api/connection/tokens/"+a.CredentialID+"/revoke", `{}`)
	if _, err = os.Stat(a.TokenFile); !os.IsNotExist(err) {
		t.Fatal("revocation left its client file")
	}
	retained, _ := os.ReadFile(b.TokenFile)
	if !bytes.Equal(retained, otherSecret) {
		t.Fatal("revocation changed another credential's file")
	}
}
func TestClientReconnectRefusesUnsafeDirectory(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir, MCPCommand: "/opt/aperture"})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	call := func() int {
		req, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/clients", strings.NewReader(`{"client":"cursor"}`))
		req.AddCookie(cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}
	if call() != 200 {
		t.Fatal("initial connect failed")
	}
	os.Chmod(filepath.Join(dir, "clients"), 0755)
	defer os.Chmod(filepath.Join(dir, "clients"), 0700)
	if call() == 200 {
		t.Fatal("reconnect admitted a publicly readable client directory")
	}
}
func TestFiveClientConfigurationGoldensAndHumanAuthority(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir, MCPCommand: "/opt/aperture"})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	project := t.TempDir()
	common := `"args": ["mcp"], "command": "/opt/aperture", "env": {"APERTURE_CLIENT":"$CLIENT", "APERTURE_DATA_DIR":"$DATA", "APERTURE_TOKEN_FILE":"$TOKEN_FILE", "APERTURE_URL":"$ENDPOINT"}`
	goldens := map[string]string{
		"claude-code":    `{"mcpServers":{"aperture":{` + common + `,"type":"stdio","timeout":120000}}}`,
		"claude-desktop": `{"mcpServers":{"aperture":{` + common + `}}}`,
		"cursor":         `{"mcpServers":{"aperture":{` + common + `,"type":"stdio"}}}`,
		"vscode":         `{"servers":{"aperture":{` + common + `,"type":"stdio"}}}`,
		"codex":          "[mcp_servers.aperture]\ncommand = \"/opt/aperture\"\nargs = [\"mcp\"]\ntool_timeout_sec = 120\n\n[mcp_servers.aperture.env]\nAPERTURE_CLIENT = \"$CLIENT\"\nAPERTURE_DATA_DIR = \"$DATA\"\nAPERTURE_TOKEN_FILE = \"$TOKEN_FILE\"\nAPERTURE_URL = \"$ENDPOINT\"\n",
	}
	for _, kind := range []string{"claude-code", "claude-desktop", "cursor", "codex", "vscode"} {
		t.Run(kind, func(t *testing.T) {
			folder := project
			if kind == "claude-desktop" {
				folder = ""
			}
			input, _ := json.Marshal(map[string]string{"client": kind, "projectDir": folder})
			req, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/clients", bytes.NewReader(input))
			req.AddCookie(cookie)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var setup struct {
				Client struct{ ID, CredentialID, TokenFile, Scope string }
				Config struct{ Content, Command, Path string }
			}
			json.NewDecoder(res.Body).Decode(&setup)
			if res.StatusCode != 200 || setup.Client.Scope != "run" {
				t.Fatalf("connect %d", res.StatusCode)
			}
			content := strings.NewReplacer(setup.Client.TokenFile, "$TOKEN_FILE", setup.Client.ID, "$CLIENT", dir, "$DATA", server.URL, "$ENDPOINT").Replace(setup.Config.Content)
			if kind == "codex" {
				if content != goldens[kind] {
					t.Fatalf("golden differs:\n%s\nwant:\n%s", content, goldens[kind])
				}
			} else {
				var got, want any
				json.Unmarshal([]byte(content), &got)
				json.Unmarshal([]byte(goldens[kind]), &want)
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(want)
				if !bytes.Equal(gotJSON, wantJSON) {
					t.Fatalf("golden differs: %s want %s", gotJSON, wantJSON)
				}
			}
			secret, _ := os.ReadFile(setup.Client.TokenFile)
			if strings.Contains(setup.Config.Content, string(secret)) || strings.Contains(setup.Config.Command, string(secret)) {
				t.Fatal("copied config leaked secret")
			}
			if kind == "claude-code" && (!strings.Contains(setup.Config.Command, "claude mcp add --scope project") || !strings.Contains(setup.Config.Command, "MCP_TOOL_TIMEOUT=120000")) {
				t.Fatal("missing Claude Code CLI setup")
			}
			for _, scope := range []string{"read", "run", "admin"} {
				credential, _, err := service.tokens.Create(fmt.Sprintf("authority %s %s", kind, scope), scope)
				if err != nil {
					t.Fatal(err)
				}
				req, _ := http.NewRequest("POST", server.URL+"/api/connection/tokens/clients", bytes.NewReader(input))
				req.Header.Set("Authorization", "Bearer "+credential)
				denied, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				denied.Body.Close()
				if denied.StatusCode != 403 {
					t.Fatalf("%s agent could connect: %d", scope, denied.StatusCode)
				}
			}
		})
	}
}
