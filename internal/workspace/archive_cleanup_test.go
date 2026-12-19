package workspace_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type archiveCleanupBrowser struct {
	*cookieIdentityFakeBrowser
	launchFailure  bool
	stopFailure    bool
	processPresent bool
	entered        chan struct{}
	resume         chan struct{}
}

func (b *archiveCleanupBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	info, err := b.cookieIdentityFakeBrowser.Launch(ctx, in)
	if b.entered != nil {
		close(b.entered)
		<-b.resume
	}
	if b.launchFailure {
		return info, errors.New("partial browser launch")
	}
	return info, err
}
func (b *archiveCleanupBrowser) Stop(ctx context.Context, sid string) ([]domain.RuntimeArtifact, error) {
	if b.stopFailure {
		return nil, errors.New("browser stop failed")
	}
	return b.cookieIdentityFakeBrowser.Stop(ctx, sid)
}
func (b *archiveCleanupBrowser) ConfirmProfileProcessesAbsent(context.Context, string) error {
	if b.processPresent {
		return errors.New("profile process remains")
	}
	return nil
}

func portableCleanupFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	b := newCookieFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portable cleanup source"})}, human).Data.Profile
	profileDir := filepath.Join(dir, "profiles", p.ID)
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "History"), []byte("retained browser data"), 0600); err != nil {
		t.Fatal(err)
	}
	// The import maintenance browser exits before a user opens the profile.
	// Only a persistent cookie is expected to survive that browser restart.
	expires := float64(time.Now().Add(24 * time.Hour).Unix())
	b.cookiesByDir[profileDir] = []domain.Cookie{{Name: "session", Value: "fixture", Domain: "fixture.test", Path: "/", Expires: &expires}}
	writer, err := w.PrepareArchiveWriter(context.Background(), p.ID, "cleanup-passphrase", false, human)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "portable.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArchiveImportCleanupSurvivesLaunchAndShutdownFailure(t *testing.T) {
	archive := portableCleanupFixture(t)
	for _, launchFailure := range []bool{false, true} {
		name := "shutdown"
		if launchFailure {
			name = "partial launch"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			b := &archiveCleanupBrowser{cookieIdentityFakeBrowser: newCookieFake(), launchFailure: launchFailure, stopFailure: true, processPresent: true}
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
			if _, _, err := w.ImportArchiveFile(context.Background(), archive, "cleanup-passphrase", adminPrincipal); code(err) != "browser_stop_failed" {
				t.Fatalf("cleanup error = %v", err)
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Profiles) != 0 || len(state.Proxies) != 0 || len(state.Sessions) != 1 || !state.Sessions[0].CleanupPending {
				t.Fatalf("unpublished import lost cleanup reservation: %+v", state)
			}
			pendingDir := filepath.Join(dir, "profiles", state.Sessions[0].ProfileID)
			if _, err := os.Stat(filepath.Join(pendingDir, "History")); err != nil {
				t.Fatalf("live browser directory removed: %v", err)
			}
			p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "capacity probe"})}, human).Data.Profile
			if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID}, human); code(err) != "capacity_exceeded" {
				t.Fatalf("cleanup must consume slot: %v", err)
			}
			_ = w.Close()
			blocked := &archiveCleanupBrowser{cookieIdentityFakeBrowser: newCookieFake(), processPresent: true}
			w, err = workspace.New(dir, blocked)
			if err != nil {
				t.Fatal(err)
			}
			state, _ = w.State(context.Background())
			if len(state.Sessions) != 1 || !state.Sessions[0].CleanupPending {
				t.Fatal("successful Stop hid surviving profile process at startup")
			}
			if _, err := os.Stat(pendingDir); err != nil {
				t.Fatal(err)
			}
			_ = w.Close()
			clean := &archiveCleanupBrowser{cookieIdentityFakeBrowser: newCookieFake()}
			w, err = workspace.New(dir, clean)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			if _, err := os.Stat(pendingDir); !os.IsNotExist(err) {
				t.Fatalf("startup did not remove abandoned import: %v", err)
			}
			state, _ = w.State(context.Background())
			if len(state.Sessions) != 0 {
				t.Fatal("startup did not remove confirmed-clean import reservation")
			}
			if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID}, human); err != nil {
				t.Fatalf("recovered capacity unavailable: %v", err)
			}
		})
	}
}

func TestArchiveImportReservesCapacityBeforeBrowserLaunchCompletes(t *testing.T) {
	archive := portableCleanupFixture(t)
	b := &archiveCleanupBrowser{cookieIdentityFakeBrowser: newCookieFake(), entered: make(chan struct{}), resume: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "ordinary start"})}, human).Data.Profile
	done := make(chan error, 1)
	go func() {
		_, _, err := w.ImportArchiveFile(context.Background(), archive, "cleanup-passphrase", adminPrincipal)
		done <- err
	}()
	select {
	case <-b.entered:
	case err := <-done:
		t.Fatalf("import exited before launch: %v", err)
	case <-time.After(15 * time.Second):
		close(b.resume)
		t.Fatal("import did not launch")
	}
	_, startErr := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	close(b.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if code(startErr) != "capacity_exceeded" {
		t.Fatalf("ordinary launch oversubscribed maintenance slot: %v", startErr)
	}
}

// Exit exactly between the workspace publishing a maintenance reservation and
// the runtime opening a browser. The fresh process must have durable proof
// that nothing was spawned and must release that slot.
type interruptedArchiveLaunch struct{ *browser.Runtime }

func (b interruptedArchiveLaunch) Launch(_ context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	if in.Purpose == domain.LaunchMaintenance {
		os.Exit(42)
	}
	return domain.RuntimeSessionInfo{}, errors.New("unexpected launch")
}

func TestArchiveRecoveryBeforeRuntimeLaunch(t *testing.T) {
	if path := os.Getenv("APERTURE_ARCHIVE_CRASH_FIXTURE"); path != "" {
		dir := os.Getenv("APERTURE_ARCHIVE_CRASH_DIR")
		if dir == "" {
			t.Fatal("missing temporary workspace")
		}
		w, err := workspace.New(dir, interruptedArchiveLaunch{browser.New(dir)})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		_, _, err = w.ImportArchiveFile(t.Context(), path, "cleanup-passphrase", adminPrincipal)
		t.Fatalf("launch was not reached: %v", err)
	}
	archive := portableCleanupFixture(t)
	dir := t.TempDir()
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestArchiveRecoveryBeforeRuntimeLaunch$")
	child.Env = append(os.Environ(), "APERTURE_ARCHIVE_CRASH_FIXTURE="+archive, "APERTURE_ARCHIVE_CRASH_DIR="+dir)
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("unexpected child status: %v %s", err, output)
	}
	w, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 0 || len(state.Profiles) != 0 {
		t.Fatal("abandoned import kept a slot or published a profile")
	}
	dirs, err := os.ReadDir(filepath.Join(dir, "profiles"))
	if err != nil || len(dirs) > 0 {
		t.Fatalf("abandoned data survived: %v, %d directories", err, len(dirs))
	}
}

func TestArchiveImportWithPortableCookiesInNativeChrome(t *testing.T) {
	if os.Getenv("APERTURE_TEST_DISPATCH_CLASSIFICATION") != "1" {
		t.Skip("requires native Chrome integration")
	}
	archive := portableCleanupFixture(t)
	dir := t.TempDir()
	w, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}()
	profile, _, err := w.ImportArchiveFile(t.Context(), archive, "cleanup-passphrase", adminPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	res := run(t, w, domain.Command{Type: "cookie.export", ProfileID: profile.ID, Format: "json"}, human)
	if res.Data.CookieExport == nil || res.Data.CookieExport.Count != 1 {
		t.Fatal("import did not retain the portable cookie")
	}
}
