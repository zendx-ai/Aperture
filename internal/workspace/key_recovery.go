package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func checkWorkspaceKeyBeforeCreate(dir string) error {
	existing := false
	for _, name := range []string{"workspace.sqlite", "workspace.sqlite-wal", "workspace.sqlite-shm"} {
		if info, e := os.Lstat(filepath.Join(dir, name)); e == nil {
			if !info.Mode().IsRegular() {
				return fail("unsafe_workspace_file", "Workspace state must be regular private files.", 500)
			}
			existing = true
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	for _, name := range []string{"profiles", "artifacts", "checkpoints"} {
		entries, e := os.ReadDir(filepath.Join(dir, name))
		if e == nil && len(entries) > 0 {
			existing = true
		} else if e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	if existing {
		if info, e := os.Lstat(dir); e != nil {
			return e
		} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
			return fail("unsafe_workspace_permissions", "Existing workspace directory must be private (mode 0700). Preserve its contents and correct its permissions.", 500)
		}
	}
	key := filepath.Join(dir, "workspace.key")
	info, e := os.Lstat(key)
	if os.IsNotExist(e) {
		if existing {
			return fail("workspace_key_missing", "The existing workspace encryption key is missing. Preserve the data directory and restore its original workspace.key; a replacement key cannot decrypt saved state.", 500)
		}
		return nil
	}
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return fail("invalid_workspace_key", "Workspace key must be a regular private file (mode 0600).", 500)
	}
	return nil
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
