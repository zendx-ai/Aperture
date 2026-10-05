package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type cleanupGrant struct {
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
	Hash       string `json:"hash"`
}

func (w *Workspace) retainCleanupGrant(s domain.Session) {
	if s.Control != "agent" || s.Owner == nil {
		return
	}
	var prior cleanupGrant
	if ok, _ := w.store.Get("cleanup-grant", s.ID, &prior); ok {
		return
	}
	var current domain.Session
	_, h, err := w.store.Session(s.ID, &current)
	if err == nil && h != "" {
		w.store.Set("cleanup-grant", s.ID, cleanupGrant{Owner: *s.Owner, Generation: s.Generation, Hash: h}, nil)
	}
}
func (w *Workspace) stopGrantLocked(s domain.Session, p domain.Principal, lease *domain.Lease) error {
	if p.Kind == "run-cleanup" {
		if s.CredentialID != p.CredentialID || !runMayStopSession(s, strings.TrimPrefix(p.ID, "run:")) {
			return fail("control_busy", "Session control changed; cleanup requires current human control.", 409)
		}
		return nil
	}
	if p.Kind == "human" || !reserved(s) {
		return nil
	}
	if s.CredentialID != p.CredentialID {
		return fail("stale_lease", "This cleanup lease belongs to another credential. Ask a person to recover the session.", 403)
	}
	if !s.CleanupPending {
		_, err := w.grantLocked(s.ID, p, lease)
		return err
	}
	if lease == nil {
		return fail("lease_required", "Provide the original control lease to retry cleanup, or ask a person to stop the session.", 403)
	}
	var g cleanupGrant
	ok, err := w.store.Get("cleanup-grant", s.ID, &g)
	if err != nil {
		return err
	}
	if !ok || lease.SessionID != s.ID || lease.Owner != p.ID || g.Owner != p.ID || lease.Generation != g.Generation || !equalHash(g.Hash, hash([]byte(lease.Token))) {
		return fail("stale_lease", "This lease cannot authorize cleanup. Ask a person to retry Stop.", 409)
	}
	return nil
}
func (w *Workspace) stopCrashedSessions(ctx context.Context, sessions []domain.Session, profileID string) error {
	for _, s := range sessions {
		if s.ProfileID == profileID && s.Status == "crashed" && !confirmedClean(s) {
			if _, err := w.runtime.Stop(ctx, s.ID); err != nil {
				return fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502)
			}
		}
	}
	return nil
}
func (w *Workspace) startScoped(ctx context.Context, profileID string, p domain.Principal, headless bool, inputMode domain.InputMode, origins []string, expectedProfileDigest string) (domain.CommandData, error) {
	var data domain.CommandData
	w.lifecycleMu.Lock()
	profile, err := w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return data, err
	}
	if expectedProfileDigest != "" {
		digest, e := w.profileExecutionDigest(profile)
		if e != nil {
			w.lifecycleMu.Unlock()
			return data, e
		}
		if digest != expectedProfileDigest {
			w.lifecycleMu.Unlock()
			return data, fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
		}
	}
	if err = w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return data, err
	}
	settings, _ := w.settings()
	sessions, _ := w.sessions()
	count := 0
	for _, s := range sessions {
		if reserved(s) {
			count++
		}
	}
	if count >= settings.MaxSessions {
		w.lifecycleMu.Unlock()
		return data, fail("capacity_exceeded", "Stop a session before starting another.", 409)
	}
	token := make([]byte, 32)
	rand.Read(token)
	leaseToken := base64.RawURLEncoding.EncodeToString(token)
	session := domain.Session{CredentialID: p.CredentialID, ID: newID(), ProfileID: profileID, Engine: profile.Engine, Status: "starting", Control: p.Kind, Owner: new(p.ID), Generation: 1, Pages: []domain.PageInfo{}, StartedAt: now(), Metrics: defaultMetrics()}
	session.InputMode = inputMode
	lease := &domain.Lease{SessionID: session.ID, Owner: p.ID, Generation: 1, Token: leaseToken}
	h := ""
	if p.Kind == "agent" {
		h = hash([]byte(leaseToken))
	}
	if err = w.saveSession(session, &h); err != nil {
		w.lifecycleMu.Unlock()
		if strings.Contains(err.Error(), "UNIQUE") {
			return data, fail("profile_busy", "Stop this profile before opening another session.", 409)
		}
		return data, err
	}
	data.Session = &session
	data.Lease = lease
	w.lifecycleMu.Unlock()
	m := w.lock(session.ID)
	m.Lock()
	defer m.Unlock()
	for _, previous := range sessions {
		if previous.ProfileID == profileID && previous.Status == "crashed" && !confirmedClean(previous) {
			if _, e := w.runtime.Stop(ctx, previous.ID); e != nil {
				return data, w.launchFailure(ctx, session.ID, false, fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502))
			}
			previous.CleanupPending = false
			previous.StoppedAt = new(now())
			w.saveSession(previous, new(""))
		}
	}
	// Launch validates the selected engine. Discovering optional engines must
	// never delay or reject a native session.
	proxy, e := w.proxy(profileID)
	if e != nil {
		return data, w.launchFailure(ctx, session.ID, false, e)
	}
	if len(origins) > 0 {
		profile.StartURL = "about:blank"
	}
	info, e := w.runtime.Launch(ctx, domain.RuntimeLaunch{AllowedOrigins: origins, SessionID: session.ID, Profile: profile, Proxy: proxy, DataDir: filepath.Join(w.dataDir, "profiles", profileID), Headless: headless, ArtifactDir: filepath.Join(w.dataDir, "artifacts"), UploadDir: filepath.Join(w.dataDir, "uploads")})
	if e != nil {
		return data, w.launchFailure(ctx, session.ID, true, e)
	}
	updated, err := w.updateSession(session.ID, nil, func(s *domain.Session) {
		s.Status = "running"
		s.EngineVersion = info.Version
		s.EngineFamily = info.EngineFamily
		s.Qualification = info.Qualification
		s.KeychainMode = info.KeychainMode
		s.Pages = info.Pages
		s.ActivePageID = info.ActivePageID
		s.Metrics = info.Metrics
		s.Recording = info.Recording
	})
	if err != nil {
		return data, w.launchFailure(ctx, session.ID, true, err)
	}
	session = *updated
	profile.LastUsedAt = new(now())
	w.store.Set("profile", profile.ID, profile, nil)
	w.touch(session.ID)
	data.Session = &session
	if p.Kind == "agent" && session.Generation == lease.Generation && session.Owner != nil && *session.Owner == p.ID {
		data.Lease = lease
	}
	return data, nil
}

// launchFailure records a failed start. Before Runtime.Launch is called no
// browser exists, so the session is clean without asking the runtime for proof.
func (w *Workspace) launchFailure(ctx context.Context, id string, launched bool, cause error) error {
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil {
		w.controlMu.Unlock()
		return err
	}
	w.retainCleanupGrant(s)
	w.controlMu.Unlock()
	var cleanupErr error
	if launched {
		_, cleanupErr = w.runtime.Stop(context.Background(), id)
	}
	_, err = w.updateSession(id, new(""), func(s *domain.Session) {
		s.Status = "crashed"
		s.Control = "attention"
		s.Owner = nil
		s.Generation++
		s.CleanupPending = cleanupErr != nil
		if cleanupErr == nil {
			s.StoppedAt = new(now())
			s.AttentionReason = new("Browser launch failed. Check engine and proxy configuration.")
		} else {
			s.AttentionReason = new("Launch failed and cleanup is incomplete. Retry Stop before reopening this profile.")
		}
	})
	if err != nil {
		return err
	}
	if cleanupErr == nil {
		if err = w.store.Remove("cleanup-grant", id); err != nil {
			return err
		}
	}
	return asError(cause)
}
func (w *Workspace) stop(ctx context.Context, id string) (*domain.Session, error) {
	return w.stopAuthorized(ctx, id, nil, nil, nil)
}
func (w *Workspace) stopAuthorized(ctx context.Context, id string, p *domain.Principal, lease *domain.Lease, idleCutoff *time.Time) (*domain.Session, error) {
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil {
		w.controlMu.Unlock()
		return nil, err
	}
	if idleCutoff != nil {
		w.mu.Lock()
		at, ok := w.activity[id]
		busy := w.inputs[id] != nil || w.stopping[id] != nil
		w.mu.Unlock()
		if !ok {
			at, _ = time.Parse(time.RFC3339Nano, s.StartedAt)
		}
		if s.Status != "running" || s.Control != "agent" || busy || !at.Before(*idleCutoff) {
			w.controlMu.Unlock()
			return &s, nil
		}
	}
	if p != nil {
		if err = w.stopGrantLocked(s, *p, lease); err != nil {
			w.controlMu.Unlock()
			return nil, err
		}
	}
	if !reserved(s) {
		w.controlMu.Unlock()
		return &s, nil
	}
	w.mu.Lock()
	if done := w.stopping[id]; done != nil {
		w.mu.Unlock()
		w.controlMu.Unlock()
		select {
		case <-done:
			return w.sessionPointer(id)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	done := make(chan struct{})
	w.stopping[id] = done
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.stopping, id); close(done); w.mu.Unlock() }()
	w.retainCleanupGrant(s)
	s.CleanupPending = true
	s.StoppedAt = nil
	_, err = w.revokeLocked(s, "attention", nil, "Stopping browser; waiting for cleanup.")
	w.controlMu.Unlock()
	if err != nil {
		return nil, err
	}
	m := w.lock(id)
	m.Lock()
	defer m.Unlock()
	artifacts, err := w.runtime.Stop(ctx, id)
	if err != nil {
		w.cleanupFailed(id)
		return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
	}
	for _, a := range artifacts {
		if _, e := w.runtimeArtifact(a, s.ProfileID); e != nil {
			op := w.operation("", s, domain.Principal{Kind: "human", ID: "workspace"}, "artifact.capture", "Recording could not be retained", "failed")
			op.CompletedAt = new(now())
			if err = w.store.Set("operation", op.ID, op, nil); err != nil {
				return nil, err
			}
		}
	}
	if profile, e := w.profile(s.ProfileID); e == nil && profile.Mode == "quick" {
		if err = os.RemoveAll(filepath.Join(w.dataDir, "profiles", profile.ID)); err != nil {
			w.cleanupFailed(id)
			return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
		}
		if err = w.store.Remove("profile", profile.ID); err != nil {
			return nil, err
		}
	}
	stopped, err := w.updateSession(id, new(""), func(s *domain.Session) {
		s.Status = "stopped"
		s.CleanupPending = false
		s.Owner = nil
		s.StoppedAt = new(now())
		s.Recording = false
		s.AttentionReason = nil
	})
	if err != nil {
		return nil, err
	}
	if err = w.store.Remove("cleanup-grant", id); err != nil {
		return nil, err
	}
	return stopped, nil
}
func (w *Workspace) cleanupFailed(id string) {
	_, _ = w.updateSession(id, new(""), func(s *domain.Session) {
		s.Status = "crashed"
		s.CleanupPending = true
		s.Owner = nil
		s.Control = "attention"
		s.StoppedAt = nil
		s.AttentionReason = new("Cleanup is incomplete. Retry Stop before reopening or changing this profile.")
	})
}
func validateAction(a *domain.BrowserAction) error {
	if a == nil {
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	bad := func() error { return fail("invalid_action", "Browser action is invalid.", 400) }
	if a.Revision != nil && *a.Revision < 0 {
		return bad()
	}
	switch a.Type {
	case "navigate":
		if a.URL == "" || textLength(a.URL) > 8000 {
			return bad()
		}
		return validURL(a.URL)
	case "newPage":
		if textLength(a.URL) > 8000 {
			return bad()
		}
		if a.URL != "" {
			return validURL(a.URL)
		}
	case "click", "fill", "type", "upload":
		if a.Ref == "" && a.Selector == "" {
			return fail("invalid_action", "Provide an observed reference or selector.", 400)
		}
		if !validSelector(a.Selector) || textLength(a.Ref) > 500 || textLength(a.Text) > 16000 {
			return bad()
		}
		if a.Type == "upload" && !managedFileID.MatchString(a.FileID) {
			return bad()
		}
	case "press":
		if a.Key == "" || textLength(a.Key) > 100 {
			return bad()
		}
	case "scroll":
		if a.Y == nil || *a.Y < -50000 || *a.Y > 50000 || a.X != nil && (*a.X < -50000 || *a.X > 50000) {
			return bad()
		}
	case "back", "forward", "reload":
	case "switchPage", "closePage":
		if a.PageID == "" || textLength(a.PageID) > 200 {
			return bad()
		}
	case "pointer":
		if a.X == nil || a.Y == nil || *a.X < 0 || *a.Y < 0 || *a.X > 100000 || *a.Y > 100000 || a.Button != "" && a.Button != "left" && a.Button != "right" {
			return bad()
		}
	default:
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	return nil
}
func (w *Workspace) actCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	if err := validateAction(c.Action); err != nil {
		return data, err
	}
	canonical := canonicalJSON(map[string]any{"type": c.Type, "sessionId": c.SessionID, "action": c.Action})
	h := hash(canonical)
	if c.RequestID != "" {
		old, err := w.previousRequest(c.RequestID, h)
		if err != nil {
			return data, err
		}
		if old != nil {
			data.Session, err = w.sessionPointer(c.SessionID)
			return data, err
		}
	}
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return data, err
	}
	session, _ := w.session(c.SessionID)
	op := w.operation("", session, p, "session.act", "Browser "+c.Action.Type, "running")
	err = w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("operation", op.ID, op, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return tx.SaveRequest(c.RequestID, h, requestRecord{SessionID: c.SessionID, OperationID: op.ID})
		}
		return nil
	})
	if err != nil {
		if c.RequestID != "" {
			if old, e := w.previousRequest(c.RequestID, h); e == nil && old != nil {
				data.Session, e = w.sessionPointer(c.SessionID)
				return data, e
			}
		}
		return data, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	if err = w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
		if saveErr := w.finishOperation(op.ID, "failed", err.Error()); saveErr != nil {
			return data, saveErr
		}
		return data, err
	}
	policy, err := w.inputPolicy(c.SessionID)
	if err != nil {
		if saveErr := w.finishOperation(op.ID, "failed", err.Error()); saveErr != nil {
			return data, saveErr
		}
		return data, err
	}
	inputCtx, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	if err != nil {
		if saveErr := w.finishOperation(op.ID, "failed", err.Error()); saveErr != nil {
			return data, saveErr
		}
		return data, err
	}
	err = w.runtime.Act(inputCtx, c.SessionID, *c.Action, policy)
	if err == nil {
		err = inputCtx.Err()
	}
	interrupted := inputCtx.Err() != nil && ctx.Err() == nil
	cancel()
	if interrupted {
		err = fail("action_interrupted", "Control changed while input was in flight. Inspect the page before retrying.", 409)
	}
	if err == nil {
		err = w.checkGeneration(c.SessionID, p, generation, c.Lease)
	}
	if err != nil {
		safe := asError(err)
		if saveErr := w.finishOperation(op.ID, "uncertain", safe.Message); saveErr != nil {
			return data, fail("receipt_failed", "Input may have run, but its receipt could not be saved. Inspect before retrying.", 500)
		}
		return data, safe
	}
	if err := w.finishOperation(op.ID, "succeeded", "Input dispatch completed; this is not a website transaction confirmation."); err != nil {
		return data, fail("receipt_failed", "Input may have run, but its receipt could not be saved. Inspect before retrying.", 500)
	}
	w.touch(c.SessionID)
	data.Session, err = w.sessionPointer(c.SessionID)
	return data, err
}

type requestRecord struct {
	ProposalID  string `json:"proposalId,omitempty"`
	OperationID string `json:"operationId,omitempty"`
	SessionID   string `json:"sessionId"`
}

func (w *Workspace) previousRequest(key, h string) (*requestRecord, error) {
	stored, result, found, err := w.store.Request(key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	if stored != h {
		return nil, fail("request_conflict", "This request ID was already used with a different command.", 409)
	}
	var record requestRecord
	if err = json.Unmarshal(result, &record); err != nil {
		return nil, err
	}
	return &record, nil
}
func (w *Workspace) operation(id string, s domain.Session, p domain.Principal, kind, summary, status string) domain.Operation {
	if id == "" {
		id = newID()
	}
	return domain.Operation{ID: id, SessionID: new(s.ID), ProfileID: new(s.ProfileID), Actor: p.ID, Type: kind, Summary: summary, Status: status, CreatedAt: now()}
}
func (w *Workspace) finishOperation(id, status, detail string) error {
	var op domain.Operation
	ok, err := w.store.Get("operation", id, &op)
	if err != nil {
		return err
	}
	if !ok {
		return fail("operation_missing", "Operation receipt is unavailable.", 500)
	}
	op.Status = status
	op.Detail = &detail
	op.CompletedAt = new(now())
	return w.store.Set("operation", id, op, nil)
}
