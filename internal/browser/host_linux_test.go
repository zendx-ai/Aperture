//go:build linux

package browser

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"aperture/internal/domain"
)

func withoutHostDisplay(t *testing.T) {
	t.Helper()
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
}

func TestLinuxServerWithoutDisplayNamesTheFix(t *testing.T) {
	withoutHostDisplay(t)
	t.Setenv("PATH", t.TempDir())
	in := domain.RuntimeLaunch{Display: domain.DisplayWindow, Profile: domain.Profile{Engine: domain.EngineChromeRegular}}
	_, err := openVirtualDisplay(t.Context(), in)
	coded, ok := err.(*Error)
	if !ok || coded.Code != "DISPLAY_UNAVAILABLE" || !strings.Contains(coded.Message, "headless") {
		t.Fatalf("missing Xvfb = %v", err)
	}
	in.Display = domain.DisplayHeadless
	if display, err := openVirtualDisplay(t.Context(), in); display != nil || err != nil {
		t.Fatalf("headless opened a display: %v %v", display, err)
	}
	t.Setenv("DISPLAY", ":0")
	in.Display = domain.DisplayWindow
	if display, err := openVirtualDisplay(t.Context(), in); display != nil || err != nil {
		t.Fatalf("a desktop host opened a virtual display: %v %v", display, err)
	}
}

func TestLinuxHeadlessKeepsWebGLAndPointer(t *testing.T) {
	for _, display := range []domain.DisplayMode{domain.DisplayHeadless, domain.DisplayWindow} {
		cfg, err := nativeLauncher(t.Context(), nativeProfilePolicy{Family: "regular", Executable: "/unused"}, domain.RuntimeLaunch{Display: display, DataDir: t.TempDir(), Profile: domain.Profile{Engine: domain.EngineChromeRegular}}, defaultDisplay(), "")
		if err != nil {
			t.Fatal(err)
		}
		args := cfg.FormatArgs()
		if !slices.Contains(args, "--enable-unsafe-swiftshader") {
			t.Errorf("%s has no WebGL without a GPU", display)
		}
		pointer := slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "--blink-settings=primaryPointerType=4") })
		if pointer != (display == domain.DisplayHeadless) {
			t.Errorf("%s pointer override = %v", display, pointer)
		}
		if slices.Contains(args, "--no-sandbox") {
			t.Errorf("%s disabled the sandbox", display)
		}
	}
}

func TestRealLinuxWindowUsesPrivateVirtualDisplay(t *testing.T) {
	requireNativeChrome(t)
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb unavailable")
	}
	withoutHostDisplay(t)
	t.Setenv("APERTURE_TEST_DISPLAY", "")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	profile := domain.Profile{Engine: domain.EngineChromeRegular, Viewport: domain.Viewport{Width: 1280, Height: 800}}
	r, info, err := startSession(t, t.TempDir(), ctx, "virtual", profile, func(in *domain.RuntimeLaunch) { in.Display = domain.DisplayWindow })
	if err != nil {
		t.Fatal(err)
	}
	geometry := info.Geometry
	if geometry == nil || !geometry.Verified || geometry.VirtualDisplay == nil || geometry.VirtualDisplay.Source != "xvfb" || geometry.Observed.InnerWidth != 1280 || geometry.Observed.InnerHeight != 800 {
		t.Fatalf("geometry = %+v", geometry)
	}
	if _, err := r.Show(ctx, "virtual"); err == nil || !strings.Contains(err.Error(), "virtual display") {
		t.Fatalf("Show offered an unreachable window: %v", err)
	}
	virtual := r.sessions["virtual"].virtual
	// Another local program without the cookie must not reach the window.
	intruder := exec.Command("xdpyinfo")
	intruder.Env = []string{"PATH=" + os.Getenv("PATH"), virtual.env[0], "XAUTHORITY=/dev/null"}
	if path, err := exec.LookPath("xdpyinfo"); err == nil && path != "" && intruder.Run() == nil {
		t.Error("the virtual display accepted a client without its cookie")
	}
	auth := strings.TrimPrefix(virtual.env[1], "XAUTHORITY=")
	if info, err := os.Stat(auth); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("display cookie is not private: %v", err)
	}
	pid := virtual.cmd.Process.Pid
	if _, err := r.Stop(ctx, "virtual"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Errorf("the virtual display outlived its session: %v", err)
	}
	if _, err := os.Stat(auth); !os.IsNotExist(err) {
		t.Error("the display cookie outlived its session")
	}
}
