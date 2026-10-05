package domain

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
