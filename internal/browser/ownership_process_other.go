//go:build !darwin && !linux

package browser

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
)

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	if runtime.GOOS != "windows" {
		return enumeratePSProcesses(ctx)
	}
	ps := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", `[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new(); ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine } | ForEach-Object { $_.CommandLine })`)
	out, err := ps.Output()
	if err != nil {
		return nil, err
	}
	var lines []string
	if err := json.Unmarshal(out, &lines); err != nil {
		return nil, err
	}
	commands := make([]processCommand, 0, len(lines))
	for _, line := range lines {
		commands = append(commands, processCommand{command: strings.ReplaceAll(line, `"`, "")})
	}
	return commands, nil
}
