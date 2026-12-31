package workspace

import (
	"context"

	"aperture/internal/domain"
)

// prepareSessionSwapLocked enforces the active-run and profile-lock guards
// shared by reopen and restartSession while keeping lock ordering identical:
// runMu -> lifecycleMu -> mu (never holding runMu across Stop or Launch).
func (w *Workspace) prepareSessionSwapLocked(sessionID string, validate func(s domain.Session, prof domain.Profile) error) (domain.Session, func(), error) {
	w.runMu.Lock()
	defer w.runMu.Unlock()

	s, err := w.session(sessionID)
	if err != nil {
		return domain.Session{}, nil, err
	}
	runs, err := w.store.ActiveRuns()
	if err != nil {
		return domain.Session{}, nil, err
	}
	for _, run := range runs {
		if run.SessionID == s.ID && !run.Status.Terminal() {
			return domain.Session{}, nil, fail("run_controls_session", "Pause and finish this Run before reopening or restarting its browser.", 409)
		}
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	if validate != nil {
		prof, profErr := w.profile(s.ProfileID)
		if profErr != nil {
			return domain.Session{}, nil, profErr
		}
		if err := validate(s, prof); err != nil {
			return domain.Session{}, nil, err
		}
	}
	w.mu.Lock()
	busy := w.profileLocks[s.ProfileID]
	w.mu.Unlock()
	if busy {
		return domain.Session{}, nil, fail("profile_busy", "This profile is being changed. Retry when it finishes.", 409)
	}
	release := w.reserveProfile(s.ProfileID)
	return s, release, nil
}

func (w *Workspace) reopen(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	if err := human(p); err != nil {
		return domain.CommandData{}, err
	}
	s, release, err := w.prepareSessionSwapLocked(c.SessionID, func(s domain.Session, _ domain.Profile) error {
		if !s.Engine.SupportsDisplay(c.Display) {
			return fail("display_unsupported", "Choose a display mode supported by this engine.", 400)
		}
		return nil
	})
	if err != nil {
		return domain.CommandData{}, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	_, err = w.stopWithLifetime(ctx, s.ID, &p, nil, nil, true)
	if err != nil {
		return domain.CommandData{}, err
	}
	data, err := w.startReserved(ctx, s.ProfileID, p, c.Display, s.InputMode, s.AllowedOrigins, "", true, sessionStartOptions{
		Dialogs:             s.Dialogs,
		OpenStartURL:        true,
		PinnedLocale:        s.EffectiveLocale,
		PinnedTimezone:      s.EffectiveTimezone,
		PinnedProxyID:       s.ProxyID,
		PinnedProxyRevision: s.ProxyRevision,
	})
	if err != nil {
		release()
		release = nil
		err = w.rollbackQuickStart(s.ProfileID, err)
	}
	return data, err
}

// restartSession stops an eligible saved-profile session (running under the
// caller's lease, or already crashed/stopped cleanly) and launches a fresh
// session on the same profile, honoring WaitMS server-side. Human, external,
// maintenance, disposable, and human-attention sessions are never bypassed.
func (w *Workspace) restartSession(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	if c.WaitMS < 0 || c.WaitMS > 60000 {
		return domain.CommandData{}, fail("validation_error", "waitMs must be an integer from 0 to 60000.", 400)
	}
	s, release, err := w.prepareSessionSwapLocked(c.SessionID, func(s domain.Session, prof domain.Profile) error {
		if prof.Disposable {
			return fail("restart_requires_saved_profile", "Keep a disposable profile before restarting it.", 409)
		}
		if s.Purpose == domain.LaunchMaintenance {
			return fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
		}
		if p.Kind != "human" {
			if s.CredentialID != p.CredentialID {
				return fail("stale_lease", "This session belongs to another credential. Ask a person to recover it.", 403)
			}
			if s.Control == "human" || s.Control == "external" {
				return fail("control_busy", "Session control is held outside this agent; ask a person before restarting.", 409)
			}
			if s.Control == "attention" && (reserved(s) || (s.Status != "crashed" && s.Status != "stopped") || s.AttentionReason != nil) {
				return fail("control_busy", "This session needs human attention before restarting.", 409)
			}
		}
		return nil
	})
	if err != nil {
		return domain.CommandData{}, err
	}
	defer release()

	if reserved(s) {
		if _, err = w.stopAuthorized(ctx, s.ID, &p, c.Lease, nil); err != nil {
			return domain.CommandData{}, err
		}
	}
	display := s.Display
	if display == "" {
		display = commandDisplay(c, p)
	}
	return w.startReserved(ctx, s.ProfileID, p, display, s.InputMode, s.AllowedOrigins, "", true, sessionStartOptions{
		Dialogs:             s.Dialogs,
		ConsoleCapture:      s.ConsoleCapture,
		OpenStartURL:        true,
		PinnedLocale:        s.EffectiveLocale,
		PinnedTimezone:      s.EffectiveTimezone,
		PinnedProxyID:       s.ProxyID,
		PinnedProxyRevision: s.ProxyRevision,
		WaitMS:              c.WaitMS,
	})
}
