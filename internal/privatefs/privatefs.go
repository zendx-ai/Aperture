// Package privatefs checks and creates private workspace storage.
package privatefs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

var ErrUnsafe = errors.New("unsafe private storage")

// ReadFile checks and reads the same file, with a limit that also covers growth
// after the file was opened. exact requires mode 0600 on Unix.
func ReadFile(path string, limit int64, exact bool) ([]byte, error) {
	f, err := openPrivateFile(path, exact)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, &os.PathError{Op: "read private file", Path: path, Err: os.ErrInvalid}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, &os.PathError{Op: "read private file", Path: path, Err: os.ErrInvalid}
	}
	return data, err
}

// WriteFile atomically replaces path with synced private contents.
func WriteFile(path string, data []byte) error {
	if err := prepareWrite(path); err != nil {
		return err
	}
	return writeFile(path, data, replace)
}

// CreateFile publishes synced private contents without replacing a file that
// already exists. Its parent must already be private.
func CreateFile(path string, data []byte) error {
	return writeFile(path, data, PublishNew)
}

func writeFile(path string, data []byte, publish func(string, string) error) error {
	f, err := CreateTemp(filepath.Dir(path), ".private-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return publish(f.Name(), path)
}
