package browser

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Chrome is a GUI executable on Windows. Read its version without starting it.
func browserVersionOutput(ctx context.Context, path string, _ time.Duration) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var unused windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &unused)
	if err != nil {
		return "", err
	}
	if size == 0 || size > 1<<20 {
		return "", errors.New("invalid executable version resource size")
	}
	data := make([]byte, size)
	if err = windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&data[0])); err != nil {
		return "", err
	}
	var info *windows.VS_FIXEDFILEINFO
	var length uint32
	if err = windows.VerQueryValue(unsafe.Pointer(&data[0]), `\`, unsafe.Pointer(&info), &length); err != nil {
		return "", err
	}
	const fixedFileInfoSignature = 0xFEEF04BD
	if info == nil || length < uint32(unsafe.Sizeof(*info)) || info.Signature != fixedFileInfoSignature {
		return "", errors.New("invalid executable version resource")
	}
	ms, ls := info.FileVersionMS, info.FileVersionLS
	runtime.KeepAlive(data)
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, uint16(ms), ls>>16, uint16(ls)), ctx.Err()
}
