//go:build !darwin && !linux

package agent

import (
	"errors"
	"os"
)

func openGrantLock(string) (*os.File, error) {
	return nil, errors.New("durable grants require macOS or Linux advisory locks")
}
func tryGrantLock(*os.File) (bool, error) {
	return false, errors.New("durable grants require macOS or Linux advisory locks")
}
