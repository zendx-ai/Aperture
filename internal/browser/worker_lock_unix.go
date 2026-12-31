//go:build !windows

package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func fingerprintLaunchLockPath() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("aperture-fingerprint-launch-%d.lock", os.Getuid()))
}

func acquireCrossProcessLaunchLock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, failureStage("ENGINE_LAUNCH_FAILED", "Could not open the fingerprint launch lock file.", "queue")
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			var once sync.Once
			return func() {
				once.Do(func() {
					_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
					_ = f.Close()
				})
			}, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN && err != syscall.EINTR {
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
