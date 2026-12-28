package domain

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const (
	CaptureBodyLimit      = 4 << 20
	CaptureTotalLimit     = 32 << 20
	CaptureRecordLimit    = 500
	CaptureArchiveLimit   = 48 << 20
	CaptureWorkspaceLimit = 256 << 20
	CaptureArtifactKind   = "response-evidence"
)

// CapturePolicy is session-local. The permission to export ends when control
// changes. An approved Run may also buffer eligible detail responses before closing a tab.
type CapturePolicy struct {
	Enabled                 bool     `json:"enabled"`
	CaptureBodies           string   `json:"captureBodies,omitempty"`
	IncludeResourceTypes    []string `json:"includeResourceTypes,omitempty"`
	ExcludeResourceTypes    []string `json:"excludeResourceTypes,omitempty"`
	IncludeMimeTypes        []string `json:"includeMimeTypes,omitempty"`
	MaxBodyBytesPerResponse int64    `json:"maxBodyBytesPerResponse,omitempty"`
	MaxTotalBytes           int64    `json:"maxTotalBytes,omitempty"`
	Variant                 string   `json:"variant,omitempty"`
}

var captureResources = []string{"document", "xhr", "fetch"}
var captureMIMEs = []string{"text/html", "text/plain", "text/csv", "application/json", "application/xml", "text/xml", "application/xhtml+xml"}
var captureVariant = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func NormalizeCapture(input *CapturePolicy, origins []string) (*CapturePolicy, error) {
	if input == nil {
		return nil, nil
	}
	if !input.Enabled || len(origins) == 0 {
		return nil, errors.New("capture requires enabled=true and explicit allowedOrigins")
	}
	for _, raw := range origins {
		u, err := url.Parse(raw)
		if err != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.ContainsAny(raw, "?#") {
			return nil, errors.New("capture requires exact HTTP origins")
		}
		if _, err := CanonicalOrigin(raw); err != nil {
			return nil, errors.New("capture requires exact HTTP origins")
		}
	}
	p := *input
	if p.CaptureBodies == "" {
		p.CaptureBodies = "none"
	}
	if p.CaptureBodies != "none" && p.CaptureBodies != "documents" && p.CaptureBodies != "all" {
		return nil, errors.New("captureBodies must be none, documents or all")
	}
	if p.MaxTotalBytes == 0 {
		p.MaxTotalBytes = 8 << 20
	}
	if p.MaxBodyBytesPerResponse == 0 {
		p.MaxBodyBytesPerResponse = min(1<<20, p.MaxTotalBytes)
	}
	if p.MaxBodyBytesPerResponse < 1 || p.MaxBodyBytesPerResponse > CaptureBodyLimit || p.MaxTotalBytes < p.MaxBodyBytesPerResponse || p.MaxTotalBytes > CaptureTotalLimit {
		return nil, fmt.Errorf("capture requires a positive per-response limit up to %d bytes and a total at least that large up to %d bytes", CaptureBodyLimit, CaptureTotalLimit)
	}
	if p.Variant != "" && !captureVariant.MatchString(p.Variant) {
		return nil, errors.New("choose a nonsecret variant of up to 48 letters, numbers, underscores or hyphens")
	}
	if !validCaptureFilter(p.IncludeResourceTypes, captureResources) || !validCaptureFilter(p.ExcludeResourceTypes, captureResources) || !validCaptureFilter(p.IncludeMimeTypes, captureMIMEs) {
		return nil, errors.New("use supported capture resource and MIME types without duplicates or empty lists")
	}
	for _, kind := range p.IncludeResourceTypes {
		if slices.Contains(p.ExcludeResourceTypes, kind) {
			return nil, errors.New("a capture resource cannot be both included and excluded")
		}
	}
	p.IncludeResourceTypes = slices.Clone(input.IncludeResourceTypes)
	p.ExcludeResourceTypes = slices.Clone(input.ExcludeResourceTypes)
	p.IncludeMimeTypes = slices.Clone(input.IncludeMimeTypes)
	return &p, nil
}

func validCaptureFilter(list, allowed []string) bool {
	if list != nil && (len(list) == 0 || len(list) > len(allowed)) {
		return false
	}
	for i, v := range list {
		if !slices.Contains(allowed, v) || slices.Contains(list[:i], v) {
			return false
		}
	}
	return true
}

func (p *CapturePolicy) AllowsResponse(resource, mime string) bool {
	return p != nil && p.Enabled && slices.Contains(captureResources, resource) && slices.Contains(captureMIMEs, mime) &&
		(len(p.IncludeResourceTypes) == 0 || slices.Contains(p.IncludeResourceTypes, resource)) &&
		!slices.Contains(p.ExcludeResourceTypes, resource) && (len(p.IncludeMimeTypes) == 0 || slices.Contains(p.IncludeMimeTypes, mime))
}

func (p *CapturePolicy) AllowsBody(resource, mime string) bool {
	return p.AllowsResponse(resource, mime) && (p.CaptureBodies == "all" || p.CaptureBodies == "documents" && resource == "document")
}

// CaptureURL never collapses a request with a query into a path-only key.
func CaptureURL(raw string) (string, error) {
	invalid := errors.New("capture requires a public HTTP URL without credentials, queries or fragments")
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#\\") || strings.Contains(strings.ToLower(raw), "[redacted") || PublicURL(raw) != raw {
		return "", invalid
	}
	origin, err := CanonicalOrigin(raw)
	if err != nil {
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", invalid
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return origin + path, nil
}

type CaptureStats struct {
	SessionID     string                    `json:"sessionId"`
	Enabled       bool                      `json:"enabled"`
	Requests      int                       `json:"requests"`
	DroppedBefore int64                     `json:"droppedBefore"`
	Totals        TransferTotals            `json:"totals"`
	ByPage        map[string]TransferTotals `json:"byPage"`
	ByResource    map[string]TransferTotals `json:"byResource"`
}

type CaptureRecord struct {
	RequestID       string `json:"requestId"`
	PageID          string `json:"pageId"`
	URL             string `json:"url"`
	Method          string `json:"method"`
	Resource        string `json:"resource"`
	Status          int    `json:"status"`
	MIMEType        string `json:"mimeType"`
	ContentEncoding string `json:"contentEncoding,omitempty"`
	FromCache       bool   `json:"fromCache"`
	StartedAt       string `json:"startedAt"`
	FinishedAt      string `json:"finishedAt,omitempty"`
	EncodedBytes    *int64 `json:"encodedBytes"`
	DecodedBytes    *int64 `json:"decodedBytes"`
	State           string `json:"state"`
	Reason          string `json:"reason,omitempty"`
	Representation  string `json:"representation,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	StoredBytes     int64  `json:"storedBytes,omitempty"`
}

// ResponseEvidence is private runtime output, never included in a state snapshot.
type ResponseEvidence struct {
	Stats     CaptureStats
	Records   []CaptureRecord
	Bodies    map[string][]byte
	Truncated bool
}

type CaptureRuntime interface {
	CaptureEvidence(ctx context.Context, sessionID string, export bool) (*ResponseEvidence, error)
}

// RunCapture is an optional, worker-local buffer for approved detail tabs.
// Only a final export under the original grant can publish its contents.
type RunCapture interface {
	RetainPage(ctx context.Context, pageID string)
	Evidence(ctx context.Context) (*ResponseEvidence, error)
	Close()
}

type RunCaptureRuntime interface {
	NewRunCapture(sessionID string) RunCapture
}

// IsOfflineCapture identifies reads that must never refresh a live session.
func IsOfflineCapture(kind string) bool {
	return kind == "capture.lookup" || kind == "capture.replay"
}

type CaptureLookup struct {
	Method   string `json:"method"`
	URL      string `json:"url"`
	Resource string `json:"resource"`
	Variant  string `json:"variant,omitempty"`
}

func (q CaptureLookup) Normalize() (CaptureLookup, error) {
	if q.Method != "GET" || !slices.Contains(captureResources, q.Resource) || (q.Variant != "" && !captureVariant.MatchString(q.Variant)) {
		return q, errors.New("provide GET, an exact public URL, document, xhr or fetch and the original variant")
	}
	var err error
	q.URL, err = CaptureURL(q.URL)
	return q, err
}

type CapturedResponse struct {
	Record     CaptureRecord `json:"record"`
	BodyBase64 string        `json:"bodyBase64"`
}

type CaptureSummary struct {
	Stats        CaptureStats   `json:"stats"`
	Records      int            `json:"records"`
	Complete     int            `json:"complete"`
	UniqueBodies int            `json:"uniqueBodies"`
	StoredBytes  int64          `json:"storedBytes"`
	Truncated    bool           `json:"truncated"`
	Reasons      map[string]int `json:"reasons"`
}
