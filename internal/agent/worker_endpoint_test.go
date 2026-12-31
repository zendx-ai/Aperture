package agent

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestClientFindsTheWorkspacesOwnWorker(t *testing.T) {
	t.Setenv("APERTURE_URL", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	const fallback = "http://127.0.0.1:4318"
	running := "http://" + listener.Addr().String()
	dir := t.TempDir()
	check := func(content, want string) {
		t.Helper()
		if content != "" {
			if err := os.WriteFile(filepath.Join(dir, "worker.json"), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		client, err := NewClient(dir, "cli", false)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if client.Endpoint != want {
			t.Errorf("endpoint for %q = %s, want %s", content, client.Endpoint, want)
		}
	}
	check("", fallback)
	check(`{"url":"`+running+`"}`, running)
	// A token must never follow an edited file off this computer.
	check(`{"url":"http://192.0.2.1:80"}`, fallback)
	check(`not json`, fallback)
	t.Setenv("APERTURE_URL", "http://127.0.0.1:9")
	check(`{"url":"`+running+`"}`, "http://127.0.0.1:9")
	t.Setenv("APERTURE_URL", "")
	_ = listener.Close()
	check(`{"url":"`+running+`"}`, fallback)
}
