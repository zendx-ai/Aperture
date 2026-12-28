//go:build !windows

package browser

import (
	"context"
	"os/exec"
	"time"
)

func browserVersionOutput(ctx context.Context, path string, waitDelay time.Duration) (string, error) {
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	return string(out), err
}
