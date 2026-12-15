package domain

import "fmt"

// EngineAvailability describes the selected build for one saved profile.
// Global engine status describes the default used by an unpinned new profile.
type EngineAvailability struct {
	Available bool    `json:"available"`
	Version   *string `json:"version"`
	Reason    string  `json:"reason,omitempty"`
}

func (engine EngineKind) Valid() bool {
	return engine == "chromium" || engine == "fingerprint" || engine == "native-fingerprint"
}

func (engine EngineKind) IsNative() bool {
	return engine == "chromium" || engine == "native-fingerprint"
}

// DescribeCanvasMode returns the truthful Canvas configuration summary for an engine.
func (engine EngineKind) DescribeCanvasMode(seed int) string {
	switch engine {
	case "native-fingerprint":
		return fmt.Sprintf("Seeded text variation (%d)", seed)
	case "fingerprint":
		return "Disabled on Linux worker (--disable-spoofing=canvas)"
	default:
		return "Host default"
	}
}
