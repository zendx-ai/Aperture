//go:build !windows

package browser

import (
	"context"
	"path/filepath"
	"strings"
)

// hasProfileArgument matches the whole --user-data-dir argument, so one
// profile path never matches another that merely shares its prefix.
func hasProfileArgument(command, dir string) bool {
	return strings.Contains(" "+command+" ", " --user-data-dir="+dir+" ")
}

func hasWorkspaceProfileArgument(command, root string, profiles map[string]bool) bool {
	prefix := " --user-data-dir=" + root + string(filepath.Separator)
	if strings.Contains(" "+command, prefix) {
		return true
	}
	for dir := range profiles {
		if hasProfileArgument(command, dir) {
			return true
		}
	}
	return false
}

func (r *Runtime) nativeStopResult(_ context.Context, _ *running, closeErr error) error {
	return closeErr
}
