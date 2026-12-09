//go:build linux

package browser

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	if shimmedPS() {
		return enumeratePSProcesses(ctx)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return enumeratePSProcesses(ctx)
	}
	out := make([]processCommand, 0, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cmd := strings.TrimSpace(string(bytes.ReplaceAll(raw, []byte{0}, []byte{' '})))
		if cmd != "" {
			out = append(out, processCommand{pid: pid, command: cmd})
		}
	}
	return out, nil
}
