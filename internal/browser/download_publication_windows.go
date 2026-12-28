package browser

import (
	"os"
	"path/filepath"
	"unsafe"

	"aperture/internal/privatefs"
	"golang.org/x/sys/windows"
)

func prepareDownloadDirectory(path string) error { return privatefs.EnsureDir(path) }

func openDownloadForPublication(path string) (*os.File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(`\\?\` + abs)
	if err != nil {
		return nil, err
	}
	// Keep the source name and contents stable until the handle-based rename.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.DELETE, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open download", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), abs), nil
}

func checkDownloadPermissions(f *os.File) error {
	// The browser inherits the private directory's ACL. Verify it while the
	// source is pinned, since Windows does not support File.Chmod.
	return privatefs.CheckFile(f.Name(), false)
}

func moveVerifiedDownload(f *os.File, to string) error {
	abs, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(`\\?\` + abs)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO ends in a variable-length UTF-16 pathname.
	type fileRenameInfo struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [1]uint16
	}
	const nameOffset = int(unsafe.Offsetof(fileRenameInfo{}.FileName))
	buf := make([]byte, nameOffset+2*len(name))
	info := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	info.ReplaceIfExists = 1
	info.FileNameLength = uint32(2 * (len(name) - 1))
	copy(unsafe.Slice(&info.FileName[0], len(name)), name)
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileRenameInfo, &buf[0], uint32(len(buf)))
}
