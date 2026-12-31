package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
)

// adbRunner executes an adb command; replaceable in tests.
var adbRunner = func(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "adb", args...).CombinedOutput()
}

// DiscoverAndroidDevices queries adb for attached Android devices without
// resetting or mutating device browser data.
func DiscoverAndroidDevices(ctx context.Context) ([]domain.Device, error) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := adbRunner(callCtx, "devices", "-l")
	if err != nil {
		return nil, fmt.Errorf("adb unavailable: %w", err)
	}
	return domain.ParseADBDevices(out), nil
}

func (r *Runtime) DiscoverAndroidDevices(ctx context.Context) ([]domain.Device, error) {
	return DiscoverAndroidDevices(ctx)
}

func inspectAndroidDeviceEngine(ctx context.Context) (bool, string, string) {
	devices, err := DiscoverAndroidDevices(ctx)
	if err != nil {
		return false, "", "Install Android platform-tools (adb) and authorize a physical device."
	}
	for _, d := range devices {
		if d.Status == "device" {
			return true, d.ChromeVersion, ""
		}
	}
	return false, "", "Connect and authorize at least one physical Android device via USB debugging."
}

type androidForwardHandle struct {
	serial      string
	localPort   string
	reversePort string
}

func (h androidForwardHandle) close(ctx context.Context) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if h.localPort != "" {
		_, _ = adbRunner(callCtx, "-s", h.serial, "forward", "--remove", "tcp:"+h.localPort)
	}
	if h.reversePort != "" {
		_, _ = adbRunner(callCtx, "-s", h.serial, "reverse", "--remove", "tcp:"+h.reversePort)
	}
}

func probeAndroidCDPVersion(ctx context.Context, port string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/json/version", nil)
	if err != nil {
		return "", "", err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("CDP version endpoint returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Browser              string `json:"Browser"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", "", err
	}
	if payload.WebSocketDebuggerURL == "" {
		return "", "", errors.New("android Chrome DevTools endpoint omitted webSocketDebuggerUrl")
	}
	return payload.Browser, payload.WebSocketDebuggerURL, nil
}

// prepareAndroidDeviceConnection forwards chrome_devtools_remote and, when a
// proxy URL is supplied, reverses the local proxy port onto the device. It
// NEVER executes `pm clear`.
func prepareAndroidDeviceConnection(ctx context.Context, in domain.RuntimeLaunch, proxyURL string) (wsURL string, version string, handle androidForwardHandle, err error) {
	serial := strings.TrimSpace(in.DeviceSerial)
	if serial == "" {
		return "", "", handle, failure("ANDROID_DEVICE_REQUIRED", "Bind a physical Android device to this profile before launching android-device.")
	}
	handle.serial = serial
	if in.Profile.StrictProxy && proxyURL != "" && in.VerifiedProxyExitIP == "" {
		return "", "", handle, failure("ANDROID_PROXY_UNVERIFIED", "Strict proxy mode on android-device requires a verified static proxy exit IP.")
	}
	out, err := adbRunner(ctx, "-s", serial, "forward", "tcp:0", "localabstract:chrome_devtools_remote")
	if err != nil {
		return "", "", handle, failure("ANDROID_FORWARD_FAILED", "Could not forward Chrome DevTools socket from the Android device.")
	}
	localPort := strings.TrimSpace(string(out))
	if _, convErr := strconv.Atoi(localPort); convErr != nil {
		return "", "", handle, failure("ANDROID_FORWARD_FAILED", "adb returned an invalid forwarded port.")
	}
	handle.localPort = localPort

	if proxyURL != "" {
		u, parseErr := url.Parse(proxyURL)
		if parseErr != nil || u.Port() == "" {
			handle.close(ctx)
			return "", "", androidForwardHandle{}, failure("ANDROID_PROXY_INVALID", "android-device proxy forwarding requires an explicit host:port URL.")
		}
		port := u.Port()
		if _, revErr := adbRunner(ctx, "-s", serial, "reverse", "tcp:"+port, "tcp:"+port); revErr != nil {
			handle.close(ctx)
			return "", "", androidForwardHandle{}, failure("ANDROID_REVERSE_FAILED", "Could not reverse the proxy relay port onto the Android device.")
		}
		handle.reversePort = port
	}

	version, wsURL, err = probeAndroidCDPVersion(ctx, localPort)
	if err != nil {
		handle.close(ctx)
		return "", "", androidForwardHandle{}, failure("ANDROID_CDP_UNAVAILABLE", "Chrome DevTools on the Android device did not respond: "+err.Error())
	}
	return wsURL, version, handle, nil
}

// AndroidKernelTouch dispatches an optional kernel-level tap or swipe via adb
// shell input with finite positive coordinate validation.
func AndroidKernelTouch(ctx context.Context, serial, action string, x1, y1, x2, y2 float64, durationMS int) error {
	serial = strings.TrimSpace(serial)
	if serial == "" {
		return errors.New("device serial is required")
	}
	for _, v := range []float64{x1, y1} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return errors.New("touch coordinates must be finite and non-negative")
		}
	}
	switch action {
	case "tap":
		_, err := adbRunner(ctx, "-s", serial, "shell", "input", "tap",
			strconv.Itoa(int(math.Round(x1))), strconv.Itoa(int(math.Round(y1))))
		return err
	case "swipe":
		for _, v := range []float64{x2, y2} {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				return errors.New("swipe end coordinates must be finite and non-negative")
			}
		}
		if durationMS < 50 || durationMS > 10000 {
			durationMS = 300
		}
		_, err := adbRunner(ctx, "-s", serial, "shell", "input", "swipe",
			strconv.Itoa(int(math.Round(x1))), strconv.Itoa(int(math.Round(y1))),
			strconv.Itoa(int(math.Round(x2))), strconv.Itoa(int(math.Round(y2))),
			strconv.Itoa(durationMS))
		return err
	default:
		return fmt.Errorf("unsupported android touch action %q", action)
	}
}
