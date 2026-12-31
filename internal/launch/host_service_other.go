//go:build !linux

package launch

import (
	"errors"
	"fmt"
)

func HostService(args []string) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help") {
		fmt.Println(hostServiceUsage)
		return nil
	}
	return errors.New("aperture service runs on Linux servers with systemd; use aperture serve on this computer")
}
