package domain

import "strings"

// FileEvidence stays in the bounded, private diagnostic buffer. No headers,
// credentials, bodies or network request URLs are duplicated here.
type FileEvidence struct {
	ChunkLossAtStart uint64
	DecisionEpoch    uint64
	HTTP             bool
	Loader           string
	Decision         LoadingDecision
	Delivered        int64
	HasBody          bool
	HasTransfer      bool
	Cached           bool
	ServiceWorker    bool
	Redirect         bool
	Declared         *int64
}

type PageFile struct {
	ID            int64         `json:"id"`
	URL           string        `json:"url"`
	Resource      string        `json:"resource"`
	Method        string        `json:"method"`
	Status        int           `json:"status,omitempty"`
	Outcome       string        `json:"outcome"`
	Rule          int           `json:"rule,omitempty"`
	TransferBytes *int64        `json:"transferBytes"`
	BodyBytes     *int64        `json:"bodyBytes"`
	DeclaredBytes *int64        `json:"declaredBytes,omitempty"`
	BlockRule     *ResourceRule `json:"blockRule,omitempty"`
}

type PageFiles struct {
	PageID             string     `json:"pageId"`
	Revision           int        `json:"revision"`
	URL                string     `json:"url"`
	Site               string     `json:"site"`
	Total              int        `json:"total"`
	Matched            int        `json:"matched"`
	KnownTransferBytes int64      `json:"knownTransferBytes"`
	UnknownTransfers   int        `json:"unknownTransfers"`
	DroppedBefore      int64      `json:"droppedBefore"`
	Redaction          string     `json:"redaction,omitempty"`
	Items              []PageFile `json:"items"`
}

// A suggested rule always covers one literal URL on one website. Never turn
// an observed star into a wildcard or generate rules from shortened text.
func (f PageFile) SuggestBlock(site string) *ResourceRule {
	if site == "" || f.Method != "GET" || !validResource(f.Resource) || strings.ContainsAny(f.URL, "*?#") || strings.Contains(strings.ToLower(f.URL), "redacted") {
		return nil
	}
	rule := ResourceRule{Site: &site, Resource: resourceGroup(f.Resource), Pattern: f.URL, Action: "block"}
	if _, err := compileResource(rule); err != nil {
		return nil
	}
	return &rule
}
