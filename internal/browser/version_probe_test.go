package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestBrowserProbeErrorsRemainPrivateAndSpecific(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	path := filepath.Join(t.TempDir(), "private-tool")
	if err := checkBrowserDowngrade(t.Context(), path, "150.0.0.0"); err == nil || err.Error() != domain.VersionProbeStart {
		t.Fatalf("missing executable: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := probeBrowserDowngrade(t.Context(), path, "150.0.0.0", 100*time.Millisecond); err == nil || err.Error() != domain.VersionProbeTimeout {
		t.Fatalf("timeout: %v", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkBrowserDowngrade(cancelled, path, "150.0.0.0"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"invalid", "echo private-output", "unrecognized"},
		{"exit", "echo private-output >&2; exit 7", "exited"},
	} {
		p := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+tc.body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		err := checkBrowserDowngrade(t.Context(), p, "150.0.0.0")
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-output") || strings.Contains(err.Error(), p) {
			t.Errorf("wrong safe probe error for %s: %v", tc.name, err)
		}
	}
}
