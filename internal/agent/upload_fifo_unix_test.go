//go:build !windows

package agent

import (
	"syscall"
	"testing"
)

func createUploadFIFO(t *testing.T, path string) bool {
	t.Helper()
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	return true
}
