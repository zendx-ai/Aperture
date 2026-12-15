package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWorkerRelayRunDeletesConfigPublishesReadyAndStopsOnSignal(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "proxy.json")
	readyPath := filepath.Join(dir, "proxy-ready.url")

	if err := os.WriteFile(cfgPath, []byte(`{"server":"http://127.0.0.1:8888","username":"u","password":"p"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(cfgPath)
		_ = os.Remove(readyPath)
	})

	done := make(chan error, 1)
	go func() {
		done <- run([]string{"-config", cfgPath, "-ready", readyPath})
	}()

	deadline := time.Now().Add(3 * time.Second)
	var readyRaw []byte
	for time.Now().Before(deadline) {
		var err error
		readyRaw, err = os.ReadFile(readyPath)
		if err == nil && strings.HasPrefix(string(readyRaw), "http://127.0.0.1:") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	addr := strings.TrimSpace(string(readyRaw))
	if !strings.HasPrefix(addr, "http://127.0.0.1:") {
		t.Fatalf("relay did not publish loopback ready file: %q", addr)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("relay did not remove config credential file: stat err=%v", err)
	}
	hostPort := strings.TrimPrefix(addr, "http://")
	conn, err := net.DialTimeout("tcp", hostPort, time.Second)
	if err != nil {
		t.Fatalf("failed to connect to ready relay %s: %v", hostPort, err)
	}
	_ = conn.Close()

	proc, _ := os.FindProcess(os.Getpid())
	_ = proc.Signal(syscall.SIGTERM)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("relay exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not exit cleanly after SIGTERM")
	}
}

func TestWorkerRelayFailsClosedWhenConfigMissingOrUnremovable(t *testing.T) {
	dir := t.TempDir()
	missingErr := run([]string{"-config", filepath.Join(dir, "missing.json"), "-ready", filepath.Join(dir, "ready.url")})
	if missingErr == nil {
		t.Fatal("expected error when worker proxy config file does not exist")
	}
	// Make directory read-only when running unprivileged so unlinking fails.
	if os.Geteuid() != 0 {
		roDir := filepath.Join(dir, "ro")
		if err := os.MkdirAll(roDir, 0700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(roDir, "proxy.json")
		if err := os.WriteFile(cfgPath, []byte(`{"server":"http://127.0.0.1:8888","username":"u","password":"p"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0700) })
		readyPath := filepath.Join(dir, "ro-ready.url")
		if err := run([]string{"-config", cfgPath, "-ready", readyPath}); err == nil {
			t.Fatal("expected error when credential file cannot be unlinked")
		}
		if _, statErr := os.Stat(readyPath); !os.IsNotExist(statErr) {
			t.Fatalf("ready file should not be published when config deletion fails: stat err=%v", statErr)
		}
	}
}
