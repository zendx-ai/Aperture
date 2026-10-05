//go:build windows

package browser

import (
	"errors"
	"os"
)

// The owning test skips on Windows; its Unix suspension primitive has no
// Windows equivalent in this test harness.
func suspendTestProcess(*os.Process) error {
	return errors.New("Unix process suspension test is unavailable on Windows")
}

func continueTestProcess(*os.Process) error {
	return errors.New("Unix process suspension test is unavailable on Windows")
}
