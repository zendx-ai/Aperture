package workspace

import (
	"context"

	"aperture/internal/domain"
)

func (w *Workspace) inputPolicy(id string) (domain.InputPolicy, error) {
	s, err := w.session(id)
	if err != nil {
		return domain.InputPolicy{}, err
	}
	profile, err := w.profile(s.ProfileID)
	if err != nil {
		return domain.InputPolicy{}, err
	}
	settings, err := w.settings()
	if err != nil {
		return domain.InputPolicy{}, err
	}
	return domain.InputPolicy{Mode: s.InputMode, Default: profile.Interaction, Rules: settings.InputRules}, nil
}

func (w *Workspace) setInputMode(ctx context.Context, c domain.Command, p domain.Principal) (*domain.Session, error) {
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	actual, err := w.grantLocked(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, err
	}
	if actual != generation {
		return nil, fail("stale_lease", "Control changed before the pacing setting could apply.", 409)
	}
	s, err := w.session(c.SessionID)
	if err != nil {
		return nil, err
	}
	s.InputMode = c.InputMode
	if err := w.saveSession(s, nil); err != nil {
		return nil, err
	}
	w.touch(s.ID)
	return &s, nil
}

func addInputPacing(state *domain.WorkspaceState) {
	profiles := make(map[string]domain.Profile, len(state.Profiles))
	for _, profile := range state.Profiles {
		profiles[profile.ID] = profile
	}
	for i := range state.Sessions {
		s := &state.Sessions[i]
		if s.InputMode == "" {
			s.InputMode = "rules"
		}
		url := ""
		if s.ActivePageID != nil {
			for _, page := range s.Pages {
				if page.ID == *s.ActivePageID {
					url = page.URL
					break
				}
			}
		}
		policy := domain.InputPolicy{Mode: s.InputMode, Default: profiles[s.ProfileID].Interaction, Rules: state.Settings.InputRules}
		s.Pacing = policy.Resolve(url)
	}
}
