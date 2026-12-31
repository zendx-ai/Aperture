package domain

// FetchInput is a lightweight same-origin browser-context request. It uses the
// profile's live cookies, proxy and fingerprint without rendering a document.
type FetchInput struct {
	Cache string `json:"cache,omitempty"`
	// Partition is derived by the workspace, never accepted from the caller.
	Partition [32]byte          `json:"-"`
	URL       string            `json:"url"`
	Method    string            `json:"method,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      string            `json:"body,omitempty"`
	TimeoutMS *int              `json:"timeoutMs,omitempty"`
	MaxBytes  *int              `json:"maxBytes,omitempty"`
}

type FetchResult struct {
	ControlGeneration *int              `json:"-"`
	NetworkStatus     int               `json:"networkStatus,omitempty"`
	CacheStatus       string            `json:"cacheStatus,omitempty"`
	ContentEncoding   string            `json:"contentEncoding,omitempty"`
	EncodedBytes      *int64            `json:"encodedBytes,omitempty"`
	SavedBytes        int64             `json:"savedBytes,omitempty"`
	URL               string            `json:"url"`
	Status            int               `json:"status"`
	Headers           map[string]string `json:"headers,omitempty"`
	Body              string            `json:"body"`
	Bytes             int               `json:"bytes"`
	Truncated         bool              `json:"truncated,omitempty"`
	DurationMS        int               `json:"durationMs"`
}

// PublicCacheStats contains workspace totals only. It must not identify any
// profile, controller, resource, route, credential or individual request.
type PublicCacheStats struct {
	Requests       int64   `json:"requests"`
	Hits           int64   `json:"hits"`
	Misses         int64   `json:"misses"`
	Revalidated    int64   `json:"revalidated"`
	Stale          int64   `json:"stale"`
	Coalesced      int64   `json:"coalesced"`
	Bypassed       int64   `json:"bypassed"`
	Errors         int64   `json:"errors"`
	Evictions      int64   `json:"evictions"`
	HitRate        float64 `json:"hitRate"`
	SavedBytes     int64   `json:"savedBytes"`
	UnknownSavings int64   `json:"unknownSavings"`
	Entries        int     `json:"entries"`
	StoredBytes    int     `json:"storedBytes"`
	InFlight       int     `json:"inFlight"`
}
