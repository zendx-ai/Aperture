package workspace

import (
	"aperture/internal/domain"
	"context"
	"os"
	"path/filepath"
	"time"
)

func (w *Workspace) State(ctx context.Context) (domain.WorkspaceState, error) {
	if err := ctx.Err(); err != nil {
		return domain.WorkspaceState{}, err
	}
	if w.closing {
		return domain.WorkspaceState{}, fail("workspace_closed", "The workspace is not open.", 503)
	}
	w.expireIdle(ctx)
	sessions, err := w.sessions()
	if err != nil {
		return domain.WorkspaceState{}, err
	}
	for _, s := range sessions {
		if s.Status != "running" {
			continue
		}
		info, err := w.runtime.Info(ctx, s.ID)
		if err == nil {
			current, e := w.session(s.ID)
			if e == nil && current.Status == "running" {
				current.EngineVersion = info.Version
				current.Pages = info.Pages
				current.ActivePageID = info.ActivePageID
				current.Metrics = info.Metrics
				current.Recording = info.Recording
				w.saveSession(current, nil)
			}
		} else {
			code := asError(err).Code
			if code == "session_closed" || code == "session_not_found" {
				if err := w.lostSession(ctx, s.ID); err != nil {
					return domain.WorkspaceState{}, err
				}
			}
		}
	}
	sessions, err = w.sessions()
	if err != nil {
		return domain.WorkspaceState{}, err
	}
	var state domain.WorkspaceState
	if err = w.store.List("profile", &state.Profiles); err != nil {
		return state, err
	}
	state.Sessions = limitSessions(sessions, 100)
	if err = w.store.List("collection", &state.Collections); err != nil {
		return state, err
	}
	for i := range state.Collections {
		state.Collections[i] = normalizeCollection(state.Collections[i])
	}
	if err = w.store.List("proposal", &state.Proposals); err != nil {
		return state, err
	}
	state.Proposals = limitProposals(state.Proposals, 200)
	if err = w.store.List("operation", &state.Operations); err != nil {
		return state, err
	}
	state.Operations = limitOperations(state.Operations, 300)
	if err = w.store.List("artifact", &state.Artifacts); err != nil {
		return state, err
	}
	if err = w.store.List("checkpoint", &state.Checkpoints); err != nil {
		return state, err
	}
	state.Engines, err = w.runtime.Engines(ctx)
	if err != nil {
		return state, asError(err)
	}
	state.Settings, err = w.settings()
	if err != nil {
		return state, err
	}
	state.Version = "0.1.0"
	if state.Profiles == nil {
		state.Profiles = []domain.Profile{}
	}
	if state.Sessions == nil {
		state.Sessions = []domain.Session{}
	}
	if state.Collections == nil {
		state.Collections = []domain.Collection{}
	}
	if state.Proposals == nil {
		state.Proposals = []domain.Proposal{}
	}
	if state.Operations == nil {
		state.Operations = []domain.Operation{}
	}
	if state.Artifacts == nil {
		state.Artifacts = []domain.Artifact{}
	}
	if state.Checkpoints == nil {
		state.Checkpoints = []domain.Checkpoint{}
	}
	if state.Engines == nil {
		state.Engines = []domain.EngineStatus{}
	}
	return publicState(state), nil
}

func (w *Workspace) expireIdle(ctx context.Context) {
	settings, _ := w.settings()
	if settings.IdleTimeoutMinutes == 0 {
		return
	}
	sessions, _ := w.sessions()
	cutoff := time.Now().Add(-time.Duration(settings.IdleTimeoutMinutes) * time.Minute)
	for _, s := range sessions {
		if s.Status != "running" || s.Control != "agent" {
			continue
		}
		w.mu.Lock()
		at, ok := w.activity[s.ID]
		busy := w.inputs[s.ID] != nil || w.stopping[s.ID] != nil
		w.mu.Unlock()
		if busy {
			continue
		}
		if !ok {
			at, _ = time.Parse(time.RFC3339Nano, s.StartedAt)
		}
		if at.Before(cutoff) {
			current, err := w.session(s.ID)
			if err == nil && current.Status == "running" && current.Control == "agent" {
				_, _ = w.stop(ctx, s.ID)
			}
		}
	}
}
func (w *Workspace) lostSession(ctx context.Context, id string) error {
	m := w.lock(id)
	m.Lock()
	defer m.Unlock()
	s, err := w.session(id)
	if err != nil || !active(s) {
		return err
	}
	w.retainCleanupGrant(s)
	if _, err := w.revoke(id, "attention", nil, "The browser closed outside the workspace. Inspect saved state before continuing."); err != nil {
		return err
	}
	s, err = w.session(id)
	if err != nil {
		return err
	}
	s.Status = "crashed"
	s.CleanupPending = true
	s.StoppedAt = nil
	s.Recording = false
	if err := w.saveSession(s, ptr("")); err != nil {
		return err
	}
	var proposals []domain.Proposal
	if err := w.store.List("proposal", &proposals); err != nil {
		return err
	}
	paired := make(map[string]bool, len(proposals))
	for _, p := range proposals {
		paired[p.ID] = true
		if p.SessionID == id && p.Status == "executing" {
			p.Status = "uncertain"
			p.Error = ptr("Browser closed before verification.")
			p.UpdatedAt = now()
			if err := w.transitionProposal(p, "uncertain", *p.Error, true); err != nil {
				return err
			}
		}
	}
	var ops []domain.Operation
	if err := w.store.List("operation", &ops); err != nil {
		return err
	}
	for _, op := range ops {
		if paired[op.ID] || op.SessionID == nil || *op.SessionID != id || op.Status != "running" {
			continue
		}
		op.Status = "uncertain"
		op.Detail = ptr("Browser closed before the outcome could be verified.")
		op.CompletedAt = ptr(now())
		if err := w.store.Set("operation", op.ID, op, nil); err != nil {
			return err
		}
	}
	_, err = w.runtime.Stop(ctx, id)
	if err == nil {
		if p, e := w.profile(s.ProfileID); e == nil && p.Mode == "quick" {
			if os.RemoveAll(filepath.Join(w.dataDir, "profiles", p.ID)) == nil {
				if err := w.store.Remove("profile", p.ID); err != nil {
					return err
				}
			}
		}
		s.CleanupPending = false
		s.StoppedAt = ptr(now())
		if err := w.saveSession(s, ptr("")); err != nil {
			return err
		}
		if err := w.store.Remove("cleanup-grant", id); err != nil {
			return err
		}
	}
	return nil
}
func limitSessions(v []domain.Session, n int) []domain.Session {
	out := []domain.Session{}
	completed := 0
	for _, s := range v {
		if reserved(s) || s.Status == "crashed" {
			out = append(out, s)
		} else if completed < n {
			out = append(out, s)
			completed++
		}
	}
	return out
}
func limitProposals(v []domain.Proposal, n int) []domain.Proposal {
	out := []domain.Proposal{}
	completed := 0
	for _, p := range v {
		if p.Status == "pending" || p.Status == "executing" || p.Status == "uncertain" {
			out = append(out, p)
		} else if completed < n {
			out = append(out, p)
			completed++
		}
	}
	return out
}
func limitOperations(v []domain.Operation, n int) []domain.Operation {
	out := []domain.Operation{}
	completed := 0
	for _, o := range v {
		if o.Status == "running" || o.Status == "waiting" || o.Status == "uncertain" {
			out = append(out, o)
		} else if completed < n {
			out = append(out, o)
			completed++
		}
	}
	return out
}
