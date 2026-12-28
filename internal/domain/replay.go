package domain

// CaptureReplay contains verified archive metadata and optional inert text for offline review.
type CaptureReplay struct {
	ArtifactID string                 `json:"artifactId"`
	CacheOnly  bool                   `json:"cacheOnly"`
	Variant    string                 `json:"variant,omitempty"`
	Entries    []CaptureReplayEntry   `json:"entries"`
	Document   *CaptureReplayDocument `json:"document,omitempty"`
}

type CaptureReplayEntry struct {
	URL       string `json:"url"`
	Resource  string `json:"resource"`
	MIMEType  string `json:"mimeType"`
	Bytes     int64  `json:"bytes"`
	Ambiguous bool   `json:"ambiguous"`
}

type CaptureReplayDocument struct {
	Record    CaptureRecord        `json:"record"`
	Blocks    []CaptureReplayBlock `json:"blocks"`
	Truncated bool                 `json:"truncated"`
}

// Text is displayed as literal text. Target is an archive key for capture.replay.
type CaptureReplayBlock struct {
	Kind   string         `json:"kind"`
	Text   string         `json:"text"`
	Target *CaptureLookup `json:"target,omitempty"`
}
