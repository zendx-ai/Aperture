package domain

// Schedule triggers a pinned Task revision against its reviewed profile using
// an RFC 5545 RRULE subset in an IANA timezone with deterministic jitter.
type Schedule struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	TaskID          string           `json:"taskId"`
	TaskRevision    int              `json:"taskRevision"`
	ExpectedProfile *ExpectedProfile `json:"expectedProfile,omitempty"`
	RRule           string           `json:"rrule"`
	Timezone        string           `json:"timezone"`
	JitterSeconds   int              `json:"jitterSeconds"`
	MissedRunPolicy string           `json:"missedRunPolicy"` // "skip" | "run-once" | "catch-up-latest"
	Enabled         bool             `json:"enabled"`
	NextRunAt       *string          `json:"nextRunAt,omitempty"`
	LastRunAt       *string          `json:"lastRunAt,omitempty"`
	LastRunID       string           `json:"lastRunId,omitempty"`
	LastStatus      string           `json:"lastStatus,omitempty"`
	LastSkipReason  string           `json:"lastSkipReason,omitempty"`
	RunCount        int              `json:"runCount,omitempty"`
	CreatedAt       string           `json:"createdAt"`
	UpdatedAt       string           `json:"updatedAt"`
}
