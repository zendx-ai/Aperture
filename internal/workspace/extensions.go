package workspace

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"aperture/internal/domain"
)

const maxExtFileBytes = 16 << 20
const maxManifestBytes = 2 << 20

type chromePrefExtension struct {
	Path     string `json:"path"`
	State    *int   `json:"state"`
	Location int    `json:"location"`
	Manifest *struct {
		Name          string `json:"name"`
		Version       string `json:"version"`
		DefaultLocale string `json:"default_locale"`
	} `json:"manifest"`
}

func readInstalledExtensions(profileDir string) []domain.ExtensionInfo {
	settings := readExtensionPreferences(profileDir)
	if len(settings) == 0 {
		return []domain.ExtensionInfo{}
	}

	extRoot := filepath.Join(profileDir, "Default", "Extensions")
	rootInfo, rootErr := os.Lstat(extRoot)
	hasExtRoot := rootErr == nil && rootInfo.IsDir() && rootInfo.Mode()&os.ModeSymlink == 0

	out := make([]domain.ExtensionInfo, 0, len(settings))
	for id, cfg := range settings {
		if !validExtComponent(id) {
			continue
		}
		var enabled *bool
		if cfg.State != nil {
			v := *cfg.State == 1
			enabled = &v
		}
		source := extensionLocationLabel(cfg.Location)
		version := ""
		if cfg.Manifest != nil && validExtComponent(cfg.Manifest.Version) {
			version = cfg.Manifest.Version
		}
		if relVer := extensionVersionFromPath(id, cfg.Path); relVer != "" {
			version = relVer
		}
		name := id
		if cfg.Manifest != nil && strings.TrimSpace(cfg.Manifest.Name) != "" {
			name = strings.TrimSpace(cfg.Manifest.Name)
		}

		if hasExtRoot && version != "" {
			verDir := filepath.Join(extRoot, id, version)
			if st, err := os.Lstat(verDir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
				manifestPath := filepath.Join(verDir, "manifest.json")
				if raw, err := readRegularBounded(manifestPath, maxManifestBytes); err == nil {
					var mf struct {
						Name          string `json:"name"`
						Version       string `json:"version"`
						DefaultLocale string `json:"default_locale"`
					}
					if json.Unmarshal(raw, &mf) == nil {
						if mf.Version != "" {
							version = mf.Version
						}
						if mf.Name != "" {
							name = resolveExtensionMessage(verDir, mf.Name, mf.DefaultLocale)
						}
					}
				}
			}
		}

		out = append(out, domain.ExtensionInfo{
			ID:      id,
			Name:    name,
			Version: version,
			Enabled: enabled,
			Source:  source,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func readExtensionPreferences(profileDir string) map[string]chromePrefExtension {
	merged := map[string]chromePrefExtension{}
	for _, filename := range []string{"Secure Preferences", "Preferences"} {
		path := filepath.Join(profileDir, "Default", filename)
		raw, err := readRegularBounded(path, maxExtFileBytes)
		if err != nil {
			continue
		}
		var doc struct {
			Extensions struct {
				Settings map[string]chromePrefExtension `json:"settings"`
			} `json:"extensions"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for id, cfg := range doc.Extensions.Settings {
			if _, exists := merged[id]; !exists {
				merged[id] = cfg
			}
		}
	}
	return merged
}

func readRegularBounded(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit+1))
}

func validExtComponent(part string) bool {
	return part != "" && part != "." && part != ".." && !strings.ContainsAny(part, `/\`)
}

func extensionVersionFromPath(id, rawPath string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(rawPath), `\`, `/`)
	norm = strings.Trim(norm, "/")
	if norm == "" {
		return ""
	}
	parts := strings.Split(norm, "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == id && validExtComponent(parts[i+1]) {
			return parts[i+1]
		}
	}
	last := parts[len(parts)-1]
	if validExtComponent(last) && last != id {
		return last
	}
	return ""
}

func resolveExtensionMessage(verDir, rawName, defaultLocale string) string {
	if !strings.HasPrefix(rawName, "__MSG_") || !strings.HasSuffix(rawName, "__") {
		return rawName
	}
	msgKey := strings.TrimSuffix(strings.TrimPrefix(rawName, "__MSG_"), "__")
	if msgKey == "" {
		return rawName
	}
	localesRoot := filepath.Join(verDir, "_locales")
	candidates := make([]string, 0, 4)
	for _, loc := range []string{defaultLocale, "en", "en_US"} {
		loc = strings.TrimSpace(loc)
		if validExtComponent(loc) {
			candidates = append(candidates, loc)
		}
	}
	if entries, err := os.ReadDir(localesRoot); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && validExtComponent(entry.Name()) {
				candidates = append(candidates, entry.Name())
			}
		}
	}
	seen := map[string]bool{}
	for _, loc := range candidates {
		if seen[loc] {
			continue
		}
		seen[loc] = true
		msgPath := filepath.Join(localesRoot, loc, "messages.json")
		raw, err := readRegularBounded(msgPath, maxManifestBytes)
		if err != nil {
			continue
		}
		var msgs map[string]struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &msgs) != nil {
			continue
		}
		for k, v := range msgs {
			if strings.EqualFold(k, msgKey) && v.Message != "" {
				return v.Message
			}
		}
	}
	return rawName
}

func extensionLocationLabel(loc int) string {
	switch loc {
	case 1:
		return "internal"
	case 2, 3, 6, 7, 10:
		return "external"
	case 4:
		return "unpacked"
	case 5, 8:
		return "component"
	default:
		return "preferences"
	}
}
