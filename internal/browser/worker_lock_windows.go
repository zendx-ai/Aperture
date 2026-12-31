//go:build windows

package browser

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

func fingerprintLaunchLockPath() string {
	return filepath.Join(os.TempDir(), "aperture-fingerprint-launch.lock")
}

func acquireCrossProcessLaunchLock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, failureStage("ENGINE_LAUNCH_FAILED", "Could not open the fingerprint launch lock file.", "queue")
	}
	handle := windows.Handle(f.Fd())
	for {
		var ol windows.Overlapped
		err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
		if err == nil {
			var once sync.Once
			return func() {
				once.Do(func() {
					var uol windows.Overlapped
					_ = windows.UnlockFileEx(handle, 0, 1, 0, &uol)
					_ = f.Close()
				})
			}, nil
		}
		if err != windows.ERROR_LOCK_VIOLATION {
			_ = f.Close()
			return nil, failureStage("ENGINE_LAUNCH_FAILED", "Could not lock the fingerprint launch queue.", "queue")
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, failureStage("ENGINE_LAUNCH_FAILED", "Timed out waiting in the cross-workspace fingerprint launch queue.", "queue")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
