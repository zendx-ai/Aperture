package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"aperture/internal/domain"
)

type savedFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type checkpointManifest struct {
	Format         string         `json:"format"`
	Version        int            `json:"version"`
	Profile        domain.Profile `json:"profile"`
	EncryptedProxy *string        `json:"encryptedProxy"`
	CreatedAt      string         `json:"createdAt"`
	Platform       string         `json:"platform"`
	Architecture   string         `json:"architecture"`
	EngineVersion  *string        `json:"engineVersion"`
	Coverage       []string       `json:"coverage"`
	Exclusions     []string       `json:"exclusions"`
	Files          []savedFile    `json:"files"`
}

var transient = map[string]bool{"SingletonLock": true, "SingletonSocket": true, "SingletonCookie": true, "DevToolsActivePort": true}

func safeRelative(path string) bool {
	if path == "" || filepath.IsAbs(path) || strings.Contains(path, "\\") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func listFiles(root string) ([]savedFile, error) {
	out := []savedFile{}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsupported checkpoint directory")
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if path == root {
			return nil
		}
		relative, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		relative = filepath.ToSlash(relative)
		if !safeRelative(relative) {
			return errors.New("unsafe checkpoint path")
		}
		if !strings.Contains(relative, "/") && transient[relative] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, e = os.Lstat(path)
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("checkpoint contains symlink")
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return errors.New("checkpoint contains special file")
		}
		digest, e := hashFile(path)
		if e != nil {
			return e
		}
		out = append(out, savedFile{Path: relative, Bytes: info.Size(), SHA256: digest})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}
func copySaved(source, target string, files []savedFile) error {
	if err := os.MkdirAll(target, 0700); err != nil {
		return err
	}
	for _, entry := range files {
		if !safeRelative(entry.Path) {
			return errors.New("unsafe checkpoint path")
		}
		src := filepath.Join(source, filepath.FromSlash(entry.Path))
		dst := filepath.Join(target, filepath.FromSlash(entry.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
func sameFiles(a, b []savedFile) bool {
	if len(a) != len(b) {
		return false
	}
	expected := make(map[string]savedFile, len(a))
	for _, entry := range a {
		if !safeRelative(entry.Path) {
			return false
		}
		if _, duplicate := expected[entry.Path]; duplicate {
			return false
		}
		expected[entry.Path] = entry
	}
	for _, entry := range b {
		if value, ok := expected[entry.Path]; !ok || value != entry {
			return false
		}
		delete(expected, entry.Path)
	}
	return len(expected) == 0
}
func (w *Workspace) checkpoint(ctx context.Context, profileID string) (*domain.Checkpoint, error) {
	w.lifecycleMu.Lock()
	if err := w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	release := w.reserveProfile(profileID)
	w.lifecycleMu.Unlock()
	defer release()
	profile, _ := w.profile(profileID)
	sessions, _ := w.sessions()
	if err := w.stopCrashedSessions(ctx, sessions, profileID); err != nil {
		return nil, err
	}
	source := filepath.Join(w.dataDir, "profiles", profileID)
	entries, err := listFiles(source)
	if err != nil {
		return nil, fail("checkpoint_failed", "Checkpoint could not be verified. The original profile was preserved.", 409)
	}
	checkpointID := newID()
	tmp := filepath.Join(w.dataDir, "checkpoints", "."+checkpointID+".tmp")
	dst := filepath.Join(w.dataDir, "checkpoints", checkpointID)
	if err = os.Mkdir(tmp, 0700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err = copySaved(source, filepath.Join(tmp, "profile"), entries); err != nil {
		return nil, fail("checkpoint_failed", "Checkpoint could not be verified. The original profile was preserved.", 409)
	}
	copied, err := listFiles(filepath.Join(tmp, "profile"))
	if err != nil || !sameFiles(entries, copied) {
		return nil, fail("checkpoint_failed", "Checkpoint could not be verified. The original profile was preserved.", 409)
	}
	secret, err := w.store.Secret("profile", profileID)
	if err != nil {
		return nil, err
	}
	coverage := []string{"Profile identity and proxy configuration (proxy secret encrypted with this workspace key)", "Files in the stopped browser user-data directory; SHA-256 per file", "Cookies and origin storage present in those files; website acceptance is not guaranteed"}
	exclusions := []string{"Live JavaScript heap and in-flight requests", "Transient Chromium Singleton locks and DevTools port file", "OS keychain, hardware-bound credentials and cross-OS login portability", "External extension files and downloaded files outside the profile directory"}
	manifest := checkpointManifest{Format: "aperture-checkpoint", Version: 1, Profile: profile, CreatedAt: now(), Platform: runtime.GOOS, Architecture: runtime.GOARCH, Coverage: coverage, Exclusions: exclusions, Files: entries}
	if secret != "" {
		manifest.EncryptedProxy = &secret
	}
	for _, s := range sessions {
		if s.ProfileID == profileID {
			manifest.EngineVersion = &s.EngineVersion
			break
		}
	}
	bytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(tmp, "manifest.json"), bytes, 0600); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp, dst); err != nil {
		return nil, err
	}
	size := int64(len(bytes))
	for _, file := range entries {
		size += file.Bytes
	}
	record := domain.Checkpoint{ID: checkpointID, ProfileID: profileID, ProfileName: profile.Name, Engine: profile.Engine, CreatedAt: manifest.CreatedAt, Bytes: size, Integrity: hash(bytes), Coverage: coverage, Exclusions: exclusions}
	if err = w.store.Set("checkpoint", checkpointID, record, nil); err != nil {
		os.RemoveAll(dst)
		return nil, err
	}
	return &record, nil
}
func (w *Workspace) restore(id, name string, nameProvided bool) (*domain.Profile, error) {
	if nameProvided && (strings.TrimSpace(name) == "" || textLength(name) > 100) {
		return nil, fail("validation_error", "name must be nonblank and at most 100 characters.", 400)
	}
	var record domain.Checkpoint
	ok, err := w.store.Get("checkpoint", id, &record)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fail("checkpoint_not_found", "Checkpoint not found.", 404)
	}
	source := filepath.Join(w.dataDir, "checkpoints", id)
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	manifestPath := filepath.Join(source, "manifest.json")
	info, err = os.Lstat(manifestPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > 20_000_000 {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil || hash(raw) != record.Integrity {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	var manifest checkpointManifest
	if err = json.Unmarshal(raw, &manifest); err != nil || manifest.Format != "aperture-checkpoint" || manifest.Version != 1 {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	actual, err := listFiles(filepath.Join(source, "profile"))
	if err != nil || !sameFiles(manifest.Files, actual) {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	if !nameProvided {
		name = suffixedName(manifest.Profile.Name, " restored")
	}
	p := manifest.Profile
	p.ID = newID()
	p.Name = strings.TrimSpace(name)
	p.Disposable = false
	p.AllowUnattendedWrites = false
	p.CreatedAt = now()
	p.UpdatedAt = p.CreatedAt
	p.LastUsedAt = nil
	var proxy *domain.ProxyConfig
	if manifest.EncryptedProxy != nil {
		proxy = &domain.ProxyConfig{}
		if w.unseal(*manifest.EncryptedProxy, proxy) != nil {
			return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
		}
		proxy, err = normalizeProxy(proxy)
		if err != nil {
			return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
		}
	}
	if proxy != nil {
		p.Proxy = &domain.PublicProxy{Server: proxy.Server, HasUsername: proxy.Username != "", HasPassword: proxy.Password != ""}
	} else {
		p.Proxy = nil
	}
	if validateProfile(p) != nil {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	tmp := filepath.Join(w.dataDir, "profiles", "."+p.ID+".restore")
	dest := filepath.Join(w.dataDir, "profiles", p.ID)
	defer os.RemoveAll(tmp)
	if err = copySaved(filepath.Join(source, "profile"), tmp, manifest.Files); err != nil {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	copied, err := listFiles(tmp)
	if err != nil || !sameFiles(copied, manifest.Files) {
		return nil, fail("checkpoint_corrupt", "Checkpoint could not be restored or verified. Existing profiles and checkpoints were preserved.", 409)
	}
	if err = os.Rename(tmp, dest); err != nil {
		return nil, err
	}
	secret := ""
	if proxy != nil {
		secret, err = w.seal(proxy)
		if err != nil {
			os.RemoveAll(dest)
			return nil, err
		}
	}
	if err = w.store.Set("profile", p.ID, p, &secret); err != nil {
		os.RemoveAll(dest)
		return nil, err
	}
	return &p, nil
}
