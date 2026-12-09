//go:build darwin

package browser

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	if shimmedPS() {
		return enumeratePSProcesses(ctx)
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	uid := os.Getuid()
	out := make([]processCommand, 0, len(procs))
	for _, proc := range procs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		pid := int(proc.Proc.P_pid)
		if pid <= 1 || proc.Proc.P_stat == 5 {
			continue
		}
		if uid != 0 && int(proc.Eproc.Ucred.Uid) != uid {
			continue
		}
		cmd, ok, err := resolveDarwinProcessCommand(ctx, pid)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, processCommand{pid: pid, command: cmd})
		}
	}
	return out, nil
}

func darwinProcessGone(pid int) bool {
	if alive, err := processExists(pid); err == nil && !alive {
		return true
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EIO) || (err == nil && kp.Proc.P_stat == 5)
}

func resolveDarwinProcessCommand(ctx context.Context, pid int) (string, bool, error) {
	cmd, ok, err := darwinProcessArgs(pid)
	if err == nil {
		return cmd, ok, nil
	}
	if darwinProcessGone(pid) {
		return "", false, nil
	}
	// Processes mid-exit or mid-exec can temporarily return EINVAL/EPERM from
	// kern.procargs2 before entering zombie state. Settle briefly and verify.
	for attempt := 0; attempt < 2; attempt++ {
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
		if darwinProcessGone(pid) {
			return "", false, nil
		}
		cmd, ok, err = darwinProcessArgs(pid)
		if err == nil {
			return cmd, ok, nil
		}
	}
	// Targeted fallback for unreadable live processes (e.g. hardened system helpers).
	psOut, psErr := exec.CommandContext(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if psErr == nil {
		line := strings.TrimSpace(string(psOut))
		if line == "" {
			return "", false, nil
		}
		return line, true, nil
	}
	if darwinProcessGone(pid) {
		return "", false, nil
	}
	return "", false, err
}

func darwinProcessArgs(pid int) (string, bool, error) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
			return "", false, nil
		}
		return "", false, err
	}
	if len(buf) < 4 {
		return "", false, fmt.Errorf("process %d arguments truncated", pid)
	}
	argc := int(binary.LittleEndian.Uint32(buf[:4]))
	pos := 4
	for pos < len(buf) && buf[pos] != 0 {
		pos++
	}
	for pos < len(buf) && buf[pos] == 0 {
		pos++
	}
	args := make([]string, 0, min(argc, 64))
	for i := 0; i < argc && pos < len(buf); i++ {
		end := bytes.IndexByte(buf[pos:], 0)
		if end < 0 {
			break
		}
		args = append(args, string(buf[pos:pos+end]))
		pos += end + 1
	}
	if len(args) == 0 {
		return "", false, fmt.Errorf("process %d command line unavailable", pid)
	}
	return strings.Join(args, " "), true, nil
}
