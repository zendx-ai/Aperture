package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"aperture/internal/privatefs"
)

func checkWorkspaceKeyBeforeCreate(dir string) error {
	existing := false
	for _, name := range []string{"workspace.sqlite", "workspace.sqlite-wal", "workspace.sqlite-shm"} {
		path := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			if e := checkWindowsWorkspaceFile(path); os.IsNotExist(e) {
				continue
			} else if e != nil {
				return e
			}
		} else if info, e := os.Lstat(path); os.IsNotExist(e) {
			continue
		} else if e != nil {
			return e
		} else if !info.Mode().IsRegular() {
			return fail("unsafe_workspace_file", "Workspace state must be regular private files.", 500)
		}
		existing = true
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"workspace.sqlite-journal", "workspace.sqlite.lock", "workspace.sqlite.lock-journal", "practice.sqlite", "practice.sqlite-journal", "practice.sqlite-wal", "practice.sqlite-shm"} {
			if e := checkWindowsWorkspaceFile(filepath.Join(dir, name)); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
	}
	for _, name := range []string{"profiles", "artifacts", "checkpoints"} {
		path := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			if e := privatefs.CheckDir(path, false); os.IsNotExist(e) {
				continue
			} else if e != nil {
				return e
			}
		}
		entries, e := os.ReadDir(path)
		if e == nil && len(entries) > 0 {
			existing = true
		} else if e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	if existing && runtime.GOOS != "windows" {
		if e := privatefs.CheckDir(dir, false); errors.Is(e, privatefs.ErrUnsafe) {
			return fail("unsafe_workspace_permissions", "Existing workspace directory must be private (mode 0700). Preserve its contents and correct its permissions.", 500)
		} else if e != nil {
			return e
		}
	}
	e := privatefs.CheckFile(filepath.Join(dir, "workspace.key"), false)
	if os.IsNotExist(e) {
		if existing {
			return fail("workspace_key_missing", "The existing workspace encryption key is missing. Preserve the data directory and restore its original workspace.key; a replacement key cannot decrypt saved state.", 500)
		}
		return nil
	}
	if errors.Is(e, privatefs.ErrUnsafe) {
		message := "Workspace key must be a regular private file (mode 0600)."
		if runtime.GOOS == "windows" {
			message = "Workspace key must be a regular file with a private NTFS ACL."
		}
		return fail("invalid_workspace_key", message, 500)
	}
	return e
}

func checkWindowsWorkspaceFile(path string) error {
	err := privatefs.CheckFile(path, false)
	if errors.Is(err, privatefs.ErrUnsafe) {
		return fail("unsafe_workspace_file", "Workspace state must be regular private files.", 500)
	}
	return err
}

func (w *Workspace) verifyWorkspaceKey() error {
	var sentinel string
	ok, e := w.store.Get("key-check", "workspace", &sentinel)
	if e != nil {
		return e
	}
	if ok {
		var value string
		if w.unseal(sentinel, &value) != nil || value != "aperture-workspace-key-v1" {
			return fail("invalid_workspace_key", "The key does not match this workspace. Preserve the files and restore the original key.", 500)
		}
		return nil
	}
	// Legacy migration first proves every stored encrypted value decrypts. Never
	// install a sentinel over inaccessible old credentials or proposal drafts.
	secrets, e := w.store.EncryptedSecrets()
	if e != nil {
		return e
	}
	for _, encrypted := range secrets {
		var decoded json.RawMessage
		if w.unseal(encrypted, &decoded) != nil {
			return fail("invalid_workspace_key", "Existing encrypted state cannot be opened with this key. Restore the original key.", 500)
		}
	}
	sentinel, e = w.seal("aperture-workspace-key-v1")
	if e != nil {
		return e
	}
	return w.store.Set("key-check", "workspace", sentinel, nil)
}
