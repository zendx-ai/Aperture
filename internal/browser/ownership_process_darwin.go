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
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

func enumerateProcessCommands(ctx context.Context) ([]processCommand, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uid := os.Getuid()
	var procs []unix.KinfoProc
	var err error
	// KERN_PROC_UID uses the same effective UID as the filter below.
	if uid != 0 {
		procs, err = unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
	}
	if uid == 0 || err != nil {
		procs, err = unix.SysctlKinfoProcSlice("kern.proc.all")
	}
	if err != nil {
		return nil, err
	}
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
		out = append(out, processCommand{pid: pid})
	}
	return readDarwinCommands(ctx, out, resolveDarwinProcessCommand)
}

// Each process needs its own kernel query. Bound concurrent reads and
// preserve enumeration order. Never use a partial list as proof of absence.
func readDarwinCommands(ctx context.Context, entries []processCommand, read func(context.Context, int) (string, bool, error)) ([]processCommand, error) {
	scanning, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// A process mid-exec may need retries. Leave other PIDs available
	// to whichever worker finishes first.
	var next atomic.Int64
	var group sync.WaitGroup
	for range min(6, len(entries)) {
		group.Go(func() {
			for scanning.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(entries) {
					return
				}
				command, ok, err := read(scanning, entries[i].pid)
				if err != nil {
					cancel(err)
					return
				}
				if !ok {
					entries[i] = processCommand{}
					continue
				}
				entries[i].command = command
			}
		})
	}
	group.Wait()
	if err := context.Cause(scanning); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(entries, func(p processCommand) bool { return p.pid == 0 }), nil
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
	return parseDarwinProcessArgs(pid, buf)
}

// The caller owns buf. Replace argv delimiters in place so we copy just the
// complete command once, without the environment following the last argument.
func parseDarwinProcessArgs(pid int, buf []byte) (string, bool, error) {
	if len(buf) < 4 {
		return "", false, fmt.Errorf("process %d arguments truncated", pid)
	}
	argc := int(binary.LittleEndian.Uint32(buf[:4]))
	end := bytes.IndexByte(buf[4:], 0)
	if end < 0 {
		return "", false, fmt.Errorf("process %d executable path truncated", pid)
	}
	pos := 4 + end + 1
	for pos < len(buf) && buf[pos] == 0 {
		pos++
	}
	start := pos
	if argc <= 0 || argc > len(buf)-start {
		return "", false, fmt.Errorf("process %d command line unavailable", pid)
	}
	for range argc {
		n := bytes.IndexByte(buf[pos:], 0)
		if n < 0 {
			return "", false, fmt.Errorf("process %d arguments truncated", pid)
		}
		pos += n
		buf[pos] = ' '
		pos++
	}
	return string(buf[start : pos-1]), true, nil
}
