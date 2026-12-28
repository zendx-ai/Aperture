package privatefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// The Windows FILE_ALL_ACCESS mask, including the standard and file-specific rights.
	fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
)

type trustees struct {
	user, system, administrators *windows.SID
}

var localTrustees = sync.OnceValues(func() (trustees, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return trustees{}, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return trustees{}, err
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return trustees{}, err
	}
	return trustees{user.User.Sid, system, admins}, nil
})

func (t trustees) contains(sid *windows.SID) bool {
	return sid != nil && (sid.Equals(t.user) || sid.Equals(t.system) || sid.Equals(t.administrators))
}

func privateAttributes(directory bool) (*windows.SecurityAttributes, error) {
	t, err := localTrustees()
	if err != nil {
		return nil, err
	}
	flags := ""
	if directory {
		flags = "OICI"
	}
	user := t.user.String()
	sddl := fmt.Sprintf("O:%sD:P(A;%s;FA;;;%s)(A;%s;FA;;;SY)", user, flags, user, flags)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}

func windowsPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(abs)
	if len(volume) != 2 || volume[1] != ':' {
		return "", fmt.Errorf("%w: use a local NTFS drive", ErrUnsafe)
	}
	for _, name := range strings.Split(abs[len(volume):], `\`) {
		if strings.Contains(name, ":") || strings.TrimRight(name, " .") != name {
			return "", fmt.Errorf("%w: use a normal Windows path", ErrUnsafe)
		}
	}
	return abs, nil
}

func wide(path string) (*uint16, error) {
	return windows.UTF16PtrFromString(`\\?\` + path)
}

func openHandle(path string, access, share, disposition uint32, sa *windows.SecurityAttributes) (windows.Handle, error) {
	name, err := wide(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	handle, err := windows.CreateFile(name, access, share, sa, disposition,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return windows.InvalidHandle, &os.PathError{Op: "open private storage", Path: path, Err: err}
	}
	return handle, nil
}

func checkType(handle windows.Handle, directory bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	attrs := info.FileAttributes
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory ||
		(!directory && info.NumberOfLinks != 1) {
		return fmt.Errorf("%w: expected a real directory or single-link regular file", ErrUnsafe)
	}
	kind, err := windows.GetFileType(handle)
	if err != nil {
		return err
	}
	if kind != windows.FILE_TYPE_DISK {
		return fmt.Errorf("%w: expected local disk storage", ErrUnsafe)
	}
	return nil
}

func checkVolume(root string, handle windows.Handle) error {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return err
	}
	if windows.GetDriveType(name) != windows.DRIVE_FIXED {
		return fmt.Errorf("%w: use a local fixed NTFS drive", ErrUnsafe)
	}
	var flags uint32
	var fs [32]uint16
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, &fs[0], uint32(len(fs))); err != nil {
		return err
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 || windows.UTF16ToString(fs[:]) != "NTFS" {
		return fmt.Errorf("%w: Windows private storage requires NTFS ACLs", ErrUnsafe)
	}
	return nil
}

func checkACL(handle windows.Handle, directory bool) error {
	t, err := localTrustees()
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !t.contains(owner) {
		return fmt.Errorf("%w: unexpected Windows owner", ErrUnsafe)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl == nil {
		return fmt.Errorf("%w: missing Windows DACL", ErrUnsafe)
	}
	// SQLite and browser-created children need a private inheritable DACL.
	inherits := !directory
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !t.contains(sid) {
				return fmt.Errorf("%w: Windows DACL grants access to another account or group", ErrUnsafe)
			}
			flags := ace.Header.AceFlags
			if sid.Equals(t.user) && flags&(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE) == windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE &&
				flags&windows.NO_PROPAGATE_INHERIT_ACE == 0 &&
				(ace.Mask&windows.GENERIC_ALL != 0 || ace.Mask&fileAllAccess == fileAllAccess) {
				inherits = true
			}
		default:
			return fmt.Errorf("%w: unsupported Windows DACL entry", ErrUnsafe)
		}
	}
	if !inherits {
		return fmt.Errorf("%w: Windows DACL must give this account inheritable access", ErrUnsafe)
	}
	return nil
}

// walkDir pins each path component against rename and checks that it is a real
// directory. A shared ancestor can hold a private workspace, but newly created
// components and the private leaf must have a private DACL.
func walkDir(path string, create, private bool, use func() error) error {
	parent := filepath.Dir(path)
	if parent == path {
		if private {
			return fmt.Errorf("%w: use a dedicated directory beneath the drive root", ErrUnsafe)
		}
		return withDirectory(path, false, false, func(h windows.Handle) error {
			if err := checkVolume(path, h); err != nil {
				return err
			}
			return use()
		})
	}
	return walkDir(parent, create, false, func() error {
		return withDirectory(path, create, private, func(windows.Handle) error { return use() })
	})
}

func withDirectory(path string, create, private bool, use func(windows.Handle) error) error {
	access := uint32(windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES)
	if private {
		// The kernel verifies this token has the rights needed to use the directory.
		access |= windows.GENERIC_READ | windows.GENERIC_WRITE
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	h, err := openHandle(path, access, share, windows.OPEN_EXISTING, nil)
	if errors.Is(err, os.ErrNotExist) && create {
		sa, createErr := privateAttributes(true)
		if createErr != nil {
			return createErr
		}
		name, createErr := wide(path)
		if createErr != nil {
			return createErr
		}
		createErr = windows.CreateDirectory(name, sa)
		if createErr != nil && !errors.Is(createErr, os.ErrExist) {
			return &os.PathError{Op: "create private directory", Path: path, Err: createErr}
		}
		private = true
		h, err = openHandle(path, access|windows.GENERIC_READ|windows.GENERIC_WRITE, share, windows.OPEN_EXISTING, nil)
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err = checkType(h, true); err == nil && private {
		err = checkACL(h, true)
	}
	if err != nil {
		return &os.PathError{Op: "check private directory", Path: path, Err: err}
	}
	return use(h)
}

func EnsureDir(path string) error {
	abs, err := windowsPath(path)
	if err != nil {
		return err
	}
	return walkDir(abs, true, true, func() error { return nil })
}

func CheckDir(path string, _ bool) error {
	abs, err := windowsPath(path)
	if err != nil {
		return err
	}
	return walkDir(abs, false, true, func() error { return nil })
}

func CheckFile(path string, _ bool) error {
	f, err := openPrivateFile(path, true)
	if err != nil {
		return err
	}
	return f.Close()
}

func openPrivateFile(path string, _ bool) (*os.File, error) {
	return checkedFile(path, windows.GENERIC_READ, shareAll, windows.OPEN_EXISTING)
}

func checkedFile(path string, access, share, disposition uint32) (*os.File, error) {
	abs, err := windowsPath(path)
	if err != nil {
		return nil, err
	}
	var sa *windows.SecurityAttributes
	if disposition != windows.OPEN_EXISTING {
		sa, err = privateAttributes(false)
		if err != nil {
			return nil, err
		}
	}
	var file *os.File
	err = walkDir(filepath.Dir(abs), false, sa != nil, func() error {
		h, err := openHandle(abs, access, share, disposition, sa)
		if err != nil {
			return err
		}
		if err = checkType(h, false); err == nil {
			err = checkACL(h, false)
		}
		if err != nil {
			windows.CloseHandle(h)
			return &os.PathError{Op: "check private file", Path: abs, Err: err}
		}
		file = os.NewFile(uintptr(h), abs)
		return nil
	})
	return file, err
}

func prepareWrite(path string) error {
	return EnsureDir(filepath.Dir(path))
}

func CreateTemp(dir, pattern string) (*os.File, error) {
	prefix, suffix, found := strings.Cut(pattern, "*")
	if !found {
		suffix = ""
	}
	for {
		var nonce [16]byte
		rand.Read(nonce[:])
		path := filepath.Join(dir, prefix+hex.EncodeToString(nonce[:])+suffix)
		file, err := checkedFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, shareAll, windows.CREATE_NEW)
		if !errors.Is(err, os.ErrExist) {
			return file, err
		}
	}
}

func PublishNew(from, to string) error {
	return moveFile(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func replace(from, to string) error {
	return moveFile(from, to, windows.MOVEFILE_WRITE_THROUGH|windows.MOVEFILE_REPLACE_EXISTING)
}

func moveFile(from, to string, flags uint32) error {
	src, err := windowsPath(from)
	if err != nil {
		return err
	}
	dst, err := windowsPath(to)
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Dir(src), filepath.Dir(dst)) {
		return fmt.Errorf("%w: private file publication requires the same directory", ErrUnsafe)
	}
	return walkDir(filepath.Dir(dst), false, true, func() error {
		if flags&windows.MOVEFILE_REPLACE_EXISTING != 0 {
			if err := CheckFile(dst, true); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		oldName, err := wide(src)
		if err != nil {
			return err
		}
		newName, err := wide(dst)
		if err != nil {
			return err
		}
		// Windows does not support POSIX directory fsync. Close the synced file
		// before a same-directory NTFS move and ask for write-through.
		for deadline := time.Now().Add(200 * time.Millisecond); ; {
			err = windows.MoveFileEx(oldName, newName, flags)
			if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || !time.Now().Before(deadline) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil {
			return &os.LinkError{Op: "publish private file", Old: src, New: dst, Err: err}
		}
		return nil
	})
}

func OpenLock(path string) (*os.File, error) {
	return checkedFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.OPEN_ALWAYS)
}
