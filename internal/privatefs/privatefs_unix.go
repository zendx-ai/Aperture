//go:build !windows

package privatefs

import (
	"os"
	"path/filepath"
)

func EnsureDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return CheckDir(path, true)
}

func CheckDir(path string, exact bool) error {
	_, err := checkMode(path, true, exact)
	return err
}

func CheckFile(path string, exact bool) error {
	_, err := checkMode(path, false, exact)
	return err
}

func checkMode(path string, directory, exact bool) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateMode(info, directory, exact) {
		return nil, &os.PathError{Op: "check private storage", Path: path, Err: ErrUnsafe}
	}
	return info, nil
}

func privateMode(info os.FileInfo, directory, exact bool) bool {
	mode := info.Mode()
	if (directory && !mode.IsDir()) || (!directory && !mode.IsRegular()) {
		return false
	}
	if !exact {
		return mode.Perm()&0077 == 0
	}
	if directory {
		return mode.Perm() == 0700
	}
	return mode.Perm() == 0600
}

func openPrivateFile(path string, exact bool) (*os.File, error) {
	info, err := checkMode(path, false, exact)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && (!os.SameFile(info, opened) || !privateMode(opened, false, exact)) {
		err = &os.PathError{Op: "open private file", Path: path, Err: ErrUnsafe}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func prepareWrite(path string) error {
	return os.MkdirAll(filepath.Dir(path), 0700)
}

func CreateTemp(dir, pattern string) (*os.File, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}

func PublishNew(from, to string) error {
	if err := os.Link(from, to); err != nil {
		return err
	}
	return syncParent(to)
}

func replace(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	return syncParent(to)
}

func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	err = dir.Sync()
	if closeErr := dir.Close(); err == nil {
		return closeErr
	}
	return err
}
