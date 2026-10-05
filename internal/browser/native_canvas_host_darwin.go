//go:build darwin

package browser

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
)

func nativeCanvasHostPlatform() (string, error) {
	// GOARCH describes this process. Under Rosetta an amd64 controller can run
	// on Apple Silicon, so it is not an adequate engine-platform check.
	translated, err := syscall.SysctlUint32("sysctl.proc_translated")
	if err != nil && !errors.Is(err, syscall.ENOENT) {
		return "", fmt.Errorf("cannot determine whether the controller runs through Rosetta: %w", err)
	}
	if err == nil && translated == 1 {
		return "", errors.New("native Canvas engine selection is unavailable while the controller runs through Rosetta; launch the native Apple Silicon app")
	}
	arm, err := syscall.SysctlUint32("hw.optional.arm64")
	if err != nil && !errors.Is(err, syscall.ENOENT) {
		return "", fmt.Errorf("cannot determine the native Mac architecture: %w", err)
	}
	if err == nil {
		if arm == 1 {
			return "darwin-arm64", nil
		}
		return "darwin-amd64", nil
	}
	// Intel Macs do not expose hw.optional.arm64. An arm64 controller cannot
	// run on Intel, so the process architecture remains conclusive here.
	return "darwin-" + runtime.GOARCH, nil
}
