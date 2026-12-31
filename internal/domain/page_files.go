package domain

import "strings"

// FileEvidence stays in the bounded, private diagnostic buffer. No headers,
// credentials, bodies or network request URLs are duplicated here.
type FileEvidence struct {
	ContentKind      string
	ContentEncoding  string // Allowlisted response metadata; empty means unavailable.
	ChunkLossAtStart uint64
	DecisionEpoch    uint64
	HTTP             bool
	Loader           string
	Decision         LoadingDecision
	DirectBytes      int64
	Delivered        int64
	HasBody          bool
	HasTransfer      bool
	Cached           bool
	ServiceWorker    bool
	Redirect         bool
	Declared         *int64
	Capture          *FileCaptureEvidence
}

// FileCaptureEvidence records only correlation and public-response checks.
type FileCaptureEvidence struct {
	TargetSession, Loader                              string
	Candidate, PublicRequest, RedirectChain, Ambiguous bool
	ResponseSeen, PublicResponse, ExpectsExtra         bool
	MIME, Encoding                                     string
	Extra                                              FileCaptureExtra
}

// FileCaptureExtra is a reduced proof from Chromium's actual network events.
type FileCaptureExtra struct {
	RequestSeen, RequestPublic, ResponseSeen, ResponsePublic, Ambiguous bool
	Mode, MIME, Encoding                                                string
}

type PageFile struct {
	ContentKind string `json:"contentKind,omitempty"`
	// ContentEncoding is an observed network response coding, or unknown for an
	// unsupported coding. Omitted metadata must not be interpreted as identity.
	ContentEncoding string        `json:"contentEncoding,omitempty"`
	ID              int64         `json:"id"`
	URL             string        `json:"url"`
	Resource        string        `json:"resource"`
	Method          string        `json:"method"`
	Status          int           `json:"status,omitempty"`
	Outcome         string        `json:"outcome"`
	Rule            int           `json:"rule,omitempty"`
	TransferBytes   *int64        `json:"transferBytes"`
	BodyBytes       *int64        `json:"bodyBytes"`
	DirectBytes     *int64        `json:"directBytes,omitempty"`
	DeclaredBytes   *int64        `json:"declaredBytes,omitempty"`
	BlockRule       *ResourceRule `json:"blockRule,omitempty"`
	InFlight        bool          `json:"-"` // An unconfirmed local response can still be in flight.
}

func (f PageFile) Pending() bool {
	return f.InFlight || f.Outcome == "pending"
}

type EncodedTransferTotals struct {
	KnownBytes           int64 `json:"knownBytes"` // Lower bound when Complete is false.
	KnownCount           int   `json:"knownCount"`
	PendingCount         int   `json:"pendingCount"`
	UnknownFinishedCount int   `json:"unknownFinishedCount"`
	Complete             bool  `json:"complete"`
}

type DecodedTransferTotals struct {
	MeasuredBytes int64 `json:"measuredBytes"`
	MeasuredCount int   `json:"measuredCount"`
	UnknownCount  int   `json:"unknownCount"`
}

// TotalEncodedBytes is the single billing contract for a files snapshot.
// Known/LowerBound are identical byte counts; Pending and Unknown count
// requests that cannot be included in an exact total yet.
type TotalEncodedBytes struct {
	Known      int64 `json:"known"`
	LowerBound int64 `json:"lowerBound"`
	Pending    int   `json:"pending"`
	Unknown    int   `json:"unknown"`
	Complete   bool  `json:"complete"`
}

type TransferTotals struct {
	Encoded          EncodedTransferTotals `json:"encoded"`
	Decoded          DecodedTransferTotals `json:"decoded"`
	BlockedCount      int                   `json:"blockedCount"`
	PlaceholderCount  int                   `json:"placeholderCount"`
	DirectStaticCount int                   `json:"directStaticCount,omitempty"`
	DirectStaticBytes int64                 `json:"directStaticBytes,omitempty"`
	CacheCount        int                   `json:"cacheCount"`
	FailedCount       int                   `json:"failedCount"`
}

func (t *TransferTotals) Add(row PageFile) {
	t.Encoded.Complete = false
	switch {
	case row.Pending():
		t.Encoded.PendingCount++
	case row.TransferBytes != nil:
		t.Encoded.KnownBytes += *row.TransferBytes
		t.Encoded.KnownCount++
	default:
		t.Encoded.UnknownFinishedCount++
	}
	if row.BodyBytes == nil {
		t.Decoded.UnknownCount++
	} else {
		t.Decoded.MeasuredBytes += *row.BodyBytes
		t.Decoded.MeasuredCount++
	}
	switch row.Outcome {
	case "blocked":
		t.BlockedCount++
	case "placeholder":
		t.PlaceholderCount++
	case "direct":
		t.DirectStaticCount++
		if row.DirectBytes != nil {
			t.DirectStaticBytes += *row.DirectBytes
		}
	case "cached":
		t.CacheCount++
	case "failed":
		t.FailedCount++
	}
}

// Complete finalizes the encoded coverage after all rows have been added.
// Dropped evidence may have matched any resource or search filter.
func (t *TransferTotals) Complete(droppedBefore int64) {
	t.Encoded.Complete = droppedBefore == 0 && t.Encoded.PendingCount == 0 && t.Encoded.UnknownFinishedCount == 0
}

type PageFilesWait struct {
	Settled  bool `json:"settled"`
	TimedOut bool `json:"timedOut"`
}

type PageFiles struct {
	ByContentKind      map[string]TransferTotals `json:"byContentKind"`
	ByHTTPStatus       map[string]TransferTotals `json:"byHttpStatus"`
	PageID             string                    `json:"pageId"`
	Revision           int                       `json:"revision"`
	URL                string                    `json:"url"`
	Site               string                    `json:"site"`
	Total              int                       `json:"total"`
	Matched            int                       `json:"matched"`
	KnownTransferBytes int64                     `json:"knownTransferBytes"`
	UnknownTransfers   int                       `json:"unknownTransfers"`
	DroppedBefore      int64                     `json:"droppedBefore"`
	DroppedEvents      int64                     `json:"droppedEvents"`
	Redaction          string                    `json:"redaction,omitempty"`
	Totals             TransferTotals            `json:"totals"`
	TotalEncodedBytes  TotalEncodedBytes         `json:"totalEncodedBytes"`
	ByResource         map[string]TransferTotals `json:"byResource"`
	// ByContentEncoding covers all matches; unknown also includes unavailable metadata.
	ByContentEncoding map[string]TransferTotals `json:"byContentEncoding"`
	Truncated         bool                      `json:"truncated"`
	Wait              *PageFilesWait            `json:"wait,omitempty"`
	Items             []PageFile                `json:"items"`
	DocumentLoader    string                    `json:"-"`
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
