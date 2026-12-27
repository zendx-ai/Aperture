package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

func TestFailedSetupClosesOwnedBrowserDuringInspectionOutage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native process ownership is Unix-only")
	}
	requireNativeChrome(t)
	for _, stage := range []string{"prepare", "engine-policy"} {
		t.Run(stage, func(t *testing.T) { checkFailedSetupExit(t, stage) })
	}
}

func checkFailedSetupExit(t *testing.T, stage string) {
	t.Helper()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r := New(root)
	id := uuid.NewString()
	ps, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	// The initial ownership check succeeds. Once the file exists, simulate
	// macOS returning no process information for the next cleanup check.
	const shim = `#!/bin/sh
if [ "$1" = "-ww" ] && [ "$2" = "-p" ] && [ -f "$TEST_APERTURE_OWNER" ]; then
  printf '%s' "$3" > "$TEST_APERTURE_CHECKED_PID"
  exit 1
fi
if [ "$1" = "-ww" ] && [ "$2" = "-p" ] && [ -n "$TEST_APERTURE_POLICY" ]; then
  if [ -f "$TEST_APERTURE_POLICY" ]; then
    mv "$TEST_APERTURE_POLICY" "$TEST_APERTURE_POLICY.old" || exit 2
  fi
  mkdir "$TEST_APERTURE_POLICY" || exit 2
fi
exec "$TEST_APERTURE_PS" "$@"
`
	if err = os.WriteFile(filepath.Join(bin, "ps"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	checked := filepath.Join(root, "checked.pid")
	t.Setenv("TEST_APERTURE_OWNER", filepath.Join(r.ownerDir, sha256Hex([]byte(id))+".json"))
	t.Setenv("TEST_APERTURE_CHECKED_PID", checked)
	t.Setenv("TEST_APERTURE_PS", ps)
	original := os.Getenv("PATH")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+original)
	defer func() {
		t.Setenv("PATH", original)
		if _, err := r.Stop(context.Background(), id); err != nil {
			t.Errorf("retry cleanup: %v", err)
		}
		if err := r.Close(); err != nil {
			t.Errorf("runtime cleanup: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	in := sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: "about:blank"})
	expected := "placeholder"
	t.Setenv("TEST_APERTURE_POLICY", "")
	if stage == "engine-policy" {
		// Make only the temporary profile's post-launch version write fail.
		t.Setenv("TEST_APERTURE_POLICY", enginePolicyPath(in.DataDir))
		expected = "version could not be recorded"
	} else {
		in.Profile.PageLoading = &domain.PageLoading{Images: "invalid"}
	}
	if _, err = r.Launch(ctx, in); err == nil || !strings.Contains(err.Error(), expected) {
		t.Fatalf("expected %s setup rejection, got %v", stage, err)
	}
	data, err := os.ReadFile(checked)
	if err != nil {
		t.Fatalf("did not exercise interrupted ownership inspection: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil || pid <= 1 {
		t.Fatal("missing test browser process")
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		live, err := processExists(pid)
		if err != nil {
			t.Fatal(err)
		}
		if !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the connected browser remained live after startup failed")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestNativeLaunchRetainsOwnershipWithSlowProcessInspection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native process ownership is Unix-only")
	}
	requireNativeChrome(t)
	realPS, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	shim := filepath.Join(root, "bin")
	if err := os.MkdirAll(shim, 0700); err != nil {
		t.Fatal(err)
	}
	quotedPS := "'" + strings.ReplaceAll(realPS, "'", "'\\''") + "'"
	if err := os.WriteFile(filepath.Join(shim, "ps"), []byte("#!/bin/sh\nsleep 1.1\nexec "+quotedPS+" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	profile := filepath.Join(root, "profile with spaces")
	_, err = r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "instant", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
	if err != nil {
		t.Fatal(err)
	}
	ownerPath := filepath.Join(root, "runtime-owners", sha256Hex([]byte(id))+".json")
	var owner struct {
		PID     int    `json:"pid"`
		Started string `json:"started"`
		Clock   string `json:"clock"`
	}
	bytes, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes, &owner); err != nil {
		t.Fatal(err)
	}
	ps := exec.Command(realPS, "-p", strconv.Itoa(owner.PID), "-o", "lstart=")
	ps.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC")
	started, err := ps.Output()
	if err != nil {
		t.Fatal(err)
	}
	if owner.Clock != ownerClock || owner.Started != strings.TrimSpace(string(started)) {
		t.Fatalf("owner record does not use the ps lstart format under its clock: %q %q != %q", owner.Clock, owner.Started, strings.TrimSpace(string(started)))
	}
	if _, err = r.Stop(ctx, id); err != nil {
		t.Fatalf("recorded identity could not authorize cleanup: %v", err)
	}
}

func TestNativeLaunchKeepsBrowserSecurityDefaults(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process command evidence requires Unix")
	}
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: "about:blank"}))
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	_, command, err := processIdentity(s.launcher.PID(), ownerClock)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"--no-sandbox", "--disable-site-isolation-trials", "site-per-process,", "--disable-client-side-phishing-detection", "--disable-ipc-flooding-protection", "NetworkServiceInProcess", "--use-mock-keychain", "--disable-component-update", "--disable-background-networking"} {
		if strings.Contains(command, forbidden) {
			t.Errorf("launched browser weakens security with %s", forbidden)
		}
	}
	if !strings.Contains(command, "--user-data-dir="+filepath.Join(root, "profile")) {
		t.Fatal("browser did not use the private profile")
	}
}

func TestRestartCleansNativeLaunchBeforeOwnerPublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process ownership")
	}
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: "about:blank"}))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.get(id)
	pid := s.launcher.PID()
	// Simulate loss of the final owner publication while retaining the durable
	// pre-spawn journal. Recovery must establish the native process's identity.
	if err = os.Remove(filepath.Join(root, "runtime-owners", sha256Hex([]byte(id))+".json")); err != nil {
		t.Fatal(err)
	}
	restarted := New(root)
	defer restarted.Close()
	if _, err = restarted.Stop(ctx, id); err != nil {
		t.Fatalf("restart could not reconcile native intent: %v", err)
	}
	if exists, err := processExists(pid); err != nil || exists {
		t.Fatalf("cleanup claimed success with browser still alive: exists=%v err=%v", exists, err)
	}
}

func TestLegacyProfileRequiresExplicitEnginePolicy(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profile")
	if err := os.MkdirAll(filepath.Join(profile, "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"legacy":"preserve"}`)
	if err := os.WriteFile(filepath.Join(profile, "Local State"), old, 0600); err != nil {
		t.Fatal(err)
	}
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := r.Launch(ctx, sessionLaunch(root, uuid.NewString(), domain.Profile{Engine: "chromium", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
	if err == nil {
		t.Fatal("legacy profile silently changed engine/keychain policy")
	}
	got, readErr := os.ReadFile(filepath.Join(profile, "Local State"))
	if readErr != nil || string(got) != string(old) {
		t.Fatal("legacy state changed before explicit recovery")
	}
}

func TestNativeCrossSiteFramesRemainIsolated(t *testing.T) {
	var source string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if req.URL.Path == "/frame" {
			_, _ = w.Write([]byte(`<p>cross-site frame</p>`))
			return
		}
		_, _ = w.Write([]byte(`<iframe src="` + strings.Replace(source, "127.0.0.1", "localhost", 1) + `/frame"></iframe>`))
	}))
	defer server.Close()
	source = server.URL
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: server.URL}))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.get(id)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		targets, err := (proto.TargetGetTargets{}).Call(s.browser.Context(ctx))
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range targets.TargetInfos {
			if string(target.Type) == "iframe" && strings.Contains(target.URL, "localhost:") {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("cross-site iframe did not become a separate renderer target")
}

func TestExplicitLegacyKeychainRecoveryPreservesCookie(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS keychain behavior")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if req.URL.Path == "/set" {
			http.SetCookie(w, &http.Cookie{Name: "aperture_fixture", Value: "legacy-exact-value", Path: "/", MaxAge: 3600})
		}
		_, _ = w.Write([]byte(`<p id="cookie">` + req.Header.Get("Cookie") + `</p>`))
	}))
	defer server.Close()
	root := t.TempDir()
	profile := filepath.Join(root, "profile")
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	policy := domain.ProfileEnginePolicy{Family: "regular", Keychain: "legacy-mock", Acknowledged: true}
	if err := r.ConfigureProfileEngine(ctx, profile, policy); err != nil {
		t.Fatal(err)
	}
	// Workspace profiles always carry a viewport; without one the relaunched
	// headless window lays out at 0x0 and observation finds no visible text.
	launch := func(path string) string {
		t.Helper()
		id := uuid.NewString()
		_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: server.URL + path}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := launch("/set")
	if _, err := r.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Recovery changes only acknowledged metadata. The actual legacy keychain
	// mode is retained; original cookie files are not rewritten by this step.
	if err := os.Remove(enginePolicyPath(profile)); err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureProfileEngine(ctx, profile, policy); err != nil {
		t.Fatal(err)
	}
	id = launch("/read")
	observed, err := r.Observe(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(observed.Text, "aperture_fixture=legacy-exact-value") {
		t.Fatalf("explicit legacy recovery lost persisted cookie: %q", observed.Text)
	}
}

func TestCrashBeforeNativeOwnerPublicationHelper(t *testing.T) {
	root := os.Getenv("APERTURE_CRASH_TEST_ROOT")
	if root == "" {
		t.Skip("subprocess helper")
	}
	r := New(root)
	_, err := r.Launch(context.Background(), sessionLaunch(root, "crash-before-owner", domain.Profile{Engine: "chromium", StartURL: "about:blank"}))
	if err != nil {
		t.Fatal(err)
	}
	t.Fatal("parent did not kill the controller at the ownership boundary")
}

func TestControllerCrashBeforeNativeOwnerPublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix crash boundary")
	}
	root := t.TempDir()
	shim := filepath.Join(root, "bin")
	if err := os.MkdirAll(shim, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "inspector-pid")
	if err := os.WriteFile(filepath.Join(shim, "ps"), []byte("#!/bin/sh\nprintf '%s' \"$$\" > \"$APERTURE_CRASH_PS_MARKER\"\nexec /bin/sleep 90\n"), 0700); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(bin, "-test.run=^TestCrashBeforeNativeOwnerPublicationHelper$", "-test.timeout=2m")
	child.Env = append(os.Environ(), "APERTURE_CRASH_TEST_ROOT="+root, "APERTURE_CRASH_PS_MARKER="+marker, "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	recovered := New(root)
	defer recovered.Close()
	t.Cleanup(func() { _ = child.Process.Kill(); _, _ = recovered.Stop(context.Background(), "crash-before-owner") })
	deadline := time.Now().Add(30 * time.Second)
	var inspectorPID int
	for time.Now().Before(deadline) {
		if b, e := os.ReadFile(marker); e == nil {
			inspectorPID, _ = strconv.Atoi(string(b))
			if inspectorPID > 1 {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if inspectorPID <= 1 {
		t.Fatal("controller did not reach delayed ownership inspection")
	}
	t.Cleanup(func() {
		if p, e := os.FindProcess(inspectorPID); e == nil {
			_ = p.Kill()
		}
	})
	if _, err = os.Stat(filepath.Join(root, "runtime-owners", sha256Hex([]byte("crash-before-owner"))+".json")); !os.IsNotExist(err) {
		t.Fatal("owner already existed before the simulated crash")
	}
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if p, e := os.FindProcess(inspectorPID); e == nil {
		_ = p.Kill()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err = recovered.Stop(ctx, "crash-before-owner"); err != nil {
		t.Fatalf("crashed controller's browser was not recovered: %v", err)
	}
	// Repeated restart must retain acknowledged cleanup instead of guessing
	// native absence from a nonexistent Docker container.
	again := New(root)
	defer again.Close()
	if _, err = again.Stop(ctx, "crash-before-owner"); err != nil {
		t.Fatal(err)
	}
}

func TestEnginePolicyRejectsDowngradeAndMissingPinnedBinary(t *testing.T) {
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	profile := filepath.Join(root, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "Last Version"), []byte("999.0.0.0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureProfileEngine(ctx, profile, domain.ProfileEnginePolicy{Family: "regular", Keychain: "system", Acknowledged: true}); err == nil {
		t.Fatal("older browser was approved for newer profile state")
	}
	if _, err := os.Stat(enginePolicyPath(profile)); !os.IsNotExist(err) {
		t.Fatal("rejected downgrade changed saved policy")
	}
	data := []byte(`{"schema":1,"executable":"/missing-aperture-pinned-engine","family":"regular","keychainMode":"system"}`)
	if err := os.WriteFile(enginePolicyPath(profile), data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := r.Launch(ctx, sessionLaunch(root, uuid.NewString(), domain.Profile{Engine: "chromium", StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
	if err == nil {
		t.Fatal("missing selected browser silently fell back")
	}
	after, err := os.ReadFile(enginePolicyPath(profile))
	if err != nil || string(after) != string(data) {
		t.Fatal("failed recovery altered saved engine policy")
	}
}

func TestStopRequiresCleanupProofWhenOwnerMetadataDisappears(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process suspension")
	}
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: "about:blank"}))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.get(id)
	pid := s.launcher.PID()
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = continueTestProcess(process); _ = process.Kill() })
	if err = os.Remove(filepath.Join(root, "runtime-owners", sha256Hex([]byte(id))+".json")); err != nil {
		t.Fatal(err)
	}
	// Make the actual CDP browser unable to acknowledge Close. Losing its
	// owner file must not turn that failure into claimed process termination.
	if err = suspendTestProcess(process); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Stop(ctx, id); err != nil {
		t.Fatalf("durable launch intent could not recover missing owner metadata: %v", err)
	}
	if exists, err := processExists(pid); err != nil || exists {
		t.Fatalf("stop claimed success with suspended browser alive: exists=%v err=%v", exists, err)
	}
}

func TestNativeOrphanCleanupDoesNotRequireDockerAndRetainsUninspectedOwner(t *testing.T) {
	requireNativeChrome(t)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	id := uuid.NewString()
	_, e := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: "about:blank"}))
	if e != nil {
		t.Fatal(e)
	}
	owner := filepath.Join(root, "runtime-owners", sha256Hex([]byte(id))+".json")
	if _, e = os.Stat(owner); e != nil {
		t.Fatal(e)
	}
	shim := t.TempDir()
	marker := filepath.Join(shim, "docker-called")
	t.Setenv("APERTURE_DOCKER_MARKER", marker)
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if e = os.WriteFile(filepath.Join(shim, "docker"), []byte("#!/bin/sh\nprintf called >> \"$APERTURE_DOCKER_MARKER\"\nexit 42\n"), 0700); e != nil {
		t.Fatal(e)
	}
	psShim := filepath.Join(shim, "ps")
	if e = os.WriteFile(psShim, []byte("#!/bin/sh\nexit 1\n"), 0700); e != nil {
		t.Fatal(e)
	}
	restarted := New(root)
	if _, e = restarted.Stop(ctx, id); e == nil {
		t.Fatal("live native owner was discarded after failed process inspection")
	}
	if _, e = os.Stat(owner); e != nil {
		t.Fatalf("native owner record was lost: %v", e)
	}
	if e = os.Remove(psShim); e != nil {
		t.Fatal(e)
	}
	if _, e = restarted.Stop(ctx, id); e != nil {
		var record struct {
			PID int `json:"pid"`
		}
		b, _ := os.ReadFile(owner)
		_ = json.Unmarshal(b, &record)
		started, command, inspectErr := processIdentity(record.PID, ownerClock)
		exists, signalErr := processExists(record.PID)
		t.Fatalf("%v; pid=%d started=%q command=%q inspect=%v exists=%v signal=%v", e, record.PID, started, command, inspectErr, exists, signalErr)
	}
	if _, e = os.Stat(owner); !os.IsNotExist(e) {
		t.Fatalf("native owner record remained after confirmed cleanup: %v", e)
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("Docker was invoked for native orphan cleanup")
	}
}

func TestNativePrelaunchFailureStopsWithoutDocker(t *testing.T) {
	root := t.TempDir()
	shim := t.TempDir()
	marker := filepath.Join(shim, "docker-called")
	t.Setenv("APERTURE_DOCKER_MARKER", marker)
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if e := os.WriteFile(filepath.Join(shim, "docker"), []byte("#!/bin/sh\nprintf called >> \"$APERTURE_DOCKER_MARKER\"\nexit 42\n"), 0700); e != nil {
		t.Fatal(e)
	}
	r := New(root)
	defer r.Close()
	id := uuid.NewString()
	_, e := r.Launch(context.Background(), sessionLaunch(root, id, domain.Profile{Engine: "chromium"}, func(in *domain.RuntimeLaunch) {
		in.Proxy = &domain.RuntimeProxy{Server: "ftp://invalid.example"}
		in.Display = domain.DisplayWindow
	}))
	var coded *Error
	if !errors.As(e, &coded) || coded.Code != "PROXY_ERROR" {
		t.Fatalf("expected prelaunch proxy validation: %v", e)
	}
	if _, e = r.Stop(context.Background(), id); e != nil {
		t.Fatalf("native prelaunch cleanup required Docker: %v", e)
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("native prelaunch cleanup invoked Docker")
	}
}
