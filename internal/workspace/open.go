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

type profileOpenRecord struct {
	ID          string    `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	SessionID   string    `json:"sessionId,omitempty"`
	Generation  int       `json:"generation,omitempty"`
	OperationID string    `json:"operationId,omitempty"`
	Acquired    bool      `json:"acquired,omitempty"`
	Error       *Error    `json:"error,omitempty"`
	StatusCode  int       `json:"statusCode,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

func persistentOpenConflict(code string) bool {
	switch code {
	case "profile_stopped", "control_busy", "in_attention", "externally_controlled", "run_busy", "profile_deleted", "session_starting", "session_stopping", "cleanup_pending", "scope_violation", "invalid_url", "dialog_open", "lease_required", "stale_lease":
		return true
	}
	return false
}

func (w *Workspace) pruneOpenRecords(at time.Time) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	var records []profileOpenRecord
	if err := w.store.List("profile-open", &records); err != nil {
		return err
	}
	for _, record := range records {
		if record.ExpiresAt.IsZero() {
			continue
		}
		if !at.Before(record.ExpiresAt) && record.ID != "" {
			fingerprint, _, known, err := w.store.Request(record.ID)
			if err != nil {
				return err
			}
			if known && fingerprint != record.Fingerprint {
				return fail("request_conflict", "The retained request fingerprint changed.", 409)
			}
			if err := w.store.Transaction(func(tx *store.Tx) error {
				if !known {
					if err := tx.SaveRequest(record.ID, record.Fingerprint, requestRecord{SessionID: record.SessionID, OperationID: record.OperationID}); err != nil {
						return err
					}
				}
				return tx.Remove("profile-open", record.ID)
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func openProblem(c domain.Command, err error) *Error {
	problem := *asError(err)
	problem.URL = domain.PublicURL(c.URL)
	problem.CanStart = problem.Code == "profile_stopped"
	problem.Message += " Copy link: " + problem.URL
	return &problem
}

func (w *Workspace) openSession(profileID string) (domain.Session, error) {
	if _, err := w.profile(profileID); err != nil {
		if asError(err).Code == "profile_not_found" {
			return domain.Session{}, fail("profile_deleted", "The profile is no longer available.", 404)
		}
		return domain.Session{}, err
	}
	sessions, err := w.sessions()
	if err != nil {
		return domain.Session{}, err
	}
	for _, s := range sessions {
		if s.ProfileID != profileID {
			continue
		}
		w.mu.Lock()
		stopping := w.stopping[s.ID] != nil
		w.mu.Unlock()
		if stopping || s.Status == "stopping" {
			return s, fail("session_stopping", "Wait for the browser to stop.", 409)
		}
		if s.CleanupPending {
			return s, fail("cleanup_pending", "Stop the browser and finish cleanup before opening this link.", 409)
		}
		if s.Status == "starting" {
			return s, fail("session_starting", "Wait for the browser to start.", 409)
		}
		if s.Status == "running" {
			return s, nil
		}
	}
	return domain.Session{}, fail("profile_stopped", "Start this profile, then open the link again.", 409)
}

func openControllable(s domain.Session, p domain.Principal) error {
	if s.External != nil || s.Control == "external" {
		return fail("externally_controlled", "Detach external control before opening this link.", 409)
	}
	if s.Owner != nil && s.CredentialID == *s.Owner && strings.HasPrefix(*s.Owner, "run:") {
		return fail("run_busy", "Wait for the Run to release this session.", 409)
	}
	if s.Control == "attention" {
		return fail("in_attention", "Resolve this session's attention before opening the link.", 409)
	}
	if s.Owner != nil && (*s.Owner != p.ID || s.Control != p.Kind || s.CredentialID != p.CredentialID && p.Kind == "agent") {
		return fail("control_busy", "Ask the current controller to release this session.", 409)
	}
	return nil
}

// Admission persists the control grant and request reservation together. Browser
// input then uses the same generation fence and cancellable operation as actions.
func (w *Workspace) admitProfileOpen(c domain.Command, p domain.Principal) (domain.CommandData, profileOpenRecord, bool, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	key := "profile.open:" + hash(canonicalJSON([]string{p.Kind, p.CredentialID, p.ID, c.RequestID}))
	fingerprint := hash(canonicalJSON(map[string]string{"type": c.Type, "profileId": c.ProfileID, "url": c.URL}))
	var record profileOpenRecord
	found, err := w.store.Get("profile-open", key, &record)
	if err != nil {
		return domain.CommandData{}, record, false, err
	}
	if found {
		if record.Fingerprint != fingerprint {
			return domain.CommandData{}, record, false, openProblem(c, fail("request_conflict", "Use a new request ID for a different link.", 409))
		}
		if record.Error != nil {
			record.Error.StatusCode = record.StatusCode
			return domain.CommandData{}, record, false, record.Error
		}
	}
	if !found {
		stored, reply, known, err := w.store.Request(key)
		if err != nil {
			return domain.CommandData{}, record, false, err
		}
		if known {
			if stored != fingerprint {
				return domain.CommandData{}, record, false, openProblem(c, fail("request_conflict", "Use a new request ID for a different link.", 409))
			}
			var receipt requestRecord
			if err := json.Unmarshal(reply, &receipt); err != nil {
				return domain.CommandData{}, record, false, err
			}
			problem := fail("replay_expired", "This reply expired. Inspect current state before a new request.", 409)
			problem.OperationID = receipt.OperationID
			return domain.CommandData{}, record, false, openProblem(c, problem)
		}
	}
	reject := func(cause error) (domain.CommandData, profileOpenRecord, bool, error) {
		problem := openProblem(c, cause)
		if !found && persistentOpenConflict(problem.Code) {
			record = profileOpenRecord{ID: key, Fingerprint: fingerprint, Error: problem, StatusCode: problem.StatusCode, ExpiresAt: time.Now().Add(10 * time.Minute)}
			if err := w.store.Set("profile-open", key, record, nil); err != nil {
				return domain.CommandData{}, record, false, err
			}
		}
		return domain.CommandData{}, record, false, problem
	}
	if err := validURL(c.URL); err != nil {
		return reject(err)
	}
	if c.URL == "about:blank" {
		return reject(fail("invalid_url", "Use an HTTP or HTTPS record address.", 400))
	}
	session, err := w.openSession(c.ProfileID)
	if err != nil {
		return reject(err)
	}
	if found && session.ID != record.SessionID {
		return reject(fail("replay_expired", "The original session ended. Inspect its receipt before a new request.", 409))
	}
	if err := openControllable(session, p); err != nil {
		return reject(err)
	}
	if len(session.AllowedOrigins) > 0 {
		target, e := domain.CanonicalOrigin(c.URL)
		allowed := false
		for _, v := range session.AllowedOrigins {
			origin, err := domain.CanonicalOrigin(v)
			if err == nil && e == nil && origin == target {
				allowed = true
				break
			}
		}
		if !allowed {
			return reject(fail("scope_violation", "The link is outside this session's allowed origins.", 403))
		}
	}
	acquired := session.Owner == nil
	lease := c.Lease
	if !acquired && (!found || !record.Acquired || c.Lease != nil) {
		if _, err := w.grantLocked(session.ID, p, c.Lease); err != nil {
			return reject(err)
		}
	}
	grantHash := ""
	if !found {
		if acquired {
			if session.Dialog != nil {
				return reject(fail("dialog_open", "Answer the open dialog before opening the link.", 409))
			}
			session.Control = p.Kind
			session.Owner = new(p.ID)
			session.CredentialID = p.CredentialID
			session.Generation++
			if p.Kind == "agent" {
				token := make([]byte, 32)
				if _, err := rand.Read(token); err != nil {
					return reject(err)
				}
				encoded := base64.RawURLEncoding.EncodeToString(token)
				grantHash = hash([]byte(encoded))
				lease = &domain.Lease{SessionID: session.ID, Owner: p.ID, Generation: session.Generation, Token: encoded}
			}
		}
		op := w.operation("", session, p, "profile.open", "Open link in profile", "running")
		record = profileOpenRecord{ID: key, Fingerprint: fingerprint, SessionID: session.ID, Generation: session.Generation, OperationID: op.ID, Acquired: acquired, ExpiresAt: time.Now().Add(10 * time.Minute)}
	}
	binding := sensitiveReplyBinding{CredentialID: p.Kind + ":" + p.CredentialID, Client: p.ID, Command: c.Type, SessionID: record.SessionID, RequestID: c.RequestID, Generation: record.Generation}
	created := false
	reply, err := w.sensitiveReply(binding, map[string]string{"profileId": c.ProfileID, "url": c.URL}, time.Now(), func() error { return nil }, func(r sensitiveReservation) bool {
		return session.Status == "running" && !session.CleanupPending && session.Owner != nil && *session.Owner == p.ID && session.Control == p.Kind && session.Generation == r.Binding.Generation
	}, func(tx *store.Tx, reservation sensitiveReservation) (any, error) {
		created = true
		record.ExpiresAt = reservation.ExpiresAt
		if acquired {
			if err := tx.SaveSession(session.ID, session.ProfileID, session.Status, session, &grantHash); err != nil {
				return nil, err
			}
		}
		op := w.operation(record.OperationID, session, p, "profile.open", "Open link in profile", "running")
		if err := tx.Set("operation", op.ID, op, nil); err != nil {
			return nil, err
		}
		if err := tx.Set("profile-open", key, record, nil); err != nil {
			return nil, err
		}
		return domain.CommandData{Session: &session, Lease: lease, OperationID: op.ID}, nil
	})
	if err != nil {
		return domain.CommandData{}, record, false, openProblem(c, err)
	}
	var data domain.CommandData
	if err := json.Unmarshal(reply, &data); err != nil {
		return data, record, false, err
	}
	if created {
		w.notifyControl(session)
		w.mu.Lock()
		w.actAttempts[record.OperationID] = true
		w.mu.Unlock()
	}
	return data, record, created, nil
}

func (w *Workspace) openProfile(ctx context.Context, c domain.Command, p domain.Principal) (result domain.CommandData, outcomeErr error) {
	admission, record, created, err := w.admitProfileOpen(c, p)
	if err != nil {
		return domain.CommandData{}, err
	}
	lease := admission.Lease
	defer func() {
		result.Lease = lease
		if outcomeErr != nil && lease != nil {
			problem := *asError(outcomeErr)
			problem.Lease = lease
			outcomeErr = &problem
		}
	}()
	defer func() {
		if err := w.attentionForScopeError(record.SessionID, outcomeErr); err != nil {
			outcomeErr = err
		}
	}()
	if !created {
		data, err := w.replayAct(requestRecord{SessionID: record.SessionID, OperationID: record.OperationID})
		data.Lease = lease
		return data, err
	}
	defer func() { w.mu.Lock(); delete(w.actAttempts, record.OperationID); w.mu.Unlock() }()
	op, err := get[domain.Operation](w.store, "operation", record.OperationID, "Open receipt is unavailable.")
	if err != nil {
		return admission, err
	}
	data := admission
	data.Lease = nil
	settle := func(status string, cause error) (domain.CommandData, error) {
		if cause != nil {
			cause = openProblem(c, cause)
		}
		result, err := w.settleAct(op, data, status, cause, true)
		result.Lease = lease
		return result, err
	}
	m := w.lock(record.SessionID)
	m.Lock()
	defer m.Unlock()
	if err := w.checkGeneration(record.SessionID, p, record.Generation, lease); err != nil {
		return settle("failed", err)
	}
	policy, err := w.inputPolicy(record.SessionID)
	if err != nil {
		return settle("failed", err)
	}
	input, cancel, err := w.beginInput(ctx, record.SessionID, p, record.Generation, lease)
	if err != nil {
		return settle("failed", err)
	}
	if err := input.Err(); err != nil {
		cancel()
		return settle("failed", err)
	}
	err = w.runtime.Act(input, record.SessionID, domain.BrowserAction{Type: "newPage", URL: c.URL}, policy)
	cancelled := input.Err() != nil
	if err == nil {
		err = input.Err()
	}
	interrupted := cancelled && ctx.Err() == nil
	cancel()
	if interrupted && !preDispatchError(err, cancelled) && asError(err).Code != "scope_violation" {
		err = fail("action_interrupted", "Control changed while input was in flight. Inspect the page before preparing another action.", 409)
	}
	if err != nil {
		status := "uncertain"
		if preDispatchError(err, cancelled) {
			status = "failed"
		}
		return settle(status, err)
	}
	if err := w.checkGeneration(record.SessionID, p, record.Generation, lease); err != nil {
		return settle("uncertain", err)
	}
	w.touch(record.SessionID)
	data.Session, err = w.sessionPointer(record.SessionID)
	if err != nil {
		return settle("uncertain", err)
	}
	return settle("succeeded", nil)
}
