package domain

// WorkspaceCapacity describes one snapshot of the configured session limit.
type WorkspaceCapacity struct {
	// Unavailable keeps existing holders visible while a person repairs the limit.
	Unavailable bool `json:"unavailable,omitempty"`
	// Unlimited means the workspace imposes no admission cap (settings.maxSessions == 0).
	Unlimited bool `json:"unlimited,omitempty"`
	Max       int  `json:"max"`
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

// ReservesSlot includes launches in progress and any unconfirmed cleanup.
func (s Session) ReservesSlot() bool {
	return s.Status == "starting" || s.Status == "running" || s.CleanupPending
}

// CapacitySnapshot counts each reserved session once. Only the service can
// add controller-specific details to a holder.
func CapacitySnapshot(limit int, sessions []Session, describe func(Session) CapacityHolder) WorkspaceCapacity {
	capacity := WorkspaceCapacity{Max: limit, Unlimited: limit == 0, Holders: []CapacityHolder{}}
	for _, s := range sessions {
		if !s.ReservesSlot() {
			continue
		}
		if s.Status == "running" && !s.CleanupPending {
			capacity.Active++
		}
		capacity.Holders = append(capacity.Holders, describe(s))
	}
	capacity.Reserved = len(capacity.Holders)
	if capacity.Unlimited {
		capacity.Available = 0
	} else {
		capacity.Available = max(0, limit-capacity.Reserved)
	}
	return capacity
}

// CapacityReason describes a reservation without echoing private session data.
func (s Session) CapacityReason() string {
	switch {
	case s.Purpose == LaunchMaintenance || s.Control == "maintenance":
		if s.CleanupPending {
			return "Maintenance cleanup is pending. Ask a person to review workspace recovery."
		}
		return "A maintenance operation holds this slot. Wait for it to finish."
	case s.CleanupPending && s.LaunchFailed:
		return "The browser failed to start and cleanup is pending. Ask a person to retry Stop."
	case s.CleanupPending:
		return "Browser cleanup is pending. If it failed, ask the authorized controller or a person to retry Stop."
	case s.Control == "attention":
		return "This session needs attention. Ask a person to review it before continuing or stopping."
	case s.Status == "starting":
		return "A browser launch holds this slot. Wait for it to finish."
	case s.Control == "external":
		return "An external controller holds this session. Coordinate with that controller before stopping it."
	case s.Control == "agent" && s.Owner == nil:
		return "The session is open without an assigned controller. Ask a person to stop it when it is no longer needed."
	default:
		return "The session is open. Coordinate with its controller to finish or stop it when safe."
	}
}
