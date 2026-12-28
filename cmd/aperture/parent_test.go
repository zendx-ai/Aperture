package main

import (
	"bufio"
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsDesktopControllerStopsWithParent(t *testing.T) {
	if os.Getenv("APERTURE_TEST_PARENT_PIPE") == "1" {
		os.Args = []string{"aperture", "serve", "--exit-on-stdin-close", "--port", "0"}
		main()
		return
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	data := filepath.Join(t.TempDir(), "Aperture preview – 桌面", "workspace")
	// Reopening the same workspace also proves that closing the pipe released the lock.
	for range 2 {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsDesktopControllerStopsWithParent$")
		cmd.Env = append(os.Environ(), "APERTURE_DATA_DIR="+data, "APERTURE_TEST_PARENT_PIPE=1", "APERTURE_UI_SECRET=")
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var errs bytes.Buffer
		cmd.Stderr = &errs
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		rd := bufio.NewReader(out)
		line, readErr := rd.ReadString('\n')
		if err := in.Close(); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			if strings.Contains(errs.String(), "flag provided but not defined") {
				t.Fatalf("missing parent pipe option: %s", err)
			}
			t.Fatalf("controller did not exit cleanly: %v", err)
		}
		u, err := url.Parse(strings.TrimSpace(strings.TrimPrefix(line, "Open Aperture: ")))
		if readErr != nil || err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || !strings.HasPrefix(u.Fragment, "bootstrap=") {
			t.Fatal("missing loopback launch URL on private pipe")
		}
	}
}
