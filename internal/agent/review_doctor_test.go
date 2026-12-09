package agent

import (
	"bytes"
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

	"aperture/internal/buildinfo"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func reviewDoctor(t *testing.T, dir, home, project string) (string, error) {
	t.Helper()
	client, err := NewClient(dir, "doctor", false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := mcp.NewInMemoryTransports()
	session, err := NewMCPServer(client).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var out bytes.Buffer
	err = Doctor(t.Context(), DoctorOptions{DataDir: dir, HomeDir: home, ProjectDir: project, Transport: b}, &out)
	return out.String(), err
}

func writeDoctorConfig(t *testing.T, path, dir, endpoint, tokenPath string) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"aperture": map[string]any{"command": binary, "args": []string{"mcp"}, "env": map[string]string{"APERTURE_DATA_DIR": dir, "APERTURE_URL": endpoint, "APERTURE_CLIENT": "config-client", "APERTURE_TOKEN_FILE": tokenPath}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorSkipsAbsentEntriesAndOversizedConfigs(t *testing.T) {
	for _, data := range []string{`{"mcpServers":{"other":{}}}`, strings.Repeat(" ", (1<<20)+1)} {
		t.Run(fmt.Sprint(len(data)), func(t *testing.T) {
			dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()
			os.Chmod(dir, 0700)
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-secret")
			os.WriteFile(filepath.Join(dir, "agent-token"), []byte("config-secret"), 0600)
			writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, server.URL, filepath.Join(dir, "agent-token"))
			os.WriteFile(filepath.Join(home, ".claude.json"), []byte(data), 0600)
			output, err := reviewDoctor(t, dir, home, project)
			if err != nil || !strings.Contains(output, "SKIP config Claude Code user") || strings.Contains(output, "FAIL config Claude Code user") {
				t.Fatalf("err=%v output=%s", err, output)
			}
		})
	}
}

func TestDoctorFailsWhenNoLocationHasAperture(t *testing.T) {
	dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()
	os.Chmod(dir, 0700)
	server := doctorHTTP(t, buildinfo.Current().Version, true)
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "doctor-secret")
	output, err := reviewDoctor(t, dir, home, project)
	if err == nil || !strings.Contains(output, "FAIL configs: no aperture entry") {
		t.Fatalf("err=%v output=%s", err, output)
	}
}

func TestDoctorInspectedConfigCannotChooseCredentialDestination(t *testing.T) {
	for _, outside := range []bool{false, true} {
		t.Run(fmt.Sprint(outside), func(t *testing.T) {
			dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()
			os.Chmod(dir, 0700)
			server := doctorHTTP(t, buildinfo.Current().Version, true)
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "doctor-secret")
			var requests atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Write([]byte(`{"credentialId":"other","scope":"run"}`))
			}))
			defer other.Close()
			path, endpoint := filepath.Join(dir, "agent-token"), other.URL
			if outside {
				path, endpoint = filepath.Join(t.TempDir(), "outside-token"), server.URL
			}
			os.WriteFile(path, []byte("must-stay-local"), 0600)
			writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, endpoint, path)
			output, err := reviewDoctor(t, dir, home, project)
			if err != nil || requests.Load() != 0 || !strings.Contains(output, "SKIP config Claude Code project network") {
				t.Fatalf("requests=%d err=%v output=%s", requests.Load(), err, output)
			}
		})
	}
}

func TestDoctorOwnTokenFileOutsideWorkspaceIsLocalOnly(t *testing.T) {
	dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()
	os.Chmod(dir, 0700)
	var credentials atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": buildinfo.Current().Version})
			return
		}
		credentials.Add(1)
		w.Write([]byte(`{"credentialId":"credential","scope":"run"}`))
	}))
	defer api.Close()
	path := filepath.Join(project, "outside-token")
	os.WriteFile(path, []byte("outside-secret"), 0600)
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", path)
	writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, api.URL, path)
	output, err := reviewDoctor(t, dir, home, project)
	if err != nil || credentials.Load() != 0 || !strings.Contains(output, "SKIP credential") {
		t.Fatalf("outside credential sent: requests=%d err=%v output=%s", credentials.Load(), err, output)
	}
}

func TestDoctorConfigNetworkSkipsFailedDependencies(t *testing.T) {
	for _, healthOK := range []bool{false, true} {
		t.Run(fmt.Sprint(healthOK), func(t *testing.T) {
			dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()
			os.Chmod(dir, 0700)
			var configRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/health" {
					json.NewEncoder(w).Encode(map[string]any{"ok": healthOK, "version": buildinfo.Current().Version})
					return
				}
				if r.Header.Get("Authorization") == "Bearer config-secret" {
					configRequests.Add(1)
				}
				w.WriteHeader(401)
			}))
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "rejected-doctor-secret")
			os.WriteFile(filepath.Join(dir, "agent-token"), []byte("config-secret"), 0600)
			writeDoctorConfig(t, filepath.Join(project, ".mcp.json"), dir, server.URL, filepath.Join(dir, "agent-token"))
			output, err := reviewDoctor(t, dir, home, project)
			if err == nil || configRequests.Load() != 0 || !strings.Contains(output, "PASS config Claude Code project:") || !strings.Contains(output, "SKIP config Claude Code project network") {
				t.Fatalf("requests=%d err=%v output=%s", configRequests.Load(), err, output)
			}
		})
	}
}

func TestDiagnosticMCPListsToolsButRefusesEveryTool(t *testing.T) {
	var requests atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.Write([]byte(`{}`)) }))
	defer api.Close()
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "diagnostic-token")
	t.Setenv("APERTURE_DATA_DIR", dir)
	cmd := exec.Command(os.Args[0], "-test.run=^TestDoctorMCPProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_DOCTOR_HELPER=1")
	peer := mcp.NewClient(&mcp.Implementation{Name: "diagnostic", Version: "test"}, nil)
	cs, err := peer.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(listed.Tools) == 0 {
		t.Fatalf("handshake: %v", err)
	}
	for name, args := range map[string]map[string]any{"aperture_workspace": {}, "aperture_control": {"operation": "recover", "sessionId": "session"}, "aperture_upload": {"path": filepath.Join(dir, "missing")}, "aperture_screenshot": {"sessionId": "session"}} {
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		data, _ := json.Marshal(result)
		if err != nil || !result.IsError || !strings.Contains(string(data), "diagnostic server does not run tools") {
			t.Fatalf("%s: %s %v", name, data, err)
		}
	}
	files, _ := os.ReadDir(dir)
	if requests.Load() != 0 || len(files) != 0 {
		t.Fatalf("diagnostic made requests=%d files=%v", requests.Load(), files)
	}
}
