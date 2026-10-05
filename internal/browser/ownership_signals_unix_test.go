//go:build !windows

package browser

import (
	"os"
	"syscall"
)

func suspendTestProcess(process *os.Process) error {
	return process.Signal(syscall.SIGSTOP)
}

func continueTestProcess(process *os.Process) error {
	return process.Signal(syscall.SIGCONT)
}
