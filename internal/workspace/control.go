package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strings"

	"aperture/internal/domain"
)

func (w *Workspace) show(ctx context.Context, id string, p domain.Principal) (*domain.Session, error) {
	if err := human(p); err != nil {
		return nil, err
	}
	m := w.lock(id)
	m.Lock()
	defer m.Unlock()
	s, err := w.running(id)
	if err != nil {
		return nil, err
	}
	if s.Display == domain.DisplayHeadless {
		return nil, fail("display_unsupported", "Reopen this headless session in a window to show it.", 409)
	}
	windows, ok := w.runtime.(domain.SessionWindowRuntime)
	if !ok {
		return nil, fail("display_unsupported", "This engine cannot show a native window.", 409)
	}
	info, err := windows.Show(ctx, id)
	if err != nil {
		return nil, asError(err)
	}
	return w.updateSession(id, nil, func(s *domain.Session) {
		s.Geometry = info.Geometry
		if info.Identity.Coverage != "" {
			s.Identity = info.Identity
		}
	})
}

// Short control transitions and input registration share this mutex. Browser
// work uses the independent session queue so takeover can cancel it promptly.
func (w *Workspace) revokeLocked(s domain.Session, control string, owner *string, reason string) (*domain.Session, error) {
	s.Control = control
	s.Owner = owner
	s.Generation++
	s.InputMode = "rules"
	s.AttentionReason = nil
	if reason != "" {
		s.AttentionReason = &reason
	}
	if err := w.saveSession(s, new("")); err != nil {
		return nil, err
	}
	w.mu.Lock()
	cancel := w.inputs[s.ID]
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.touch(s.ID)
	return &s, nil
}
func (w *Workspace) acquire(id, owner string, p domain.Principal, inputMode domain.InputMode) (*domain.Lease, error) {
	if owner == "" || owner != p.ID {
		return nil, fail("invalid_owner", "Lease owner must match the authenticated client.", 403)
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.running(id)
	if err != nil {
		return nil, err
	}
	if s.Control == "attention" || s.Owner != nil {
		return nil, fail("control_busy", "This session already has a controller. Retain its lease or ask a person to release it.", 409)
	}
	token := make([]byte, 32)
	if _, err = rand.Read(token); err != nil {
		return nil, err
	}
	encoded := base64.RawURLEncoding.EncodeToString(token)
	h := hash([]byte(encoded))
	s.Control = p.Kind
	s.Owner = new(p.ID)
	s.CredentialID = p.CredentialID
	s.Generation++
	s.InputMode = inputMode
	s.AttentionReason = nil
	if err = w.saveSession(s, &h); err != nil {
		return nil, err
	}
	w.touch(id)
	return &domain.Lease{SessionID: id, Owner: p.ID, Generation: s.Generation, Token: encoded}, nil
}
func (w *Workspace) grant(id string, p domain.Principal, lease *domain.Lease) (int, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	return w.grantLocked(id, p, lease)
}
func (w *Workspace) grantLocked(id string, p domain.Principal, lease *domain.Lease) (int, error) {
	var s domain.Session
	ok, expected, err := w.store.Session(id, &s)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fail("session_not_found", "Session not found.", 404)
	}
	if s.Status != "running" || s.CleanupPending {
		return 0, fail("session_not_running", "The browser session is not running.", 409)
	}
	if p.Kind == "human" {
		if s.Control != "human" || s.Owner == nil || *s.Owner != p.ID {
			return 0, fail("control_busy", "Take control of this session before issuing input.", 409)
		}
		return s.Generation, nil
	}
	if s.CredentialID != p.CredentialID {
		return 0, fail("stale_lease", "This control lease belongs to another credential.", 403)
	}
	if lease == nil {
		return 0, fail("lease_required", "Acquire a session lease before issuing agent input.", 403)
	}
	if lease.SessionID != id || lease.Owner != p.ID || lease.Generation != s.Generation || expected == "" || !equalHash(expected, hash([]byte(lease.Token))) {
		return 0, fail("stale_lease", "This control lease has been revoked. Acquire a new lease.", 409)
	}
	if s.Control != "agent" || s.Owner == nil || *s.Owner != p.ID {
		return 0, fail("control_busy", "Another controller owns this session.", 409)
	}
	return s.Generation, nil
}
func (w *Workspace) checkGeneration(id string, p domain.Principal, generation int, lease *domain.Lease) error {
	actual, err := w.grant(id, p, lease)
	if err != nil {
		return err
	}
	if actual != generation {
		return fail("stale_lease", "Control changed before this action could run.", 409)
	}
	return nil
}
func (w *Workspace) beginInput(ctx context.Context, id string, p domain.Principal, generation int, lease *domain.Lease) (context.Context, context.CancelFunc, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	actual, err := w.grantLocked(id, p, lease)
	if err != nil {
		return nil, nil, err
	}
	if actual != generation {
		return nil, nil, fail("stale_lease", "Control changed before this action could run.", 409)
	}
	input, cancel := context.WithCancel(ctx)
	w.setInput(id, cancel)
	return input, func() { w.clearInput(id); cancel() }, nil
}

// changeControl reports whether it revoked the current generation, decided under
// controlMu so callers fence Runs only after an actual control change.
func (w *Workspace) changeControl(c domain.Command, p domain.Principal) (*domain.Session, bool, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.running(c.SessionID)
	if err != nil {
		return nil, false, err
	}
	switch c.Type {
	case "session.takeover", "session.resume":
		if err = human(p); err != nil {
			return nil, false, err
		}
		session, err := w.revokeLocked(s, "human", new(p.ID), "")
		if err == nil {
			if windows, ok := w.runtime.(interface{ WindowTakenOver(string) }); ok {
				windows.WindowTakenOver(s.ID)
			}
		}
		return session, err == nil, err
	case "session.release":
		if p.Kind == "agent" {
			if s.Owner == nil {
				return &s, false, nil
			}
			if _, err = w.grantLocked(s.ID, p, c.Lease); err != nil {
				return nil, false, err
			}
		}
		session, err := w.revokeLocked(s, "agent", nil, "")
		return session, err == nil, err
	case "session.attention":
		if strings.TrimSpace(c.Reason) == "" {
			return nil, false, fail("validation_error", "Attention reason is required.", 400)
		}
		if p.Kind == "agent" {
			if _, err = w.grantLocked(s.ID, p, c.Lease); err != nil {
				return nil, false, err
			}
		}
		reason := domain.TruncateText(c.Reason, 500)
		session, err := w.revokeLocked(s, "attention", nil, reason)
		return session, err == nil, err
	}
	return nil, false, fail("unsupported_command", "Unsupported control transition.", 400)
}
func (w *Workspace) updateSession(id string, leaseHash *string, change func(*domain.Session)) (*domain.Session, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.session(id)
	if err != nil {
		return nil, err
	}
	change(&s)
	if err = w.saveSession(s, leaseHash); err != nil {
		return nil, err
	}
	return w.sessionPointer(id)
}

func (w *Workspace) record(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	if err := human(p); err != nil {
		return data, err
	}
	if c.Enabled == nil {
		return data, fail("validation_error", "Recording state is required.", 400)
	}
	generation, err := w.grant(c.SessionID, p, nil)
	if err != nil {
		return data, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	input, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, nil)
	if err != nil {
		return data, err
	}
	defer cancel()
	artifact, err := w.runtime.Record(input, c.SessionID, *c.Enabled)
	if err != nil {
		return data, asError(err)
	}
	s, err := w.session(c.SessionID)
	if err != nil {
		return data, err
	}
	w.touch(s.ID)
	if artifact != nil {
		data.Artifact, err = w.runtimeArtifact(*artifact, s.ProfileID)
	} else {
		s.Recording = *c.Enabled
		data.Session = &s
	}
	return data, err
}
