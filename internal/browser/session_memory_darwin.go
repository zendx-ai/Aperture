//go:build darwin

package browser

import (
	"context"
	"encoding/binary"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	darwinProcInfoCallPIDInfo = 2
	darwinProcPIDTaskInfo     = 4
	darwinProcTaskInfoSize    = 96
)

func processResidentKB(ctx context.Context, pids []int) (float64, bool) {
	var totalKB float64
	var anyRead bool
	var buf [darwinProcTaskInfoSize]byte
	for _, pid := range pids {
		if ctx.Err() != nil {
			return 0, false
		}
		r1, _, errno := syscall.Syscall6(
			unix.SYS_PROC_INFO,
			darwinProcInfoCallPIDInfo,
			uintptr(pid),
			darwinProcPIDTaskInfo,
			0,
			uintptr(unsafe.Pointer(&buf[0])),
			darwinProcTaskInfoSize,
		)
		if errno != 0 {
			if errno == unix.ESRCH {
				continue
			}
			return 0, false
		}
		if int(r1) < 16 {
			return 0, false
		}
		residentBytes := binary.LittleEndian.Uint64(buf[8:16])
		if residentBytes > 0 {
			totalKB += float64(residentBytes) / 1024
			anyRead = true
		}
	}
	return totalKB, anyRead
}
