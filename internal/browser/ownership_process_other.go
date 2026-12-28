//go:build !darwin && !linux && !windows

package browser

import "context"

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	return enumeratePSProcesses(ctx)
}
