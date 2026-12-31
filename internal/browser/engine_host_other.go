//go:build !darwin

package browser

import "runtime"

func engineHostPlatform() (string, error) {
	return runtime.GOOS + "-" + runtime.GOARCH, nil
}
