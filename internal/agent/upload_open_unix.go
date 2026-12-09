//go:build !windows

package agent

import (
	"fmt"
	"os"
	"syscall"
)

func openUploadFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("uploads require a readable regular file")
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("the upload file could not be opened")
	}
	return os.NewFile(uintptr(fd), path), nil
}
