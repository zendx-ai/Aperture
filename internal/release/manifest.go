// Package release builds and verifies exact local release candidates.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"aperture/internal/buildinfo"
)

type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
	Mode   uint32 `json:"mode"`
}
type Manifest struct {
	SchemaVersion      int            `json:"schemaVersion"`
	Build              buildinfo.Info `json:"build"`
	MinimumOS          string         `json:"minimumOS"`
	Qualification      string         `json:"qualification"`
	SupportedPlatforms []string       `json:"supportedPlatforms"`
	SourceSnapshot     string         `json:"sourceSnapshot"`
	SourceSHA256       string         `json:"sourceSHA256"`
	Files              []File         `json:"files"`
}

func Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
func Inventory(root string, build buildinfo.Info) (Manifest, error) {
	result := Manifest{SchemaVersion: 1, Build: build, MinimumOS: "macOS 15.0", Qualification: "unsigned developer candidate; distribution gates required", SupportedPlatforms: []string{"darwin/amd64"}, Files: []File{}}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("candidate contains non-regular file %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		hash, err := Hash(path)
		if err != nil {
			return err
		}
		result.Files = append(result.Files, File{Path: filepath.ToSlash(rel), SHA256: hash, Bytes: info.Size(), Mode: uint32(info.Mode().Perm())})
		return nil
	})
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	return result, err
}
func Verify(root string, manifest Manifest) error {
	if manifest.SchemaVersion != 1 || len(manifest.Files) == 0 {
		return errors.New("missing or unsupported candidate inventory")
	}
	actual, err := Inventory(root, manifest.Build)
	if err != nil {
		return err
	}
	if len(actual.Files) != len(manifest.Files) {
		return errors.New("candidate file inventory changed")
	}
	for i, file := range actual.Files {
		if file != manifest.Files[i] {
			return fmt.Errorf("candidate file changed: %s", file.Path)
		}
	}
	return nil
}
func ManifestPath(root string) string { return strings.TrimSuffix(root, ".app") + ".manifest.json" }
func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0644)
}
func ReadManifest(root string) (Manifest, error) {
	var manifest Manifest
	data, err := os.ReadFile(ManifestPath(root))
	if err != nil {
		return manifest, err
	}
	err = json.Unmarshal(data, &manifest)
	return manifest, err
}
