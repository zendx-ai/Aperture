package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
	"golang.org/x/sys/windows"
)

func TestWindowsFailedStartupKeepsCleanupUntilProfileIsFree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Early startup failure")
	if err := privatefs.EnsureDir(root); err != nil {
		t.Fatal(err)
	}
	prepareTestDirectories(t, root)
	r := testRuntime(t, root)
	in := sessionLaunch(root, "rejected-launch", domain.Profile{Engine: "chromium", StartURL: "about:blank"})
	in.Profile.PageLoading = &domain.PageLoading{Images: "invalid"}
	// Reject preparation after a real launch, then withhold proof of profile exit.
	r.processInspector = func(context.Context) ([]processCommand, error) {
		return nil, errors.New("inspection unavailable")
	}
	if _, err := r.Launch(t.Context(), in); err == nil || !strings.Contains(err.Error(), "placeholder") {
		t.Fatalf("expected invalid page loading at preparation, got %v", err)
	}
	if _, err := r.get(in.SessionID); err == nil {
		t.Fatal("failed session was exposed for ordinary commands")
	}
	if _, err := r.Stop(t.Context(), in.SessionID); err == nil {
		t.Fatal("released a profile while inspection was unavailable")
	}
	r.processInspector = nil
	if _, err := r.Stop(t.Context(), in.SessionID); err != nil {
		t.Fatalf("could not confirm the closed browser on retry: %v", err)
	}
	if err := r.ConfirmProfileProcessesAbsent(t.Context(), in.DataDir); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsVersionResourceDoesNotRequireAnExecutableProcess(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	// A DLL has a version resource but cannot be started as a process.
	dll, err := os.ReadFile(filepath.Join(system, "kernel32.dll"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "versioned fixture.exe")
	if err = os.WriteFile(path, dll, 0600); err != nil {
		t.Fatal(err)
	}
	version, err := browserVersionOutput(t.Context(), path, time.Second)
	if err != nil || browserVersionPattern.FindString(version) != version || version == "" {
		t.Fatalf("read version resource: %q, %v", version, err)
	}
	if err = checkBrowserDowngrade(t.Context(), path, version); err != nil {
		t.Fatalf("same version: %v", err)
	}
	var coded *Error
	if err = checkBrowserDowngrade(t.Context(), path, "65536.0.0.0"); !errors.As(err, &coded) || coded.Code != "ENGINE_DOWNGRADE_BLOCKED" {
		t.Fatalf("downgrade result: %v", err)
	}
	if err = os.WriteFile(path, []byte("missing version resource"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = checkBrowserDowngrade(t.Context(), path, version); !errors.As(err, &coded) || coded.Code != "ENGINE_VERSION_UNAVAILABLE" {
		t.Fatalf("invalid resource result: %v", err)
	}
}

func TestWindowsProfileExitScopeUsesWholeArguments(t *testing.T) {
	const root = `C:\Private Workspace`
	const profile = root + `\profiles\First Profile`
	const browser = `C:\Program Files\Google\Chrome\Application\chrome.exe`
	const flag = "--user-data-dir="
	const outside = `D:\Other Workspace\saved profile`
	for _, tc := range []struct {
		name      string
		args      []string
		exact     bool
		workspace bool
	}{
		{"owned profile", []string{flag + strings.ToLower(profile), "--no-first-run"}, true, true},
		{"neighbor profile", []string{flag + profile + " copy"}, false, true},
		{"neighbor workspace", []string{flag + root + ` copy\profiles\First Profile`}, false, false},
		{"recorded outside profile", []string{flag + outside}, false, true},
		{"embedded switch", []string{"--app= " + flag + profile + " "}, false, false},
		{"positional argument", []string{"--", flag + profile}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := windows.ComposeCommandLine(append([]string{browser}, tc.args...))
			if got := hasProfileArgument(command, profile); got != tc.exact {
				t.Errorf("exact profile match = %t, want %t", got, tc.exact)
			}
			if got := hasWorkspaceProfileArgument(command, root, map[string]bool{outside: true}); got != tc.workspace {
				t.Errorf("workspace match = %t, want %t", got, tc.workspace)
			}
		})
	}
}

func TestWindowsWaitForProcessExitRequiresEvidence(t *testing.T) {
	check, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := waitForWindowsProcessExit(check, os.Getpid()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("live process result: %v", err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "exit", "0")
	if err = child.Run(); err != nil {
		t.Fatal(err)
	}
	check, cancel = context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err = waitForWindowsProcessExit(check, child.Process.Pid); err != nil {
		t.Fatalf("exited process result: %v", err)
	}
}

func TestWindowsPublishDownloadMovesVerifiedFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Private Workspace")
	in := domain.RuntimeLaunch{SessionID: "session", ArtifactDir: filepath.Join(root, "artifacts")}
	if err := privatefs.EnsureDir(in.ArtifactDir); err != nil {
		t.Fatal(err)
	}
	if err := prepareDownloadDirectory(downloadDirectory(in)); err != nil {
		t.Fatal(err)
	}
	d := &trackedDownload{Download: domain.Download{ID: "download"}, session: &running{input: in}}
	source := filepath.Join(downloadDirectory(in), d.ID)
	content := []byte("local synthetic download")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Stat()
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = publishDownload(d, 1024); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(in.ArtifactDir, d.ID)
	after, err := os.Lstat(artifact)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("published file identity changed: %v", err)
	}
	if err = privatefs.CheckFile(artifact, false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(source); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still present: %v", err)
	}
	digest := sha256.Sum256(content)
	if d.Status != "completed" || d.ArtifactID != d.ID || d.Bytes != int64(len(content)) || d.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("wrong download receipt: %+v", d.Download)
	}
}
