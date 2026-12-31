package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// EngineAvailability describes the selected build for one saved profile.
// Global engine status describes the default used by an unpinned new profile.
type EngineAvailability struct {
	Available bool    `json:"available"`
	Version   *string `json:"version"`
	Reason    string  `json:"reason,omitempty"`
}

func (engine EngineKind) Valid() bool {
	_, ok := LookupEngine(engine)
	return ok
}

func (engine EngineKind) IsNative() bool {
	desc, ok := LookupEngine(engine)
	return ok && desc.IsNative
}

// DescribeCanvasMode returns the truthful Canvas configuration summary for an engine.
func (engine EngineKind) DescribeCanvasMode(seed int) string {
	switch engine {
	case EngineLinuxWorker:
		return "Disabled on Linux worker (--disable-spoofing=canvas); other upstream fingerprint-chromium patches remain unverified"
	case EngineChromiumPersona:
		return fmt.Sprintf("Draw-time invariant Canvas (persona-chromium, seed %d)", seed)
	case EngineAndroidDevice:
		return "Real Android hardware Canvas"
	default:
		return "Host default"
	}
}

func engineVersionNumber(version string) string {
	v := strings.TrimSpace(version)
	for _, prefix := range []string{"Chrome/", "Chromium/", "Google Chrome ", "Chromium "} {
		v = strings.TrimPrefix(v, prefix)
	}
	return v
}

func parseEngineMajor(version string) (int, bool) {
	majorStr, _, _ := strings.Cut(engineVersionNumber(version), ".")
	if majorStr == "" {
		return 0, false
	}
	major, err := strconv.Atoi(majorStr)
	if err != nil || major <= 0 {
		return 0, false
	}
	return major, true
}

// EngineStalenessWarning reports when a pinned browser engine trails a newer
// reference Chrome major version on this host.
func EngineStalenessWarning(engineVersion, referenceVersion string) string {
	engMajor, okEng := parseEngineMajor(engineVersion)
	refMajor, okRef := parseEngineMajor(referenceVersion)
	if !okEng || !okRef || refMajor <= engMajor {
		return ""
	}
	diff := refMajor - engMajor
	unit := "major versions"
	if diff == 1 {
		unit = "major version"
	}
	return fmt.Sprintf("Engine %s trails installed Chrome %s by %d %s (rebase recommended for security and protocol currency).", strings.TrimSpace(engineVersion), engineVersionNumber(referenceVersion), diff, unit)
}
