package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type cleanupGrant struct {
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
	Hash       string `json:"hash"`
}

func (w *Workspace) revoke(id, control string, owner *string, reason string) (*domain.Session, error) {
	s, err := w.session(id)
	if err != nil {
		return nil, err
	}
	s.Control = control
	s.Owner = owner
	s.Generation++
	if reason == "" {
		s.AttentionReason = nil
	} else {
		s.AttentionReason = &reason
	}
	if err = w.saveSession(s, ptr("")); err != nil {
		return nil, err
	}
	w.mu.Lock()
	cancel := w.inputs[id]
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.touch(id)
	return &s, nil
}
func (w *Workspace) acquire(id, owner string, p domain.Principal) (*domain.Lease, error) {
	if owner == "" || owner != p.ID {
		return nil, fail("invalid_owner", "Lease owner must match the authenticated client.", 403)
	}
	s, err := w.running(id)
	if err != nil {
		return nil, err
	}
	if s.Control == "attention" || s.Owner != nil {
		return nil, fail("control_busy", "This session already has a controller. Retain its lease or ask a person to release it.", 409)
	}
	next, err := w.revoke(id, p.Kind, ptr(p.ID), "")
	if err != nil {
		return nil, err
	}
	token := make([]byte, 32)
	rand.Read(token)
	encoded := base64.RawURLEncoding.EncodeToString(token)
	h := hash([]byte(encoded))
	if err = w.saveSession(*next, &h); err != nil {
		return nil, err
	}
	return &domain.Lease{SessionID: id, Owner: p.ID, Generation: next.Generation, Token: encoded}, nil
}
func (w *Workspace) grant(id string, p domain.Principal, lease *domain.Lease) (int, error) {
	s, err := w.running(id)
	if err != nil {
		return 0, err
	}
	if p.Kind == "human" {
		if s.Control != "human" || s.Owner == nil || *s.Owner != p.ID {
			return 0, fail("control_busy", "Take control of this session before issuing input.", 409)
		}
		return s.Generation, nil
	}
	if lease == nil {
		return 0, fail("lease_required", "Acquire a session lease before issuing agent input.", 403)
	}
	var current domain.Session
	_, expected, e := w.store.Session(id, &current)
	if e != nil {
		return 0, e
	}
	actual := hash([]byte(lease.Token))
	if lease.SessionID != id || lease.Owner != p.ID || lease.Generation != s.Generation || expected == "" || !equalHash(expected, actual) {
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
func (w *Workspace) stopGrant(s domain.Session, p domain.Principal, lease *domain.Lease) error {
	if p.Kind == "human" || !reserved(s) {
		return nil
	}
	if !s.CleanupPending {
		_, err := w.grant(s.ID, p, lease)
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
func (w *Workspace) start(ctx context.Context, profileID string, p domain.Principal, headless bool) (domain.CommandData, error) {
	var data domain.CommandData
	w.lifecycleMu.Lock()
	profile, err := w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return data, err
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
	session := domain.Session{ID: id(), ProfileID: profileID, Engine: profile.Engine, Status: "starting", Control: p.Kind, Owner: ptr(p.ID), Generation: 1, Pages: []domain.PageInfo{}, StartedAt: now(), Metrics: defaultMetrics()}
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
	w.lifecycleMu.Unlock()
	m := w.lock(session.ID)
	m.Lock()
	defer m.Unlock()
	for _, previous := range sessions {
		if previous.ProfileID == profileID && previous.Status == "crashed" {
			if _, e := w.runtime.Stop(ctx, previous.ID); e != nil {
				return data, w.launchFailure(ctx, session.ID, fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502))
			}
			previous.CleanupPending = false
			previous.StoppedAt = ptr(now())
			w.saveSession(previous, ptr(""))
		}
	}
	engines, e := w.runtime.Engines(ctx)
	if e != nil {
		return data, w.launchFailure(ctx, session.ID, e)
	}
	available := false
	reason := "The selected browser engine is unavailable."
	for _, engine := range engines {
		if engine.ID == profile.Engine {
			available = engine.Available
			if engine.Reason != "" {
				reason = engine.Reason
			}
		}
	}
	if !available {
		return data, w.launchFailure(ctx, session.ID, fail("engine_unavailable", reason, 503))
	}
	proxy, e := w.proxy(profileID)
	if e != nil {
		return data, w.launchFailure(ctx, session.ID, e)
	}
	info, e := w.runtime.Launch(ctx, domain.RuntimeLaunch{SessionID: session.ID, Profile: profile, Proxy: proxy, DataDir: filepath.Join(w.dataDir, "profiles", profileID), Headless: headless, ArtifactDir: filepath.Join(w.dataDir, "artifacts"), UploadDir: filepath.Join(w.dataDir, "uploads")})
	if e != nil {
		return data, w.launchFailure(ctx, session.ID, e)
	}
	session, _ = w.session(session.ID)
	session.Status = "running"
	session.EngineVersion = info.Version
	session.Pages = info.Pages
	session.ActivePageID = info.ActivePageID
	session.Metrics = info.Metrics
	session.Recording = info.Recording
	if err = w.saveSession(session, nil); err != nil {
		return data, err
	}
	profile.LastUsedAt = ptr(now())
	w.store.Set("profile", profile.ID, profile, nil)
	w.touch(session.ID)
	data.Session = &session
	if p.Kind == "agent" && session.Generation == lease.Generation && session.Owner != nil && *session.Owner == p.ID {
		data.Lease = lease
	}
	return data, nil
}
func (w *Workspace) launchFailure(ctx context.Context, id string, cause error) error {
	s, _ := w.session(id)
	w.retainCleanupGrant(s)
	_, e := w.runtime.Stop(ctx, id)
	cleaned := e == nil
	s.Status = "crashed"
	s.Control = "attention"
	s.Owner = nil
	s.Generation++
	s.CleanupPending = !cleaned
	if cleaned {
		s.StoppedAt = ptr(now())
		s.AttentionReason = ptr("Browser launch failed. Check engine and proxy configuration.")
		w.store.Remove("cleanup-grant", id)
	} else {
		s.AttentionReason = ptr("Launch failed and cleanup is incomplete. Retry Stop before reopening this profile.")
	}
	w.saveSession(s, ptr(""))
	return asError(cause)
}
func (w *Workspace) stop(ctx context.Context, id string) (*domain.Session, error) {
	s, err := w.session(id)
	if err != nil {
		return nil, err
	}
	if !reserved(s) {
		return &s, nil
	}
	w.mu.Lock()
	if done := w.stopping[id]; done != nil {
		w.mu.Unlock()
		<-done
		return w.sessionPointer(id)
	}
	done := make(chan struct{})
	w.stopping[id] = done
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.stopping, id); close(done); w.mu.Unlock() }()
	w.retainCleanupGrant(s)
	next, err := w.revoke(id, "attention", nil, "Stopping browser; waiting for cleanup.")
	if err != nil {
		return nil, err
	}
	next.CleanupPending = true
	next.StoppedAt = nil
	w.saveSession(*next, ptr(""))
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
			op := w.operation(id, s, domain.Principal{Kind: "human", ID: "workspace"}, "artifact.capture", "Recording could not be retained", "failed")
			op.CompletedAt = ptr(now())
			w.store.Set("operation", op.ID, op, nil)
		}
	}
	if p, e := w.profile(s.ProfileID); e == nil && p.Mode == "quick" {
		if err = os.RemoveAll(filepath.Join(w.dataDir, "profiles", p.ID)); err != nil {
			w.cleanupFailed(id)
			return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
		}
		w.store.Remove("profile", p.ID)
	}
	stopped, _ := w.session(id)
	stopped.Status = "stopped"
	stopped.CleanupPending = false
	stopped.Owner = nil
	stopped.StoppedAt = ptr(now())
	stopped.Recording = false
	stopped.AttentionReason = nil
	w.saveSession(stopped, ptr(""))
	w.store.Remove("cleanup-grant", id)
	return &stopped, nil
}
func (w *Workspace) cleanupFailed(id string) {
	s, e := w.session(id)
	if e != nil {
		return
	}
	s.Status = "crashed"
	s.CleanupPending = true
	s.Owner = nil
	s.Control = "attention"
	s.StoppedAt = nil
	s.AttentionReason = ptr("Cleanup is incomplete. Retry Stop before reopening or changing this profile.")
	w.saveSession(s, ptr(""))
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
		if textLength(a.Selector) > 4000 || textLength(a.Ref) > 500 || textLength(a.Text) > 16000 {
			return bad()
		}
		if a.Type == "upload" && !regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`).MatchString(a.FileID) {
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
	if len(c.RequestID) > 200 {
		return data, fail("invalid_request_id", "Request ID must contain 1–200 characters.", 400)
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
		w.finishOperation(op.ID, "failed", err.Error())
		return data, err
	}
	inputCtx, cancel := context.WithCancel(ctx)
	w.setInput(c.SessionID, cancel)
	err = w.runtime.Act(inputCtx, c.SessionID, *c.Action)
	interrupted := inputCtx.Err() != nil && ctx.Err() == nil
	w.clearInput(c.SessionID)
	cancel()
	if interrupted {
		err = fail("action_interrupted", "Control changed while input was in flight. Inspect the page before retrying.", 409)
	}
	if err == nil {
		err = w.checkGeneration(c.SessionID, p, generation, c.Lease)
	}
	if err != nil {
		safe := asError(err)
		safe.Uncertain = true
		w.finishOperation(op.ID, "uncertain", safe.Message)
		return data, safe
	}
	w.finishOperation(op.ID, "succeeded", "Input dispatch completed; this is not a website transaction confirmation.")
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
		id = generateID()
	}
	return domain.Operation{ID: id, SessionID: ptr(s.ID), ProfileID: ptr(s.ProfileID), Actor: p.ID, Type: kind, Summary: summary, Status: status, CreatedAt: now()}
}
func generateID() string { return id() }
func (w *Workspace) finishOperation(id, status, detail string) {
	var op domain.Operation
	if ok, _ := w.store.Get("operation", id, &op); ok {
		op.Status = status
		op.Detail = &detail
		op.CompletedAt = ptr(now())
		w.store.Set("operation", id, op, nil)
	}
}
func errorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
