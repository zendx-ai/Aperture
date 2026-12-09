package agent

import (
	"aperture/internal/buildinfo"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorReportsFailedHealthAndDependentSkips(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	t.Setenv("APERTURE_TOKEN", "doctor-test")
	t.Setenv("APERTURE_URL", "http://127.0.0.1:1")
	var out bytes.Buffer
	err := RunCLI(context.Background(), dir, []string{"doctor"}, &out)
	if err == nil || !strings.Contains(out.String(), "FAIL endpoint") || !strings.Contains(out.String(), "Fix:") || !strings.Contains(out.String(), "SKIP version") || !strings.Contains(out.String(), "SKIP credential") || !strings.Contains(out.String(), "SKIP mcp") {
		t.Fatalf("doctor should diagnose dependencies: err=%v output=%s", err, out.String())
	}
}
func doctorHTTP(t *testing.T, version string, authorized bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/health" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": version})
			return
		}
		if r.URL.Path != "/api/whoami" || !authorized {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"message":"invalid token"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"credentialId": "doctor-credential", "scope": "run", "client": "doctor-test"})
	}))
}

var _ = buildinfo.Current

func TestDoctorHandshakeReadOnlyAndFailureClasses(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		authorized    bool
		badDir        bool
		want          string
	}{
		{"healthy", buildinfo.Current().Version, true, false, "PASS mcp"},
		{"version mismatch", "other", true, false, "FAIL version"},
		{"rejected credential", buildinfo.Current().Version, false, false, "FAIL credential"},
		{"unsafe data", buildinfo.Current().Version, true, true, "FAIL data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			if tc.badDir {
				os.Chmod(dir, 0755)
			}
			home := t.TempDir()
			project := t.TempDir()
			server := doctorHTTP(t, tc.version, tc.authorized)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-test")
			t.Setenv("APERTURE_CLIENT", "doctor-test")
			if !tc.badDir {
				path := filepath.Join(project, "local-token")
				os.WriteFile(path, []byte("local-token"), 0600)
				writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, server.URL, path)
			}
			client, err := NewClient(dir, "doctor-test", false)
			if err != nil {
				t.Fatal(err)
			}
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(context.Background(), serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			var out bytes.Buffer
			err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: clientTransport}, &out)
			if !strings.Contains(out.String(), tc.want) || (tc.name == "healthy" && err != nil) || (tc.name != "healthy" && err == nil) {
				t.Fatalf("err=%v output=%s", err, out.String())
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Fatal("doctor wrote workspace files")
			}
			if strings.Contains(out.String(), "doctor-test") {
				t.Fatal("doctor leaked the token")
			}
		})
	}
}
func TestDoctorMalformedConfigFailsAndMissingConfigSkips(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	home := t.TempDir()
	project := t.TempDir()
	os.WriteFile(filepath.Join(project, ".mcp.json"), []byte(`{"mcpServers":`), 0600)
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "private-doctor-value")
	client, _ := NewClient(dir, "doctor", false)
	a, b := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	var out bytes.Buffer
	err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
	if err == nil || !strings.Contains(out.String(), "FAIL config Claude Code project") || !strings.Contains(out.String(), "SKIP config Cursor") {
		t.Fatalf("err=%v output=%s", err, out.String())
	}
}
func TestDoctorAcceptsVSCodeJSONC(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	home := t.TempDir()
	project := t.TempDir()
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "doctor-jsonc-secret")
	binary, _ := os.Executable()
	entry := map[string]any{"command": binary, "args": []string{"mcp"}, "env": map[string]string{"APERTURE_URL": server.URL, "APERTURE_DATA_DIR": dir, "APERTURE_CLIENT": "doctor-config", "APERTURE_TOKEN": "config-secret"}}
	data, _ := json.Marshal(entry)
	config := fmt.Sprintf("{ // user's comment\n \"servers\": {\"aperture\": %s,},}", data)
	os.MkdirAll(filepath.Join(project, ".vscode"), 0700)
	os.WriteFile(filepath.Join(project, ".vscode/mcp.json"), []byte(config), 0600)
	client, _ := NewClient(dir, "doctor", false)
	a, b := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	var out bytes.Buffer
	err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
	if err != nil || !strings.Contains(out.String(), "PASS config VS Code project") {
		t.Fatalf("valid JSONC failed: %v %s", err, out.String())
	}
}
func TestDoctorMCPProcess(t *testing.T) {
	if os.Getenv("APERTURE_DOCTOR_HELPER") != "1" {
		return
	}
	if err := RunDiagnosticMCP(context.Background(), os.Getenv("APERTURE_DATA_DIR")); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
func TestDoctorCommandTransportWritesNoFiles(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "doctor-command-private")
	t.Setenv("APERTURE_DATA_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDoctorMCPProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_DOCTOR_HELPER=1")
	var out bytes.Buffer
	project := t.TempDir()
	path := filepath.Join(project, "local-token")
	os.WriteFile(path, []byte("local-token"), 0600)
	writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, server.URL, path)
	err := Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: t.TempDir(), ProjectDir: project, Transport: &mcp.CommandTransport{Command: cmd}}, &out)
	if err != nil || !strings.Contains(out.String(), "PASS mcp") {
		t.Fatalf("handshake: %v %s", err, out.String())
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 0 {
		t.Fatal("diagnostic MCP wrote private state")
	}
}
func TestDoctorAcceptsDocumentedTOMLAndRejectsMalformedFields(t *testing.T) {
	for _, malformed := range []bool{false, true} {
		t.Run(fmt.Sprint(malformed), func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			home := t.TempDir()
			project := t.TempDir()
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-toml-secret")
			binary, _ := os.Executable()
			config := fmt.Sprintf("[mcp_servers.\"aperture\"] # configured client\ncommand = %q # installed executable\nargs = [\n 'mcp', # stdio\n]\ntool_timeout_sec = 120\nenv = { APERTURE_URL = %q, APERTURE_DATA_DIR = %q, APERTURE_CLIENT = 'doctor-config', APERTURE_TOKEN = 'config-secret' }\n", binary, server.URL, dir)
			config += "[[skills.config]]\npath = '/one'\n[[skills.config]]\npath = '/two'\n"
			if malformed {
				config += "[other]\nbroken = not_a_literal\n"
			}
			os.MkdirAll(filepath.Join(project, ".codex"), 0700)
			os.WriteFile(filepath.Join(project, ".codex/config.toml"), []byte(config), 0600)
			client, _ := NewClient(dir, "doctor", false)
			a, b := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			var out bytes.Buffer
			err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
			want := "PASS config Codex project"
			if malformed {
				want = "FAIL config Codex project"
			}
			if !strings.Contains(out.String(), want) || (!malformed && err != nil) || (malformed && err == nil) {
				t.Fatalf("validity=%v err=%v output=%s", !malformed, err, out.String())
			}
		})
	}
}
func TestDoctorRejectsRemoteTransportAndAcceptsClaudeLocalScope(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprint(local), func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			home := t.TempDir()
			project := t.TempDir()
			canonical, _ := filepath.EvalSymlinks(project)
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-scope-secret")
			binary, _ := os.Executable()
			entry := map[string]any{"command": binary, "args": []string{"mcp"}, "env": map[string]string{"APERTURE_URL": server.URL, "APERTURE_DATA_DIR": dir, "APERTURE_CLIENT": "doctor-local", "APERTURE_TOKEN": "config-secret"}}
			var config map[string]any
			path := filepath.Join(project, ".vscode/mcp.json")
			want := "FAIL config VS Code project"
			if local {
				config = map[string]any{"projects": map[string]any{canonical: map[string]any{"mcpServers": map[string]any{"aperture": entry}}}}
				path = filepath.Join(home, ".claude.json")
				want = "PASS config Claude Code user"
			} else {
				entry["type"] = "http"
				config = map[string]any{"servers": map[string]any{"aperture": entry}}
				os.MkdirAll(filepath.Dir(path), 0700)
			}
			data, _ := json.Marshal(config)
			os.WriteFile(path, data, 0600)
			client, _ := NewClient(dir, "doctor", false)
			a, b := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			var out bytes.Buffer
			err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
			if !strings.Contains(out.String(), want) || (local && err != nil) || (!local && err == nil) {
				t.Fatalf("local=%v err=%v output=%s", local, err, out.String())
			}
		})
	}
}
func TestDoctorRemainingFailureClassesHaveFixesAndSkips(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"bad endpoint", "FAIL endpoint"}, {"missing token", "FAIL token"}, {"empty token", "FAIL token"}, {"bad private files", "FAIL private-files"}, {"no tools", "FAIL mcp"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			home := t.TempDir()
			project := t.TempDir()
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-failure-secret")
			t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "missing.token"))
			if tc.name == "bad endpoint" {
				t.Setenv("APERTURE_URL", "https://remote.example")
			} else if tc.name == "missing token" || tc.name == "empty token" {
				t.Setenv("APERTURE_TOKEN", "")
				os.WriteFile(filepath.Join(dir, "agent-token"), []byte("forbidden-default-secret"), 0600)
				if tc.name == "empty token" {
					os.WriteFile(filepath.Join(dir, "missing.token"), nil, 0600)
				}
			} else if tc.name == "bad private files" {
				os.MkdirAll(filepath.Join(dir, "clients"), 0755)
			}
			client, clientErr := NewClient(dir, "doctor", false)
			var transport mcp.Transport
			var close func() = func() {}
			if clientErr == nil {
				a, b := mcp.NewInMemoryTransports()
				transport = b
				s := NewMCPServer(client)
				if tc.name == "no tools" {
					s = mcp.NewServer(&mcp.Implementation{Name: "empty", Version: "test"}, nil)
				}
				ss, err := s.Connect(context.Background(), a, nil)
				if err != nil {
					t.Fatal(err)
				}
				close = func() { ss.Close() }
			}
			defer close()
			var out bytes.Buffer
			err := Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: transport}, &out)
			if err == nil || !strings.Contains(out.String(), tc.want) || !strings.Contains(out.String(), "Fix:") {
				t.Fatalf("%s: %v %s", tc.name, err, out.String())
			}
			if (tc.name == "bad endpoint" || tc.name == "missing token" || tc.name == "empty token") && !strings.Contains(out.String(), "SKIP mcp") {
				t.Fatalf("dependent check did not skip: %s", out.String())
			}
			if strings.Contains(out.String(), "doctor-failure-secret") || strings.Contains(out.String(), "forbidden-default-secret") {
				t.Fatal("diagnostics revealed a token")
			}
		})
	}
}
func TestDoctorReportsUnterminatedJSONComment(t *testing.T) {
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	home := t.TempDir()
	project := t.TempDir()
	os.MkdirAll(filepath.Join(project, ".vscode"), 0700)
	os.WriteFile(filepath.Join(project, ".vscode/mcp.json"), []byte("/*"), 0600)
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "doctor-comment-secret")
	client, _ := NewClient(dir, "doctor", false)
	a, b := mcp.NewInMemoryTransports()
	ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	var out bytes.Buffer
	err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
	if err == nil || !strings.Contains(out.String(), "FAIL config VS Code project") {
		t.Fatalf("expected actionable config failure: %v %s", err, out.String())
	}
}
func TestDoctorRejectsMalformedTOMLLiteralsAndRedefinitions(t *testing.T) {
	cases := []string{"[[skills.config]]\npath = '/one'\n[mcp_servers.aperture.env]\nAPERTURE_CLIENT = 'replacement'\n", "[other]\nvalue = 9223372036854775808\n", "[other]\nvalue = 1__0\n", "[other]\nvalue = .5\n", "[other]\nvalue = " + strings.Repeat("[", 100) + "0" + strings.Repeat("]", 100) + "\n", "[other]\nvalue = \"\\a\"\n", "[mcp_servers.aperture.env]\nAPERTURE_CLIENT = 'replacement'\n"}
	for _, bad := range cases {
		t.Run(bad, func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			home := t.TempDir()
			project := t.TempDir()
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-invalid-secret")
			binary, _ := os.Executable()
			config := fmt.Sprintf("[mcp_servers.aperture]\ncommand = %q\nargs = [\"mcp\"]\nenv = { APERTURE_URL = %q, APERTURE_DATA_DIR = %q, APERTURE_CLIENT = 'doctor-config', APERTURE_TOKEN = 'config-secret' }\n", binary, server.URL, dir) + bad
			os.MkdirAll(filepath.Join(project, ".codex"), 0700)
			os.WriteFile(filepath.Join(project, ".codex/config.toml"), []byte(config), 0600)
			client, _ := NewClient(dir, "doctor", false)
			a, b := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			var out bytes.Buffer
			err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
			if err == nil || !strings.Contains(out.String(), "FAIL config Codex project") {
				t.Fatalf("malformed config passed: %v %s", err, out.String())
			}
		})
	}
}

func TestDoctorTOMLTableDefinitions(t *testing.T) {
	for _, kind := range []string{"implicit parent", "dotted redefinition", "empty table redefinition", "root array"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0700)
			home := t.TempDir()
			project := t.TempDir()
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-definitions-secret")
			binary, _ := os.Executable()
			commands := fmt.Sprintf("command = %q\nargs = ['mcp']\n", binary)
			fields := fmt.Sprintf("APERTURE_URL = %q\nAPERTURE_DATA_DIR = %q\nAPERTURE_CLIENT = 'doctor-config'\nAPERTURE_TOKEN = 'config-secret'\n", server.URL, dir)
			config := "[mcp_servers.aperture.env]\n" + fields + "[mcp_servers.aperture]\n" + commands
			if kind == "root array" {
				config = "[[mcp_servers]]\n" + config
			} else if kind == "dotted redefinition" {
				dotted := strings.ReplaceAll(fields, "APERTURE_", "env.APERTURE_")
				config = "[mcp_servers.aperture]\n" + commands + dotted + "[mcp_servers.aperture.env]\n"
			} else if kind == "empty table redefinition" {
				config = fmt.Sprintf("[mcp_servers.aperture.env]\n[mcp_servers.aperture]\n%senv = { APERTURE_URL = %q, APERTURE_DATA_DIR = %q, APERTURE_CLIENT = 'doctor-config', APERTURE_TOKEN = 'config-secret' }\n", commands, server.URL, dir)
			}
			os.MkdirAll(filepath.Join(project, ".codex"), 0700)
			os.WriteFile(filepath.Join(project, ".codex/config.toml"), []byte(config), 0600)
			client, _ := NewClient(dir, "doctor", false)
			a, b := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(context.Background(), a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			var out bytes.Buffer
			err = Doctor(context.Background(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
			valid := kind == "implicit parent"
			want := "FAIL config Codex project"
			if valid {
				want = "PASS config Codex project"
			}
			if !strings.Contains(out.String(), want) || (valid && err != nil) || (!valid && err == nil) {
				t.Fatalf("%s: %v %s", kind, err, out.String())
			}
		})
	}
}
