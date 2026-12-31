package domain

// SessionHealth is a non-mutating runtime and navigation-health snapshot.
// LastGoodPage is restricted to the sanitized origin/path and title.
type SessionHealth struct {
	SessionID        string      `json:"sessionId"`
	ProfileID        string      `json:"profileId,omitempty"`
	Status           string      `json:"status"`
	Healthy          bool        `json:"healthy"`
	RuntimeReachable bool        `json:"runtimeReachable"`
	Recommendation   string      `json:"recommendation"`
	Recoverable      bool        `json:"recoverable"`
	TargetOrigin     string      `json:"targetOrigin,omitempty"`
	LastGoodPage     *HealthPage `json:"lastGoodPage,omitempty"`
	Reason           string      `json:"reason,omitempty"`
	CheckedAt        string      `json:"checkedAt"`
}

type HealthPage struct {
	PageID string `json:"pageId,omitempty"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
}

type StopIdleFailure struct {
	SessionID string `json:"sessionId"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

type StopIdleResult struct {
	Stopped []string          `json:"stopped"`
	Skipped int               `json:"skipped"`
	Failed  []StopIdleFailure `json:"failed,omitempty"`
}
