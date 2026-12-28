package agent

import (
	"errors"
	"os"

	"aperture/internal/privatefs"

	"golang.org/x/sys/windows"
)

func openGrantLock(path string) (*os.File, error) {
	return privatefs.OpenLock(path)
}

func tryGrantLock(f *os.File) (bool, error) {
	// Lock a byte beyond the contents so contenders can read the owner label.
	offset := windows.Overlapped{OffsetHigh: 1}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}
