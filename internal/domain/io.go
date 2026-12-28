package domain

import (
	"aperture/internal/privatefs"
	"encoding/json"
	"errors"
	"io"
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

// WritePrivateFile atomically replaces path with a private file whose contents
// are synced before publication.
func WritePrivateFile(path string, data []byte) error {
	return privatefs.WriteFile(path, data)
}
