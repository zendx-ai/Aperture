package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
)

type SourceFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Mode   uint32 `json:"originalMode"`
}
type SourceSnapshot struct {
	SchemaVersion int            `json:"schemaVersion"`
	Build         buildinfo.Info `json:"build"`
	SHA256        string         `json:"sha256"`
	Files         []SourceFile   `json:"files"`
}

func SourceSnapshotPath(app string) string { return strings.TrimSuffix(app, ".app") + ".source" }
func sourceAllowed(path string) bool {
	if path == "" || filepath.IsAbs(path) || filepath.ToSlash(filepath.Clean(path)) != path {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		switch part {
		case ".data", ".references", ".scratch", ".impeccable", "node_modules", ".git", "graft", "artifacts", "test-results", "playwright-report":
			return false
		}
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".log", ".sqlite", ".db", ".webm", ".wav", ".aiff", ".mp3", ".m4a", ".mp4", ".mov", ".har", ".trace", ".zip", ".tar", ".gz", ".dmg", ".bin", ".pem", ".key":
		return false
	}
	switch filepath.Base(path) {
	case "agent-token", "agent-tokens.json", "workspace-key":
		return false
	}
	// Build, verification and maintained documentation inputs. Private work,
	// downloaded engines, recordings and generated research are never swept in.
	for _, prefix := range []string{"internal/", "desktop/", "cmd/", "src/", "scripts/", "docker/", "tests/", ".github/", "docs/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	if strings.HasPrefix(path, "engine/") {
		if strings.HasPrefix(path, "engine/tools/testdata/") {
			return true
		}
		switch filepath.Ext(path) {
		case ".go", ".m", ".mm", ".h", ".c", ".cc", ".cpp", ".ts", ".tsx", ".js", ".mjs", ".json", ".md", ".sh", ".patch", ".txt", ".yml", ".yaml", ".toml", ".py", ".gn":
			return true
		}
		return false
	}
	if strings.HasPrefix(path, ".agents/") {
		return slices.Contains(buildinfo.ShippedSkills(), path)
	}
	switch path {
	case "LICENSE", "go.mod", "go.sum", "package.json", "package-lock.json", "vite.config.ts", "tsconfig.json", "playwright.config.ts", "index.html", "THIRD_PARTY_NOTICES.md", "README.md", "PRODUCT.md", "DESIGN.md", "CONTEXT.md", "AGENTS.md", ".gitignore":
		return true
	}
	return false
}
func workingSource() ([]SourceFile, error) {
	output, err := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "-z").Output()
	if err != nil {
		return nil, err
	}
	paths := []string{}
	seen := map[string]bool{}
	for _, path := range strings.Split(string(output), "\x00") {
		if sourceAllowed(path) && !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	files := make([]SourceFile, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("build source is not a regular file: %s", path)
		}
		hash, err := Hash(path)
		if err != nil {
			return nil, err
		}
		files = append(files, SourceFile{Path: path, SHA256: hash, Bytes: info.Size(), Mode: uint32(info.Mode().Perm())})
	}
	return files, nil
}
func sourceDigest(files []SourceFile) string {
	sum := sha256.New()
	for _, file := range files {
		fmt.Fprintf(sum, "%s\x00%d\x00%o\x00%s\n", file.Path, file.Bytes, file.Mode, file.SHA256)
	}
	return hex.EncodeToString(sum.Sum(nil))
}
func SourceHash() (string, error) {
	files, err := workingSource()
	if err != nil {
		return "", err
	}
	return sourceDigest(files), nil
}

// CaptureSource retains exact allowlisted inputs without requiring a commit of
// unrelated work. Callers stage this privately before publishing the candidate.
func CaptureSource(destination string, build buildinfo.Info, expected string) error {
	files, err := workingSource()
	if err != nil {
		return err
	}
	if len(files) == 0 || sourceDigest(files) != expected {
		return fmt.Errorf("source changed before snapshot capture")
	}
	if err = os.Mkdir(destination, 0700); err != nil {
		return err
	}
	for _, file := range files {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != file.SHA256 || int64(len(data)) != file.Bytes {
			return fmt.Errorf("source changed during snapshot capture: %s", file.Path)
		}
		target := filepath.Join(destination, filepath.FromSlash(file.Path))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(target, data, 0600); err != nil {
			return err
		}
	}
	snapshot := SourceSnapshot{SchemaVersion: 1, Build: build, SHA256: expected, Files: files}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(destination, "source.json"), append(data, '\n'), 0600); err != nil {
		return err
	}
	return VerifySourceSnapshot(destination, expected, build)
}
func ReadSourceSnapshot(path string) (SourceSnapshot, error) {
	var snapshot SourceSnapshot
	rootInfo, err := os.Lstat(path)
	if err != nil {
		return snapshot, err
	}
	if !rootInfo.IsDir() || rootInfo.Mode().Perm() != 0700 {
		return snapshot, fmt.Errorf("source snapshot must be a private regular directory")
	}
	metadataPath := filepath.Join(path, "source.json")
	metadataInfo, err := os.Lstat(metadataPath)
	if err != nil {
		return snapshot, err
	}
	if !metadataInfo.Mode().IsRegular() || metadataInfo.Mode().Perm() != 0600 {
		return snapshot, fmt.Errorf("source snapshot metadata must be a private regular file")
	}
	file, err := os.Open(metadataPath)
	if err != nil {
		return snapshot, err
	}
	defer file.Close()
	if err = domain.DecodeStrict(io.LimitReader(file, 4<<20), &snapshot); err != nil {
		if errors.Is(err, domain.ErrTrailingJSON) {
			return snapshot, fmt.Errorf("source metadata must contain one object")
		}
		return snapshot, err
	}
	return snapshot, nil
}
func VerifySourceSnapshot(root, expected string, build buildinfo.Info) error {
	snapshot, err := ReadSourceSnapshot(root)
	if err != nil {
		return err
	}
	if snapshot.SchemaVersion != 1 || snapshot.SHA256 != expected || snapshot.Build != build || len(snapshot.Files) == 0 {
		return fmt.Errorf("source snapshot metadata does not identify this candidate")
	}
	known := map[string]bool{"source.json": true}
	directories := map[string]bool{".": true}
	previous := ""
	for _, file := range snapshot.Files {
		if !sourceAllowed(file.Path) || file.Path <= previous || known[file.Path] {
			return fmt.Errorf("invalid source snapshot inventory")
		}
		previous = file.Path
		known[file.Path] = true
		for parent := filepath.ToSlash(filepath.Dir(file.Path)); parent != "."; parent = filepath.ToSlash(filepath.Dir(parent)) {
			directories[parent] = true
		}
		path := filepath.Join(root, filepath.FromSlash(file.Path))
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != file.Bytes {
			return fmt.Errorf("source snapshot file changed: %s", file.Path)
		}
		hash, err := Hash(path)
		if err != nil {
			return err
		}
		if hash != file.SHA256 {
			return fmt.Errorf("source snapshot file changed: %s", file.Path)
		}
	}
	if sourceDigest(snapshot.Files) != expected {
		return fmt.Errorf("source snapshot hash does not match the candidate")
	}
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			if !directories[filepath.ToSlash(rel)] {
				return fmt.Errorf("unexpected source snapshot directory: %s", rel)
			}
			if info.Mode().Perm() != 0700 {
				return fmt.Errorf("source snapshot directories must be private")
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() || info.Mode().Perm() != 0600 || !known[filepath.ToSlash(rel)] {
			return fmt.Errorf("unexpected or exposed source snapshot file: %s", rel)
		}
		return nil
	})
}

func VerifyCandidateSource(app string, manifest Manifest) error {
	if manifest.SourceSnapshot != filepath.Base(SourceSnapshotPath(app)) {
		return fmt.Errorf("candidate does not identify its private source snapshot")
	}
	return VerifySourceSnapshot(SourceSnapshotPath(app), manifest.SourceSHA256, manifest.Build)
}

// RestoreSource writes only verified inventory paths into a new private
// directory. Original modes are restored so executable build inputs survive.
func RestoreSource(snapshotRoot, destination string, expected string, build buildinfo.Info) error {
	if err := VerifySourceSnapshot(snapshotRoot, expected, build); err != nil {
		return err
	}
	snapshot, err := ReadSourceSnapshot(snapshotRoot)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	if err = os.Mkdir(destination, 0700); err != nil {
		return err
	}
	for _, file := range snapshot.Files {
		data, err := os.ReadFile(filepath.Join(snapshotRoot, filepath.FromSlash(file.Path)))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != file.SHA256 {
			return fmt.Errorf("source changed while restoring: %s", file.Path)
		}
		target := filepath.Join(destination, filepath.FromSlash(file.Path))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(target, data, os.FileMode(file.Mode)); err != nil {
			return err
		}
		if err = os.Chmod(target, os.FileMode(file.Mode)); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(destination, "aperture-source.json"), append(data, '\n'), 0600)
}
