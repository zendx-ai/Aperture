//go:build linux

package browser

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/launcher"
)

// smallSharedMemory is the /dev/shm size below which renderers can crash.
// Containers often provide only 64 MiB.
const smallSharedMemory = 512 << 20

func hostLaunchReady() error {
	if os.Geteuid() == 0 {
		return failureStage("SANDBOX_UNAVAILABLE", "Chrome cannot use its sandbox as root. Run Aperture as an ordinary user, or run sudo ./aperture service install to create one.", "prepare")
	}
	return nil
}

// applyHostSwitches fills gaps that a Linux server has compared with a desktop.
// Neither switch replaces a real GPU or changes the reported engine.
func applyHostSwitches(l *launcher.Launcher, display domain.DisplayMode) {
	// Chrome no longer falls back to software WebGL on its own. Without a
	// usable GPU, pages would get no WebGL context at all.
	l.Set("enable-unsafe-swiftshader")
	if display == domain.DisplayHeadless {
		// Headless Linux reports no pointing device. Match the virtual desktop
		// that --screen-info already describes, as Xvfb and macOS do.
		l.Set("blink-settings", "primaryPointerType=4,availablePointerTypes=4,primaryHoverType=2,availableHoverTypes=2")
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs("/dev/shm", &fs); err != nil || fs.Blocks*uint64(fs.Bsize) < smallSharedMemory {
		l.Set("disable-dev-shm-usage")
	}
}

// virtualDisplay is one private X server for one windowed session.
type virtualDisplay struct {
	env    []string
	config domain.DisplayConfiguration
	cmd    *exec.Cmd
	done   chan struct{}
	once   sync.Once
}

func hasHostDisplay() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

// openVirtualDisplay returns nil when the session needs no virtual display.
func openVirtualDisplay(ctx context.Context, in domain.RuntimeLaunch) (*virtualDisplay, error) {
	if !in.Profile.Engine.IsNative() || in.Display == domain.DisplayHeadless || hasHostDisplay() {
		return nil, nil
	}
	path, err := exec.LookPath("Xvfb")
	if err != nil {
		return nil, failureStage("DISPLAY_UNAVAILABLE", "This server has no display for a browser window. Install Xvfb (package xvfb), or start the session with display headless.", "prepare")
	}
	config := defaultDisplay()
	if in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		config = sameClassDisplay(in.Profile.Seed, in.Profile.Viewport)
	}
	// Leave room for the tab strip and address bar around the viewport.
	width, height := max(config.Physical.Width, in.Profile.Viewport.Width), max(config.Physical.Height, in.Profile.Viewport.Height+160)
	config = domain.DisplayConfiguration{Physical: domain.Viewport{Width: width, Height: height}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: width, Height: height}, Source: "xvfb"}
	display, err := startXvfb(ctx, path, width, height)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, failureStage("DISPLAY_UNAVAILABLE", "The virtual display could not start. Check the Xvfb installation, or start the session with display headless.", "prepare")
	}
	display.config = config
	return display, nil
}

func startXvfb(ctx context.Context, path string, width, height int) (*virtualDisplay, error) {
	dir, err := os.MkdirTemp("", "aperture-display-")
	if err != nil {
		return nil, err
	}
	auth := filepath.Join(dir, "Xauthority")
	if err = os.WriteFile(auth, xauthority(), 0600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	ready, notify, err := os.Pipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	defer ready.Close()
	cmd := exec.Command(path, "-displayfd", "3", "-screen", "0", fmt.Sprintf("%dx%dx24", width, height), "-nolisten", "tcp", "-noreset", "-auth", auth)
	cmd.ExtraFiles = []*os.File{notify}
	// The display must not outlive a killed controller.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	display := &virtualDisplay{cmd: cmd, done: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		// Linux sends Pdeathsig when the starting thread exits, not only the
		// process. Hold that thread for as long as the display runs.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(display.done)
		defer os.RemoveAll(dir)
		err := cmd.Start()
		started <- err
		if err == nil {
			_ = cmd.Wait()
		}
	}()
	err = <-started
	_ = notify.Close()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	if at, ok := ctx.Deadline(); ok && at.Before(deadline) {
		deadline = at
	}
	_ = ready.SetReadDeadline(deadline)
	line, err := bufio.NewReader(ready).ReadString('\n')
	number, parseErr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || parseErr != nil {
		display.close()
		return nil, fmt.Errorf("Xvfb did not report a display")
	}
	display.env = []string{"DISPLAY=:" + strconv.Itoa(number), "XAUTHORITY=" + auth}
	return display, nil
}

// xauthority encodes one random MIT cookie that matches any display number,
// so no other local account can read or control the browser window.
func xauthority() []byte {
	cookie := make([]byte, 16)
	_, _ = rand.Read(cookie)
	const anyHost = 0xffff
	out := binary.BigEndian.AppendUint16(nil, anyHost)
	for _, field := range [][]byte{nil, nil, []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		out = binary.BigEndian.AppendUint16(out, uint16(len(field)))
		out = append(out, field...)
	}
	return out
}

func (d *virtualDisplay) close() {
	if d == nil {
		return
	}
	d.once.Do(func() {
		_ = d.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-d.done:
		case <-time.After(3 * time.Second):
			_ = d.cmd.Process.Kill()
			<-d.done
		}
	})
}
