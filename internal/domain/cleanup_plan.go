package domain

// ProfileCleanupPlan describes workspace records observed for a saved profile.
// Planning leaves BrowserProcessCheck at "not_checked" and AuthorizesChange false.
type ProfileCleanupPlan struct {
	ProfileID           string              `json:"profileId"`
	ProfileState        string              `json:"profileState"` // active, stopped, trashed, purging, disposable
	BrowserProcessCheck string              `json:"browserProcessCheck"`
	AuthorizesChange    bool                `json:"authorizesChange"`
	Trash               ProfileCleanupStage `json:"trash"`
	Restore             ProfileCleanupStage `json:"restore"`
	Purge               ProfileCleanupStage `json:"purge"`
}

// ProfileCleanupStage describes the prerequisites for one guarded command.
// Only Restore can be available based on workspace records alone. A stage
// requiring a process check can list crashed sessions that still need proof.
type ProfileCleanupStage struct {
	Status   string                  `json:"status"` // available, blocked, unavailable, already_trashed, purge_pending, requires_process_check
	Blockers []ProfileCleanupBlocker `json:"blockers"`
}

// ProfileCleanupBlocker exposes only a workspace ID and fixed machine-readable codes.
type ProfileCleanupBlocker struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
	Action string `json:"action"`
}
