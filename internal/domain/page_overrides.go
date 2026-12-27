package domain

// PageOverrideInput acts only on test sources already seen by this session.
// Content is request-private and is never part of the saved profile.
type PageOverrideInput struct {
	Operation string  `json:"operation"`
	SourceID  string  `json:"sourceId,omitempty"`
	PreviewID string  `json:"previewId,omitempty"`
	Mode      string  `json:"mode,omitempty"`
	Find      string  `json:"find,omitempty"`
	Content   *string `json:"content,omitempty"`
}

const MaxOverrideBytes = 128 << 10

type OverrideResource struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Resource string `json:"resource"`
	Bytes    int    `json:"bytes"`
	State    string `json:"state"`
	Enabled  bool   `json:"enabled"`
	Applied  int    `json:"applied"`
}

type OverridePreview struct {
	ID        string `json:"id"`
	SourceID  string `json:"sourceId"`
	Mode      string `json:"mode"`
	Matches   int    `json:"matches"`
	Before    string `json:"before"`
	After     string `json:"after"`
	ExpiresAt string `json:"expiresAt"`
}

type PageOverrideResult struct {
	Generation int                `json:"-"`
	Original   *string            `json:"original,omitempty"`
	Active     *string            `json:"active,omitempty"`
	Origin     string             `json:"origin"`
	Resources  []OverrideResource `json:"resources"`
	Preview    *OverridePreview   `json:"preview,omitempty"`
	Full       bool               `json:"full,omitempty"`
}
