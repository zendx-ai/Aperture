package browser

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCrossProcessLaunchLockSerializesAndReportsQueueStage(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "fingerprint-launch.lock")
	release, err := acquireCrossProcessLaunchLock(t.Context(), lockPath)
	if err != nil {
		t.Fatalf("first lock acquisition failed: %v", err)
	}
	defer release()

	// A second contender must block and return stage="queue" on context deadline.
	shortCtx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()
	_, err = acquireCrossProcessLaunchLock(shortCtx, lockPath)
	var coded *Error
	if !errors.As(err, &coded) || coded.Stage != "queue" || coded.Code != "ENGINE_LAUNCH_FAILED" {
		t.Fatalf("expected queue-stage launch error, got %v", err)
	}

	// Releasing the first lock lets a waiting contender proceed cleanly.
	go func() {
		time.Sleep(80 * time.Millisecond)
		release()
	}()
	waitCtx, waitCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer waitCancel()
	release2, err := acquireCrossProcessLaunchLock(waitCtx, lockPath)
	if err != nil {
		t.Fatalf("second lock did not acquire after release: %v", err)
	}
	release2()
}
