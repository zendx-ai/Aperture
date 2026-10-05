package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type Dependency struct {
	Ecosystem string   `json:"ecosystem"`
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Source    string   `json:"source"`
	Licenses  []string `json:"licenses"`
}

func Notices(destination string) error {
	if err := os.MkdirAll(destination, 0755); err != nil {
		return err
	}
	dependencies := []Dependency{}
	standard := Dependency{Ecosystem: "go", Name: "Go standard library", Version: runtime.Version(), Source: "https://go.dev/LICENSE"}
	standardRoot := runtime.GOROOT()
	if _, err := os.Stat(filepath.Join(standardRoot, "LICENSE")); os.IsNotExist(err) {
		standardRoot = filepath.Dir(standardRoot)
	}
	if err := collectLicenses(destination, standardRoot, &standard); err != nil {
		return err
	}
	dependencies = append(dependencies, standard)
	output, err := exec.Command("go", "list", "-deps", "-json", "./cmd/aperture-desktop").Output()
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	seen := map[string]bool{}

	for {
		var pkg struct {
			Module *struct {
				Path, Version, Dir string
				Main               bool
			}
		}
		err = decoder.Decode(&pkg)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if pkg.Module == nil || pkg.Module.Main || seen[pkg.Module.Path] {
			continue
		}
		module := pkg.Module
		seen[module.Path] = true
		dependency := Dependency{Ecosystem: "go", Name: module.Path, Version: module.Version, Source: "https://pkg.go.dev/" + module.Path + "@" + module.Version}
		if err = collectLicenses(destination, module.Dir, &dependency); err != nil {
			return err
		}
		dependencies = append(dependencies, dependency)
	}

	var lock struct {
		Packages map[string]struct {
			Version, Resolved string
			Dev               bool
		}
	}
	data, err := os.ReadFile("package-lock.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &lock); err != nil {
		return err
	}
	paths := []string{}
	for path, entry := range lock.Packages {
		if path != "" && !entry.Dev {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		entry := lock.Packages[path]
		name := strings.TrimPrefix(path, "node_modules/")
		dependency := Dependency{Ecosystem: "npm", Name: name, Version: entry.Version, Source: "https://www.npmjs.com/package/" + name + "/v/" + entry.Version}
		if err = collectLicenses(destination, path, &dependency); err != nil {
			return err
		}
		dependencies = append(dependencies, dependency)
	}
	return WriteJSON(filepath.Join(destination, "dependencies.json"), dependencies)
}
func collectLicenses(destination, source string, dependency *Dependency) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return fmt.Errorf("license source for %s unavailable: %w", dependency.Name, err)
	}
	safe := regexp.MustCompile(`[^a-zA-Z0-9._-]`).ReplaceAllString(dependency.Ecosystem+"-"+dependency.Name+"-"+dependency.Version, "_")
	for _, entry := range entries {
		upper := strings.ToUpper(entry.Name())
		if !entry.Type().IsRegular() || !(strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "LICENCE") || strings.HasPrefix(upper, "COPYING") || strings.HasPrefix(upper, "NOTICE")) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(source, entry.Name()))
		if err != nil {
			return err
		}
		name := safe + "-" + entry.Name()
		if err = os.WriteFile(filepath.Join(destination, name), data, 0644); err != nil {
			return err
		}
		dependency.Licenses = append(dependency.Licenses, name)
	}
	if len(dependency.Licenses) == 0 {
		return errors.New("no license text found for " + dependency.Name + "; resolve its distribution notice before packaging")
	}
	return nil
}
