package browser

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWorkerStopConfirmsAsynchronousRemoval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Docker CLI boundary fixture uses a POSIX shell")
	}
	// Model an exited --rm container that remains inspectable while Docker
	// removes it. All inspections after the name lookup must pin the ID.
	const docker = `#!/bin/sh
set -eu
case "$1" in
  inspect)
    if [ -f "$DIR/gone" ]; then echo "No such object" >&2; exit 1; fi
    owner="$SESSION"
    running=false
    if [ "$2" = "$NAME" ]; then
      if [ -e "$DIR/lookup" ]; then echo retry-by-name >> "$DIR/removed"; exit 2; fi
      : > "$DIR/lookup"
      if [ "$MODE" = invalid ]; then echo '{"running":false}'; exit 0; fi
      if [ "$MODE" = slow ]; then running=true; fi
    elif [ "$2" != "$ID" ]; then
      exit 2
    fi
    if [ "$MODE" = conflict ] && [ "$2" = "$ID" ]; then owner=foreign; fi
    if [ -f "$DIR/removed" ]; then
      case "$MODE" in
        slow)
          if [ -f "$DIR/checked" ]; then echo "No such object" >&2; exit 1; fi
          : > "$DIR/checked" ;;
        unavailable) echo "Docker unavailable" >&2; exit 2 ;;
      esac
    fi
    printf '{"id":"%s","session":"%s","running":%s}\n' "$ID" "$owner" "$running" ;;
  stop)
    [ "$2" = -t ] && [ "$3" = 5 ] && [ "$4" = "$ID" ] || exit 2
    : > "$DIR/stopped" ;;
  rm)
    [ "$2" = --force ] && [ "$3" = "$ID" ] || exit 2
    echo remove >> "$DIR/removed"
    echo "Removal of container is already in progress" >&2
    exit 1 ;;
  *) exit 2 ;;
esac
`
	for _, mode := range []string{"slow", "stuck", "unavailable", "conflict", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			const session = "owned-worker"
			if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			t.Setenv("DIR", dir)
			t.Setenv("SESSION", session)
			t.Setenv("NAME", containerName(session))
			t.Setenv("ID", strings.Repeat("a", 64))
			t.Setenv("MODE", mode)
			r := New(dir)
			defer r.runtimeCancel()
			uploads := sessionUploadDirectory(dir, session)
			if err := os.MkdirAll(uploads, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := r.beginLaunch(session, "fingerprint", dir, "", dir); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if mode == "stuck" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
			}
			_, err := r.Stop(ctx, session)
			if mode == "slow" {
				if err != nil {
					t.Fatalf("asynchronous removal was not confirmed: %v", err)
				}
				if _, err := os.Stat(filepath.Join(dir, "stopped")); err != nil {
					t.Fatal("the running worker was not asked to stop")
				}
			} else {
				want := "CLEANUP_UNCONFIRMED"
				if mode == "conflict" {
					want = "WORKER_OWNERSHIP_ERROR"
				}
				if ownerErrorCode(err) != want {
					t.Fatalf("got %v, want %s", err, want)
				}
				if _, err := os.Stat(uploads); err != nil {
					t.Fatal("session files were removed without proof of cleanup")
				}
				if err := os.WriteFile(filepath.Join(dir, "gone"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Stop(t.Context(), session); err != nil {
					t.Fatalf("retry after confirmed removal failed: %v", err)
				}
			}
			if _, err := os.Stat(uploads); !os.IsNotExist(err) {
				t.Fatal("confirmed cleanup retained session files")
			}
			removed, err := os.ReadFile(filepath.Join(dir, "removed"))
			if mode == "conflict" || mode == "invalid" {
				if !os.IsNotExist(err) {
					t.Fatal("attempted to remove a different owner's container")
				}
			} else if err != nil || string(removed) != "remove\n" {
				t.Fatal("cleanup did not send exactly one removal request")
			}
		})
	}
}
