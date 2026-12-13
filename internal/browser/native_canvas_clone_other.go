//go:build !darwin

package browser

import "io/fs"

func cloneOrCopyFile(src, dst string, mode fs.FileMode) error {
	return copyRegularFile(src, dst, mode)
}
