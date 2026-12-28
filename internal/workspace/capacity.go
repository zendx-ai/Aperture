package workspace

import (
	"context"

	"aperture/internal/domain"
)

// Capacity reports the stored admission state without inspecting live browsers.
func (w *Workspace) Capacity(ctx context.Context) (domain.WorkspaceCapacity, error) {
	return w.CapacityFor(ctx, domain.Principal{})
}

func (w *Workspace) CapacityFor(ctx context.Context, viewer domain.Principal) (domain.WorkspaceCapacity, error) {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return domain.WorkspaceCapacity{}, err
	}
	defer done()
	settings, sessions, err := w.store.ReadAdmission(ctx, defaults())
	if err != nil {
		return domain.WorkspaceCapacity{}, err
	}
	return workspaceCapacity(normalizeWorkspaceSettings(settings).MaxSessions, sessions, viewer), nil
}

func workspaceCapacity(maxSessions int, sessions []domain.Session, viewer domain.Principal) domain.WorkspaceCapacity {
	capacity := domain.WorkspaceCapacity{Max: maxSessions, Holders: []domain.CapacityHolder{}}
	for _, s := range sessions {
		if !reserved(s) {
			continue
		}
		if s.Status == "running" && !s.CleanupPending {
			capacity.Active++
		}
		capacity.Holders = append(capacity.Holders, domain.CapacityHolder{
			SessionID: s.ID,
			ProfileID: s.ProfileID,
			Status:    s.Status,
			Control:   s.Control,
			Reason:    capacityReason(s),
			Mine:      viewer.Kind == "agent" && recoverEligible(s, viewer) == nil,
			Challenge: domain.CloneChallengeState(s.Challenge),
		})
	}
	capacity.Reserved = len(capacity.Holders)
	capacity.Available = max(0, capacity.Max-capacity.Reserved)
	return capacity
}

func capacityReason(s domain.Session) string {
	switch {
	case s.Purpose == domain.LaunchMaintenance || s.Control == "maintenance":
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

func (w *Workspace) sessionsForAdmission(settings domain.WorkspaceSettings) ([]domain.Session, error) {
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	if workspaceCapacity(settings.MaxSessions, sessions, domain.Principal{}).Available == 0 {
		return nil, fail("capacity_exceeded", "Workspace session limit reached. Check capacity for current holders before retrying.", 409)
	}
	return sessions, nil
}
