//go:build darwin

package browser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDarwinCloneStripsQuarantineAndRejectsSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Chromium")
	if err := os.WriteFile(src, []byte("binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(src, "com.apple.quarantine", []byte("0081;00000000;Safari;|com.apple.Safari"), 0); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "Chromium-cloned")
	if err := cloneOrCopyFile(src, dst, 0o444); err != nil {
		t.Fatalf("cloneOrCopyFile failed: %v", err)
	}
	var buf [64]byte
	if _, err := unix.Getxattr(dst, "com.apple.quarantine", buf[:]); !errors.Is(err, unix.ENOATTR) {
		t.Fatalf("quarantine xattr survived clone: %v", err)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o444 || !info.Mode().IsRegular() {
		t.Fatalf("cloned file mode/type mismatch: %v", info.Mode())
	}

	target := filepath.Join(dir, "outside")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkSrc := filepath.Join(dir, "link")
	if err := os.Symlink(target, linkSrc); err != nil {
		t.Fatal(err)
	}
	if err := cloneOrCopyFile(linkSrc, filepath.Join(dir, "link-dst"), 0o777); err == nil {
		t.Fatal("cloneOrCopyFile accepted a symlink")
	}
	outsideInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if outsideInfo.Mode().Perm() != 0o644 {
		t.Fatalf("symlink clone modified target permissions: %v", outsideInfo.Mode().Perm())
	}
}
