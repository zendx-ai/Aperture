package workspace

import (
	"context"

	"aperture/internal/domain"
)

func validSessionLimit(n int) bool { return n >= 0 }

func settingsUnavailable() *Error {
	return fail("settings_unavailable", "Could not verify saved workspace settings. No changes were made.", 500)
}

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
	if !validSessionLimit(settings.MaxSessions) {
		return domain.WorkspaceCapacity{}, settingsUnavailable()
	}
	return workspaceCapacity(settings.MaxSessions, sessions, viewer), nil
}

func workspaceCapacity(maxSessions int, sessions []domain.Session, viewer domain.Principal) domain.WorkspaceCapacity {
	return domain.CapacitySnapshot(maxSessions, sessions, func(s domain.Session) domain.CapacityHolder {
		return domain.CapacityHolder{
			SessionID: s.ID,
			ProfileID: s.ProfileID,
			Status:    s.Status,
			Control:   s.Control,
			Reason:    s.CapacityReason(),
			Mine:      viewer.Kind == "agent" && recoverEligible(s, viewer) == nil,
			Challenge: domain.CloneChallengeState(s.Challenge),
		}
	})
}

func (w *Workspace) sessionsForAdmission(settings domain.WorkspaceSettings) ([]domain.Session, error) {
	if !validSessionLimit(settings.MaxSessions) {
		return nil, settingsUnavailable()
	}
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	capacity := workspaceCapacity(settings.MaxSessions, sessions, domain.Principal{})
	if !capacity.Unlimited && capacity.Available == 0 {
		return nil, fail("capacity_exceeded", "Workspace session limit reached. Check capacity for current holders before retrying.", 409)
	}
	return sessions, nil
}
