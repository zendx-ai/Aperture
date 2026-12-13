//go:build darwin

package browser

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/unix"
)

func cloneOrCopyFile(src, dst string, mode fs.FileMode) error {
	err := unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)
	if err == nil {
		fd, openErr := unix.Open(dst, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if openErr != nil {
			return openErr
		}
		defer unix.Close(fd)
		var st unix.Stat_t
		if statErr := unix.Fstat(fd, &st); statErr != nil {
			return statErr
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return errors.New("unsupported engine artifact file")
		}
		if xErr := unix.Fremovexattr(fd, "com.apple.quarantine"); xErr != nil && !errors.Is(xErr, unix.ENOATTR) {
			return xErr
		}
		if xErr := unix.Fremovexattr(fd, "com.apple.provenance"); xErr != nil && !errors.Is(xErr, unix.ENOATTR) && !errors.Is(xErr, unix.EPERM) && !errors.Is(xErr, unix.EACCES) {
			return xErr
		}
		return unix.Fchmod(fd, uint32(mode.Perm()))
	}
	if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL) {
		return copyRegularFile(src, dst, mode)
	}
	return err
}
