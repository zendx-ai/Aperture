package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	powershell := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	const probe = `$ErrorActionPreference = 'Stop'; [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new(); ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_Process | Where-Object { $_.CommandLine } | ForEach-Object { $_.CommandLine })`
	ps := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", probe)
	ps.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := ps.Output()
	if err != nil {
		return nil, err
	}
	var lines []string
	if err := json.Unmarshal(out, &lines); err != nil {
		return nil, err
	}
	if lines == nil {
		return nil, errors.New("missing Windows process inspection result")
	}
	commands := make([]processCommand, 0, len(lines))
	for _, line := range lines {
		commands = append(commands, processCommand{command: line})
	}
	return commands, nil
}

func hasProfileArgument(command, dir string) bool {
	return matchesWindowsProfileArgument(command, func(path string) bool {
		return strings.EqualFold(filepath.Clean(dir), path)
	})
}

func hasWorkspaceProfileArgument(command, root string, profiles map[string]bool) bool {
	return matchesWindowsProfileArgument(command, func(path string) bool {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, `..\`) {
			return true
		}
		for dir := range profiles {
			if strings.EqualFold(filepath.Clean(dir), path) {
				return true
			}
		}
		return false
	})
}

func matchesWindowsProfileArgument(command string, matches func(string) bool) bool {
	args, err := windows.DecomposeCommandLine(command)
	if err != nil || len(args) == 0 {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		key, path, found := strings.Cut(arg, "=")
		if found && strings.EqualFold(key, "--user-data-dir") && filepath.IsAbs(path) && matches(filepath.Clean(path)) {
			return true
		}
	}
	return false
}

// Chrome can close the CDP connection before replying. Keep the session
// reserved until the launched process has exited and the profile is clear.
func (r *Runtime) nativeStopResult(ctx context.Context, s *running, _ error) error {
	if s.launcher == nil || s.launcher.PID() <= 1 {
		return failure("CLEANUP_UNCONFIRMED", "The launched browser process is unknown; preserve the profile.")
	}
	check, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := waitForWindowsProcessExit(check, s.launcher.PID()); err != nil {
		return failure("CLEANUP_UNCONFIRMED", "The launched browser process could not be confirmed stopped; preserve the profile.")
	}
	return r.ConfirmProfileProcessesAbsent(check, s.input.DataDir)
}

func waitForWindowsProcessExit(ctx context.Context, pid int) error {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) && pid > 1 {
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	for ctx.Err() == nil {
		state, err := windows.WaitForSingleObject(h, 100)
		if err != nil {
			return err
		}
		switch state {
		case windows.WAIT_OBJECT_0:
			return nil
		case uint32(windows.WAIT_TIMEOUT):
			continue
		default:
			return errors.New("unexpected Windows process wait result")
		}
	}
	return ctx.Err()
}
