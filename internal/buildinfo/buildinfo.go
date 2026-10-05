// Package buildinfo owns the product version and linker-injected build identity.
package buildinfo

import (
	_ "embed"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
)

//go:embed VERSION
var sourceVersion string

// Set by the build and package commands with linker flags.
var Version, Revision, BuiltAt, Dirty string

type Info struct {
	Version      string `json:"version"`
	Revision     string `json:"revision"`
	BuiltAt      string `json:"builtAt,omitempty"`
	Dirty        bool   `json:"dirty"`
	Platform     string `json:"platform"`
	GoVersion    string `json:"goVersion"`
	Distribution string `json:"distribution"`
}

var Current = sync.OnceValue(func() Info {
	version := Version
	if version == "" {
		version = strings.TrimSpace(sourceVersion)
	}
	revision := Revision
	dirty := Dirty == "true"
	if revision == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				switch setting.Key {
				case "vcs.revision":
					revision = setting.Value
				case "vcs.modified":
					dirty = setting.Value == "true"
				}
			}
		}
	}
	if revision == "" {
		revision = "unknown"
		dirty = true
	}
	return Info{Version: version, Revision: revision, BuiltAt: BuiltAt, Dirty: dirty, Platform: runtime.GOOS + "/" + runtime.GOARCH, GoVersion: runtime.Version(), Distribution: "local candidate; signing assessed separately"}
})
