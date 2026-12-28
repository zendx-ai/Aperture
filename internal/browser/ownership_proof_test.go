package browser

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestOwnerIdentityIgnoresControllerLocaleAndZone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native process ownership is Unix-only")
	}
	pid := os.Getpid()
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("TZ", "Asia/Tokyo")
	tokyo, _, err := processIdentity(pid, ownerClock)
	if err != nil {
		t.Fatalf("day-first locale broke process identity: %v", err)
	}
	t.Setenv("LC_ALL", "fr_FR.UTF-8")
	t.Setenv("TZ", "America/New_York")
	newYork, _, err := processIdentity(pid, ownerClock)
	if err != nil {
		t.Fatal(err)
	}
	if tokyo != newYork {
		t.Fatalf("owner start time depends on the controller environment: %q vs %q", tokyo, newYork)
	}
}

func TestOwnerCleanupRetainsAmbiguousProfileProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native process ownership is Unix-only")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "profile with space")
	// A shell may replace itself with an external command and lose $0.
	// Keep it in a shell builtin until cleanup closes the input pipe.
	child := exec.Command("sh", "-c", "read -r done", "--user-data-dir="+dir)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		_ = input.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = child.Wait() })
	r := New(root)
	defer r.Close()
	record := func(id, clock string) string {
		path := filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".json")
		if err := os.MkdirAll(r.ownerDir, 0700); err != nil {
			t.Fatal(err)
		}
		data := map[string]any{"sessionId": id, "profileDirectory": dir, "pid": child.Process.Pid, "started": "Thu Jan  1 00:00:00 1970", "clock": clock}
		if err := privateJSON(path, data); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, clock := range []string{ownerClock, "unknown-clock"} {
		id := uuid.NewString()
		path := record(id, clock)
		if _, err := r.cleanupOwner(id); ownerErrorCode(err) != "CLEANUP_UNCONFIRMED" {
			t.Fatalf("%s: mismatched live profile process was treated as gone: %v", clock, err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s: ambiguous ownership record was deleted: %v", clock, err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if exists, err := processExists(child.Process.Pid); err != nil || !exists {
		t.Fatal("cleanup killed a process whose identity did not match")
	}
}

func ownerErrorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.CodeValue()
	}
	return ""
}

func TestRejectedWorkerLaunchNeedsNoCleanupProof(t *testing.T) {
	root := t.TempDir()
	shim := t.TempDir()
	// Docker cannot prove that nothing was spawned; the runtime must not ask it.
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(shim, "docker"), []byte("#!/bin/sh\nexit 42\n"), 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(enginePolicyPath(profile), []byte(`{"schema":1,"family":"regular","keychainMode":"system"}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "fingerprint", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
	if ownerErrorCode(err) != "ENGINE_POLICY_INVALID" {
		t.Fatalf("native profile opened in the worker: %v", err)
	}
	if _, err = r.Stop(ctx, id); err != nil {
		t.Fatalf("rejected launch left the profile awaiting cleanup proof: %v", err)
	}
	// Unavailable Docker rejects the launch after intent is journaled but
	// before `docker run`; nothing was spawned there either.
	id = uuid.NewString()
	_, err = r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "fingerprint", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = filepath.Join(root, "fresh") }))
	if err == nil {
		t.Fatal("worker launched without Docker")
	}
	if _, err = r.Stop(ctx, id); err != nil {
		t.Fatalf("Docker preflight failure left the profile awaiting cleanup proof: %v", err)
	}
}
