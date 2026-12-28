//go:build !darwin && !linux && !windows

package agent

import (
	"errors"
	"os"
)

func openGrantLock(string) (*os.File, error) {
	return nil, errors.New("durable grants require macOS, Linux or Windows file locks")
}
func tryGrantLock(*os.File) (bool, error) {
	return false, errors.New("durable grants require macOS, Linux or Windows file locks")
}
