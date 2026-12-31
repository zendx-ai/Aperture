package domain

// SyncGroup binds a leader session to follower sessions for semantic,
// staggered batch replay that preserves per-session leases and motor personas.
type SyncGroup struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	LeaderSessionID    string   `json:"leaderSessionId"`
	FollowerSessionIDs []string `json:"followerSessionIds"`
	MinDelayMS         int      `json:"minDelayMs"`
	MaxDelayMS         int      `json:"maxDelayMs"`
	AllowCrossOrigin   bool     `json:"allowCrossOrigin,omitempty"`
	Status             string   `json:"status"` // "active" | "paused"
	LastPauseReason    string   `json:"lastPauseReason,omitempty"`
	Sequence           int      `json:"sequence"`
	CreatedAt          string   `json:"createdAt"`
	UpdatedAt          string   `json:"updatedAt"`
}

// SyncSessionOutcome records the result for the leader or one follower in a dispatch.
type SyncSessionOutcome struct {
	SessionID   string `json:"sessionId"`
	Role        string `json:"role"` // "leader" | "follower"
	DelayMS     int    `json:"delayMs"`
	Status      string `json:"status"` // "succeeded" | "failed" | "skipped" | "paused"
	OperationID string `json:"operationId,omitempty"`
	Completed   int    `json:"completed"`
	Total       int    `json:"total"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
}

// SyncDispatchResult summarizes one synchronized semantic batch dispatch.
type SyncDispatchResult struct {
	GroupID     string               `json:"groupId"`
	Sequence    int                  `json:"sequence"`
	Status      string               `json:"status"` // "succeeded" | "paused" | "partial" | "failed"
	PauseReason string               `json:"pauseReason,omitempty"`
	Outcomes    []SyncSessionOutcome `json:"outcomes"`
}
