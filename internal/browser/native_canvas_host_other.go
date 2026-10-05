//go:build !darwin

package browser

import "runtime"

func nativeCanvasHostPlatform() (string, error) {
	return runtime.GOOS + "-" + runtime.GOARCH, nil
}
