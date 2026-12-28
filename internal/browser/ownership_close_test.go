package browser

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

func TestRuntimeCloseValidatesDurableOwnership(t *testing.T) {
	for _, kind := range []string{"clean", "owner", "incomplete", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			r := New(t.TempDir())
			const id = "close-proof"
			var path string
			switch kind {
			case "clean":
				if err := r.finishLaunch(id); err != nil {
					t.Fatal(err)
				}
			case "owner":
				path = filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".json")
				if err := privateJSON(path, map[string]string{"sessionId": id}); err != nil {
					t.Fatal(err)
				}
			case "incomplete":
				path = r.intentPath(id)
				if _, err := r.beginLaunch(id, "chromium", filepath.Join(r.dataDir, "profile"), "chrome", filepath.Join(r.dataDir, "uploads")); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				path = r.intentPath(id)
				if err := privateJSON(path, map[string]bool{"completed": true}); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(path)
			err := r.Close()
			if kind == "clean" {
				if err != nil {
					t.Fatalf("clean shutdown: %v", err)
				}
				return
			}
			var coded *Error
			if !errors.As(err, &coded) || coded.Code != "CLEANUP_UNCONFIRMED" {
				t.Errorf("%s shutdown reported clean: %v", kind, err)
			}
			after, readErr := os.ReadFile(path)
			if readErr != nil || string(after) != string(before) {
				t.Fatalf("unconfirmed shutdown erased recovery state: %v", readErr)
			}
		})
	}
}

func TestRuntimeCloseRejectsLiveOwnedProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process fixture")
	}
	for _, kind := range []string{"without-journal", "completed-journal", "neighbor"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			r := New(root)
			dir := filepath.Join(root, "profiles", "owned with spaces")
			if kind == "completed-journal" {
				dir = filepath.Join(t.TempDir(), "private profile")
				if _, err := r.beginLaunch("close-proof", "chromium", dir, "chrome", filepath.Join(root, "uploads")); err != nil {
					t.Fatal(err)
				}
				if err := r.finishLaunch("close-proof"); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "neighbor" {
				dir = filepath.Join(root+"-neighbor", "profile")
			}
			child := exec.Command("sh", "-c", "while :; do sleep 1; done", "--user-data-dir="+dir)
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
			err := r.Close()
			if kind == "neighbor" {
				if err != nil {
					t.Fatalf("another workspace blocked shutdown: %v", err)
				}
				return
			}
			var coded *Error
			if !errors.As(err, &coded) || coded.Code != "CLEANUP_UNCONFIRMED" {
				t.Fatalf("live profile process treated as clean: %v", err)
			}
		})
	}
}

func TestRuntimeCloseExitHelper(t *testing.T) {
	root := os.Getenv("APERTURE_CLOSE_TEST_ROOT")
	if root == "" {
		t.Skip("shutdown subprocess helper")
	}
	if err := New(root).Close(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestRuntimeCloseExitStatusRetainsUnconfirmedState(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, clean := range []bool{true, false} {
		root := t.TempDir()
		r := New(root)
		if _, err = r.beginLaunch("close-proof", "chromium", filepath.Join(root, "profile"), "chrome", filepath.Join(root, "uploads")); err != nil {
			t.Fatal(err)
		}
		if clean {
			if err = r.finishLaunch("close-proof"); err != nil {
				t.Fatal(err)
			}
		}
		r.runtimeCancel()
		child := exec.Command(bin, "-test.run=^TestRuntimeCloseExitHelper$")
		child.Env = append(os.Environ(), "APERTURE_CLOSE_TEST_ROOT="+root)
		err = child.Run()
		if (err == nil) != clean {
			t.Errorf("clean=%v exit result=%v", clean, err)
		}
		if _, err = os.Stat(r.intentPath("close-proof")); err != nil {
			t.Fatalf("shutdown discarded journal: %v", err)
		}
	}
}

func TestRuntimeCloseRetainsStateWhenProcessInspectionFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process inspection")
	}
	root := t.TempDir()
	r := New(root)
	if err := r.finishLaunch("close-proof"); err != nil {
		t.Fatal(err)
	}
	r.processInspector = func(context.Context) ([]processCommand, error) {
		return nil, errors.New("inspection unavailable")
	}
	var coded *Error
	if err := r.Close(); !errors.As(err, &coded) || coded.Code != "CLEANUP_UNCONFIRMED" {
		t.Fatalf("failed inspection treated as clean: %v", err)
	}
	if _, err := os.Stat(r.intentPath("close-proof")); err != nil {
		t.Fatal(err)
	}
}

// Both the initial inspection and its follow-up can return an old snapshot.
// The follow-up starts inside the grace period but finishes after it.
func TestRuntimeConfirmsExitAfterSlowInspections(t *testing.T) {
	for _, scope := range []string{"workspace", "profile"} {
		t.Run(scope, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(root, "profile")
			command := "browser --user-data-dir=" + profile
			if runtime.GOOS == "windows" {
				command = `browser "--user-data-dir=` + profile + `"`
			}
			r := New(root)
			defer r.runtimeCancel()
			calls := 0
			r.processInspector = func(ctx context.Context) ([]processCommand, error) {
				calls++
				if calls <= 2 {
					time.Sleep(2500 * time.Millisecond)
					return []processCommand{{pid: 42, command: command}}, nil
				}
				return nil, nil
			}
			synctest.Test(t, func(t *testing.T) {
				var err error
				if scope == "profile" {
					err = r.ConfirmProfileProcessesAbsent(t.Context(), profile)
				} else {
					err = r.confirmProfileProcessesAbsent(nil)
				}
				if err != nil || calls != 3 {
					t.Fatalf("failed to recheck after slow inspection (%d calls): %v", calls, err)
				}
			})
		})
	}
}
