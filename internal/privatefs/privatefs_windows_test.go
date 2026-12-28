package privatefs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsPrivateStorage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspace # % 雪", "nested")
	if err := EnsureDir(root); err != nil {
		t.Fatal(err)
	}
	inherited := filepath.Join(root, "inherited")
	if err := os.WriteFile(inherited, []byte("synthetic"), 0666); err != nil {
		t.Fatal(err)
	}
	if err := CheckFile(inherited, true); err != nil {
		t.Fatalf("NTFS did not inherit a private ACL: %v", err)
	}

	path := filepath.Join(root, "credential")
	if err := CreateFile(path, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := CreateFile(path, []byte("duplicate")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive publication gave %v", err)
	}
	assertContents := func(want string) {
		t.Helper()
		data, err := ReadFile(path, 16, true)
		if err != nil || string(data) != want {
			t.Fatalf("wanted %q, got %q (%v)", want, data, err)
		}
	}
	assertContents("old")
	if err := WriteFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	assertContents("new")
	if _, err := ReadFile(path, 2, true); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("overlong read gave %v", err)
	}
	link := filepath.Join(root, "hardlink")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckFile(path, true); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("multiply linked file was accepted: %v", err)
	}
}

func TestWindowsRejectsSharedAndReparseStorage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspace")
	if err := EnsureDir(root); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(root, "shared")
	if err := EnsureDir(shared); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "public-file")
	if err := WriteFile(path, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	share := func(path, flags string) {
		t.Helper()
		trust, err := localTrustees()
		if err != nil {
			t.Fatal(err)
		}
		sd, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + trust.user.String() + ")(A;" + flags + ";FR;;;WD)")
		if err != nil {
			t.Fatal(err)
		}
		acl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
			t.Fatal(err)
		}
	}
	share(shared, "OICI")
	if err := EnsureDir(shared); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("shared directory was accepted: %v", err)
	}
	if err := CheckDir(shared, true); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("shared directory ACL was altered: %v", err)
	}
	share(path, "")
	if err := WriteFile(path, []byte("replacement")); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("shared file was accepted for replacement: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "synthetic" {
		t.Fatalf("a rejected write modified the file: %v", err)
	}
	link := filepath.Join(root, "junction")
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, shared).CombinedOutput(); err != nil {
		t.Fatalf("create an NTFS junction: %v (%s)", err, out)
	}
	if err := EnsureDir(link); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("junction was accepted as a private directory: %v", err)
	}
	if err := WriteFile(filepath.Join(link, "never-written"), []byte("synthetic")); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("junction was accepted as a parent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(shared, "never-written")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected file under junction target: %v", err)
	}
}
