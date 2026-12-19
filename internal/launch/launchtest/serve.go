package launchtest

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func ServeCleanupExitStatus(t *testing.T, main func()) {
	t.Helper()
	if os.Getenv("APERTURE_TEST_SERVE_CHILD") == "1" {
		os.Args = []string{"aperture", "serve"}
		if override := os.Getenv("APERTURE_TEST_SERVE_OVERRIDE"); override != "" {
			os.Args = append(os.Args, "--data-dir", override, "--port", "0")
		}
		main()
		return
	}
	testName := t.Name()
	for _, scenario := range []string{"clean", "flags", "shutdown_failure", "startup_failure"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			port := 0
			if scenario == "startup_failure" || scenario == "flags" {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				port = listener.Addr().(*net.TCPAddr).Port
			}
			owner := filepath.Join(dir, "runtime-owners", "retained.json")
			leaveOwnership := func() {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(owner), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(owner, []byte(`{"unconfirmed":true}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "startup_failure" {
				leaveOwnership()
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+regexp.QuoteMeta(testName)+"$")
			command.Env = append(os.Environ(), "APERTURE_TEST_SERVE_CHILD=1", "APERTURE_DATA_DIR="+dir, "APERTURE_PORT="+strconv.Itoa(port))
			override := filepath.Join(t.TempDir(), "explicit")
			if scenario == "flags" {
				command.Env = append(command.Env, "APERTURE_TEST_SERVE_OVERRIDE="+override)
			}
			var stderr bytes.Buffer
			command.Stderr = &stderr
			stdout, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if command.ProcessState == nil {
					_ = command.Process.Kill()
					_ = command.Wait()
				}
			})
			if scenario != "startup_failure" {
				ready := make(chan bool, 1)
				go func() {
					scanner := bufio.NewScanner(stdout)
					for scanner.Scan() {
						if strings.HasPrefix(scanner.Text(), "Open Aperture:") {
							ready <- true
							return
						}
					}
					ready <- false
				}()
				select {
				case ok := <-ready:
					if !ok {
						t.Fatal("serve exited before startup")
					}
				case <-ctx.Done():
					t.Fatal("serve did not start:", ctx.Err())
				}
				if scenario == "shutdown_failure" {
					leaveOwnership()
				}
				if err := command.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
			}
			err = command.Wait()
			if scenario == "flags" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(override, "workspace.sqlite")); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dir, "workspace.sqlite")); !os.IsNotExist(err) {
					t.Fatal("opened default workspace despite --data-dir")
				}
				return
			}
			if scenario == "clean" {
				if err != nil {
					t.Fatalf("clean shutdown: %v %s", err, stderr.String())
				}
				return
			}
			if err == nil || !strings.Contains(stderr.String(), "Native ownership records remain") {
				t.Fatalf("cleanup error did not reach process exit: %v %s", err, stderr.String())
			}
			if scenario == "startup_failure" && !strings.Contains(stderr.String(), "address already in use") {
				t.Fatalf("startup error was lost: %s", stderr.String())
			}
			if _, err := os.Stat(owner); err != nil {
				t.Fatal("failed cleanup discarded retained ownership:", err)
			}
		})
	}
}
