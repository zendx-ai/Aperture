package domain

// WorkspaceCapacity describes one snapshot of the configured session limit.
type WorkspaceCapacity struct {
	Max int `json:"max"`
	// Active counts running sessions whose cleanup has not started.
	Active int `json:"active"`
	// Reserved counts every session that occupies a slot for admission.
	Reserved  int              `json:"reserved"`
	Available int              `json:"available"`
	Holders   []CapacityHolder `json:"holders"`
}

type CapacityHolder struct {
	SessionID string `json:"sessionId"`
	ProfileID string `json:"profileId"`
	Status    string `json:"status"`
	Control   string `json:"control"`
	Reason    string `json:"reason"`
	// Mine identifies the current agent controller. Actions still require a valid lease.
	Mine      bool            `json:"mine"`
	Challenge *ChallengeState `json:"challenge,omitempty"`
}
