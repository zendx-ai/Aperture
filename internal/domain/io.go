package domain

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ErrTrailingJSON reports input that continues after the first JSON value.
var ErrTrailingJSON = errors.New("provide one JSON object")

// DecodeStrict decodes exactly one JSON value and rejects unknown fields.
func DecodeStrict(r io.Reader, value any) error {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return ErrTrailingJSON
	}
	return nil
}

// WritePrivateFile atomically replaces path with an owner-only (0600) file
// and syncs the directory so a crash leaves either the old or new bytes.
func WritePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".private-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// CreateTemp's 0600 is narrowed by the umask; private files must be exactly 0600.
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
