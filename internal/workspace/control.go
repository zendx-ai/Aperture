package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func (w *Workspace) dialogAttention(id string, d domain.Dialog) error {
	at := now()
	w.controlMu.Lock()
	s, err := w.session(id)
	if err == nil && (s.Status == "running" || s.Status == "starting") && !s.CleanupPending {
		s.Dialog = &d
		if s.Control == "agent" {
			_, err = w.revokeLocked(s, "attention", nil, "dialog_open")
		} else {
			err = w.saveSession(s, nil)
		}
	}
	w.controlMu.Unlock()
	if err != nil {
		return err
	}
	if err = w.recordDialogEvidence(id, at, &d, nil); err != nil {
		return err
	}
	return w.pauseRunForSession(id)
}

func (w *Workspace) answerDialog(ctx context.Context, c domain.Command) (*domain.Session, error) {
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	s, err := w.running(c.SessionID)
	if err != nil {
		return nil, err
	}
	if s.Dialog == nil || s.Dialog.ID != c.DialogID {
		return nil, fail("stale_dialog", "The dialog changed or closed. Read the current dialog before answering.", 409)
	}
	if err = w.runtime.RespondDialog(ctx, c.SessionID, domain.DialogResponse{DialogID: c.DialogID, Accept: *c.Accept, PromptText: c.PromptText}); err != nil {
		return nil, asError(err)
	}
	return w.updateSession(c.SessionID, nil, func(s *domain.Session) {
		if s.Dialog != nil && s.Dialog.ID == c.DialogID {
			s.Dialog = nil
		}
	})
}

func (w *Workspace) dialogClosed(id, closedID string, next *domain.Dialog) error {
	_, err := w.updateSession(id, nil, func(s *domain.Session) {
		if s.Dialog != nil && s.Dialog.ID == closedID {
			s.Dialog = next
		}
	})
	return err
}

func (w *Workspace) dialogFailure(id string) error {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.session(id)
	if err != nil {
		return err
	}
	if s.Control == "agent" {
		_, err = w.revokeLocked(s, "attention", nil, "dialog_state_failed")
		return err
	}
	s.AttentionReason = new("Dialog state could not be saved. Review the page after storage recovers.")
	return w.saveSession(s, nil)
}

func (w *Workspace) startupScopeAttention(id string) error {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.session(id)
	if err != nil {
		return err
	}
	if s.Control == "agent" {
		_, err = w.revokeLocked(s, "attention", nil, "scope_violation")
	}
	return err
}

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
	var external externalRecord
	externalEnded := s.Control == "external"
	externalEndReason := reason
	var handoff *agentHandoff
	if control == "attention" && s.Control == "agent" && s.Owner != nil && !strings.HasPrefix(*s.Owner, "run:") && s.External == nil && s.CredentialID != "" {
		handoff = &agentHandoff{Owner: *s.Owner, CredentialID: s.CredentialID}
		s.AgentResumeAvailable = true
	}
	if control != "human" && control != "attention" {
		s.AgentResumeAvailable = false
	}
	if s.Control == "external" {
		if _, err := w.store.Get("external-control", s.ID, &external); err != nil {
			return nil, err
		}
		s.External = nil
		s.AgentResumeAvailable = false
		if control == "human" {
			control, owner, reason = "attention", nil, "external_control_ended"
		}
		externalEndReason = reason
		if external.AttentionReason != "" {
			reason += ": " + external.AttentionReason
		}
	}
	if control == "attention" {
		s.AttentionStartedAt = now()
	} else {
		s.AttentionStartedAt = ""
	}
	s.Control = control
	s.Owner = owner
	s.Generation++
	s.InputMode = "rules"
	s.AttentionReason = nil
	if reason != "" {
		s.AttentionReason = &reason
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if external.ReservationID != "" {
			if err := finishExternalOperation(tx, external, externalEndReason); err != nil {
				return err
			}
			if err := tx.Remove("external-reservation", external.ReservationID); err != nil {
				return err
			}
			if err := tx.Remove("external-control", s.ID); err != nil {
				return err
			}
		}
		if handoff != nil {
			if err := tx.Set("agent-handoff", s.ID, handoff, nil); err != nil {
				return err
			}
		} else if !s.AgentResumeAvailable {
			if err := tx.Remove("agent-handoff", s.ID); err != nil {
				return err
			}
		}
		return tx.SaveSession(s.ID, s.ProfileID, s.Status, s, new(""))
	}); err != nil {
		return nil, err
	}
	if externalEnded {
		w.cancelExternalLocked(s.ID)
	}
	w.mu.Lock()
	cancel := w.inputs[s.ID]
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.touch(s.ID)
	w.notifyControl(s)
	return &s, nil
}

type agentHandoff struct {
	Owner        string `json:"owner"`
	CredentialID string `json:"credentialId"`
}

func liveResumeNotes(notes []domain.ResumeNote, at time.Time) []domain.ResumeNote {
	live := make([]domain.ResumeNote, 0, len(notes))
	for _, note := range notes {
		if expires, err := time.Parse(time.RFC3339Nano, note.ExpiresAt); err == nil && at.Before(expires) {
			live = append(live, note)
		}
	}
	return live
}

func (w *Workspace) resumeAgentLocked(s domain.Session, c domain.Command) (*domain.Session, error) {
	var handoff agentHandoff
	found, err := w.store.Get("agent-handoff", s.ID, &handoff)
	if err != nil {
		return nil, err
	}
	if !found || !s.AgentResumeAvailable || (s.Control != "attention" && s.Control != "human") || s.CleanupPending || s.External != nil || handoff.Owner == "" || handoff.CredentialID == "" || strings.HasPrefix(handoff.Owner, "run:") {
		return nil, fail("control_busy", "Return to agent requires attention from an agent-owned session. Resume other sessions to human control.", 409)
	}
	s.Control, s.Owner, s.CredentialID = "agent", new(handoff.Owner), handoff.CredentialID
	s.Generation++
	s.AgentResumeAvailable = false
	s.AttentionReason = nil
	s.InputMode = "rules"
	s.Pacing = domain.InputPacing{}
	at := time.Now().UTC()
	s.ResumeNotes = liveResumeNotes(s.ResumeNotes, at)
	var note *domain.ResumeNote
	if c.Note != "" {
		note = &domain.ResumeNote{ID: newID(), Note: domain.RedactText(c.Note), Generation: s.Generation, At: at.Format(time.RFC3339Nano), ExpiresAt: at.Add(24 * time.Hour).Format(time.RFC3339Nano)}
		s.ResumeNotes = append(s.ResumeNotes, *note)
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if note != nil {
			if err := tx.Set("resume-note", note.ID, note, nil); err != nil {
				return err
			}
		}
		if err := tx.Remove("agent-handoff", s.ID); err != nil {
			return err
		}
		return tx.SaveSession(s.ID, s.ProfileID, s.Status, s, new(""))
	})
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	cancel := w.inputs[s.ID]
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.touch(s.ID)
	if runtime, ok := w.runtime.(interface{ DialogAttentionResolved(string) }); ok {
		runtime.DialogAttentionResolved(s.ID)
	}
	w.notifyControl(s)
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
	if s.Control == "external" {
		return nil, fail("externally_controlled", "Detach external control before acquiring a lease.", 409)
	}
	if s.Control != "external" && w.externalClosingLocked(s.ID) {
		return nil, fail("control_busy", "External control is still disconnecting.", 409)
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
	if w.recovering[id] != nil {
		return 0, fail("stale_lease", "Control recovery is draining old input. Wait for the new grant.", 409)
	}
	var s domain.Session
	ok, expected, err := w.store.Session(id, &s)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fail("session_not_found", "Session not found.", 404)
	}
	if s.Purpose == domain.LaunchMaintenance {
		return 0, fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
	}
	if s.Status != "running" || s.CleanupPending {
		return 0, fail("session_not_running", "The browser session is not running.", 409)
	}
	if s.Control == "external" {
		return 0, fail("externally_controlled", "Detach external control before issuing input.", 409)
	}
	if w.externalClosingLocked(s.ID) {
		return 0, fail("control_busy", "External control is still disconnecting.", 409)
	}
	if s.Dialog != nil {
		return 0, fail("dialog_open", "Answer the open dialog before issuing input.", 409)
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

func recoverEligible(s domain.Session, p domain.Principal) error {
	if s.Purpose == domain.LaunchMaintenance {
		return fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
	}
	if s.Status != "running" || s.CleanupPending {
		return fail("session_not_running", "Recovery requires a running session without pending cleanup.", 409)
	}
	if s.External != nil {
		return fail("externally_controlled", "Detach external control before recovering this session.", 409)
	}
	if p.Kind != "agent" || p.CredentialID == "" || s.Control != "agent" || s.AttentionReason != nil || s.Owner == nil || *s.Owner != p.ID || s.CredentialID != p.CredentialID || strings.HasPrefix(*s.Owner, "run:") {
		return fail("control_busy", "Recovery requires the same agent credential and client, without attention or a Run controller.", 409)
	}
	return nil
}

type recoveryFence struct {
	requestID string
	done      chan struct{}
}

func (w *Workspace) recoverGrant(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	w.controlMu.Lock()
	var previous sensitiveReservation
	id := hash(canonicalJSON([]string{p.CredentialID, p.ID, c.RequestID}))
	if pending := w.recovering[c.SessionID]; pending != nil {
		w.controlMu.Unlock()
		if pending.requestID != id {
			return data, fail("control_busy", "Recovery is already in progress. Wait for its reply.", 409)
		}
		select {
		case <-pending.done:
			return w.recoverGrant(ctx, c, p)
		case <-ctx.Done():
			return data, ctx.Err()
		}
	}
	found, err := w.store.Get("sensitive-reply", id, &previous)
	if err != nil {
		w.controlMu.Unlock()
		return data, err
	}
	if !found {
		s, err := w.session(c.SessionID)
		if err == nil {
			err = recoverEligible(s, p)
		}
		if err != nil {
			w.controlMu.Unlock()
			return data, err
		}
		if w.recovering == nil {
			w.recovering = map[string]*recoveryFence{}
		}
		w.recovering[c.SessionID] = &recoveryFence{requestID: id, done: make(chan struct{})}
		w.mu.Lock()
		cancel := w.inputs[c.SessionID]
		w.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		w.controlMu.Unlock()
		m := w.lock(c.SessionID)
		m.Lock()
		defer m.Unlock()
		w.controlMu.Lock()
	}
	defer func() {
		if !found {
			close(w.recovering[c.SessionID].done)
			delete(w.recovering, c.SessionID)
		}
		w.controlMu.Unlock()
	}()
	sessionID := c.SessionID
	if found {
		sessionID = previous.Binding.SessionID
	}
	s, err := w.session(sessionID)
	if err != nil && (!found || asError(err).Code != "session_not_found") {
		return data, err
	}
	generation := s.Generation + 1
	if found {
		generation = previous.Binding.Generation
	}
	binding := sensitiveReplyBinding{CredentialID: p.CredentialID, Client: p.ID, Command: c.Type, SessionID: c.SessionID, RequestID: c.RequestID, Generation: generation}
	reply, err := w.sensitiveReply(binding, c, time.Now(), func() error { return ctx.Err() }, func(r sensitiveReservation) bool {
		return recoverEligible(s, p) == nil && s.Generation == r.Binding.Generation
	}, func(tx *store.Tx, r sensitiveReservation) (any, error) {
		if err := recoverEligible(s, p); err != nil {
			return nil, err
		}
		token := make([]byte, 32)
		if _, err := rand.Read(token); err != nil {
			return nil, err
		}
		encoded := base64.RawURLEncoding.EncodeToString(token)
		h := hash([]byte(encoded))
		s.Generation = r.Binding.Generation
		s.InputMode = "rules"
		s.Pacing = domain.InputPacing{}
		s.ResumeNotes = liveResumeNotes(s.ResumeNotes, time.Now())
		if err := tx.SaveSession(s.ID, s.ProfileID, s.Status, s, &h); err != nil {
			return nil, err
		}
		return domain.CommandData{Session: &s, Lease: &domain.Lease{SessionID: s.ID, Owner: p.ID, Generation: s.Generation, Token: encoded}, ResumeNotes: s.ResumeNotes}, nil
	})
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(reply, &data); err != nil {
		return data, err
	}
	if data.Session != nil {
		w.publishSession(*data.Session)
	}
	w.touch(c.SessionID)
	return data, nil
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
	if p.Kind == "human" {
		ctx = domain.HumanInputContext(ctx)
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
	if s.Control != "external" && w.externalClosingLocked(s.ID) {
		return nil, false, fail("control_busy", "External control is still disconnecting.", 409)
	}
	switch c.Type {
	case "session.takeover", "session.resume":
		if err = human(p); err != nil {
			return nil, false, err
		}
		if c.Type == "session.resume" && s.Dialog != nil {
			return nil, false, fail("dialog_open", "Answer the open dialog before resuming control.", 409)
		}
		if c.Type == "session.resume" && c.To == "agent" {
			session, err := w.resumeAgentLocked(s, c)
			return session, err == nil, err
		}
		session, err := w.revokeLocked(s, "human", new(p.ID), "")
		if err == nil && session.Control == "human" {
			if windows, ok := w.runtime.(interface{ WindowTakenOver(string) }); ok {
				windows.WindowTakenOver(s.ID)
			}
			if session.Display != domain.DisplayHeadless {
				if shower, ok := w.runtime.(interface {
					Show(context.Context, string) (domain.RuntimeSessionInfo, error)
				}); ok {
					showCtx, showCancel := context.WithTimeout(context.Background(), 2*time.Second)
					_, _ = shower.Show(showCtx, s.ID)
					showCancel()
				}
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
