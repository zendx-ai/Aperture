package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientTokenSources(t *testing.T) {
	for _, tc := range []struct {
		name, env, file, want string
		missing               bool
	}{
		{"environment wins", "environment", "file", "environment", false},
		{"explicit file", "", "file", "file", false},
		{"default file", "", "", "default", false},
		{"missing explicit file", "", "", "", true},
		{"empty explicit file", "", " ", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "agent-token"), []byte("default"), 0600)
			t.Setenv("APERTURE_TOKEN", tc.env)
			t.Setenv("APERTURE_TOKEN_FILE", "")
			os.Unsetenv("APERTURE_TOKEN_FILE")
			if tc.file != "" || tc.missing {
				path := filepath.Join(dir, "chosen.token")
				if !tc.missing {
					os.WriteFile(path, []byte(tc.file), 0600)
				}
				t.Setenv("APERTURE_TOKEN_FILE", path)
			}
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Header.Get("Authorization") != "Bearer "+tc.want {
					t.Errorf("wrong credential: got %q", r.Header.Get("Authorization"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"version":"test"}`))
			}))
			defer server.Close()
			t.Setenv("APERTURE_URL", server.URL)
			client, err := NewClient(dir, "source-test", false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.State(context.Background())
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "APERTURE_TOKEN_FILE") || calls != 0 {
					t.Fatalf("explicit file should fail before HTTP: err=%v calls=%d", err, calls)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestClientExplicitEmptyTokenPathDoesNotFallback(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "agent-token"), []byte("default"), 0600)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", "")
	t.Setenv("APERTURE_URL", "http://127.0.0.1:1")
	client, err := NewClient(dir, "empty-path", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.State(context.Background())
	if err == nil || !strings.Contains(err.Error(), "APERTURE_TOKEN_FILE") {
		t.Fatalf("empty explicit path must fail without fallback: %v", err)
	}
}
func TestClientRefusesPublicTokenFileBeforeHTTP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chosen.token")
	os.WriteFile(path, []byte("public-secret"), 0644)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", path)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.Write([]byte(`{}`)) }))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	client, err := NewClient(dir, "private-token", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.State(context.Background())
	if err == nil || calls != 0 {
		t.Fatalf("public token admitted: err=%v calls=%d", err, calls)
	}
}
