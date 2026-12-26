package workspace

import (
	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Human state refresh and preflight inspect the live tab just as human input
// does. Agent reads keep the original origin restrictions.
func inspectionContext(ctx context.Context, p domain.Principal) context.Context {
	if p.Kind == "human" && p.ID != "" {
		return domain.HumanInputContext(ctx)
	}
	return ctx
}

func (w *Workspace) State(ctx context.Context) (domain.WorkspaceState, error) {
	return w.StateFor(ctx, domain.Principal{})
}

func (w *Workspace) StateFor(ctx context.Context, viewer domain.Principal) (domain.WorkspaceState, error) {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return domain.WorkspaceState{}, err
	}
	defer done()
	return w.state(ctx, viewer)
}

func applyLiveSession(s *domain.Session, info domain.RuntimeSessionInfo) {
	s.RuntimeEnabled = info.RuntimeEnabled
	s.RuntimeEnabledReason = info.RuntimeEnabledReason
	s.EngineVersion = info.Version
	s.Pages = info.Pages
	s.ActivePageID = info.ActivePageID
	s.Metrics = info.Metrics
	s.Recording = info.Recording
	if info.Identity.Coverage != "" {
		s.Identity = info.Identity
	}
	s.Geometry = info.Geometry
}

func (w *Workspace) refreshLiveSession(ctx context.Context, s *domain.Session) error {
	if s == nil || s.Status != "running" || s.CleanupPending {
		return nil
	}
	info, err := w.runtime.Info(ctx, s.ID)
	if err == nil {
		applyLiveSession(s, info)
		return nil
	}
	code := asError(err).Code
	if code != "session_closed" && code != "session_not_found" {
		return nil
	}
	if err := w.lostSession(ctx, s.ID); err != nil {
		return err
	}
	updated, err := w.session(s.ID)
	if err == nil {
		*s = updated
	}
	return nil
}

func (w *Workspace) state(ctx context.Context, viewer ...domain.Principal) (domain.WorkspaceState, error) {
	if err := ctx.Err(); err != nil {
		return domain.WorkspaceState{}, err
	}
	principal := domain.Principal{}
	if len(viewer) != 0 {
		principal = viewer[0]
	}
	inspect := inspectionContext(ctx, principal)
	live := map[string]domain.RuntimeSessionInfo{}
	sessions, err := w.sessions()
	if err != nil {
		return domain.WorkspaceState{}, err
	}
	for _, s := range sessions {
		if s.Status != "running" {
			continue
		}
		info, err := w.runtime.Info(inspect, s.ID)
		if err == nil {
			live[s.ID] = info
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
	for i := range sessions {
		s := &sessions[i]
		if info, ok := live[s.ID]; ok && s.Status == "running" && !s.CleanupPending {
			applyLiveSession(s, info)
		}
	}
	state := domain.WorkspaceState{WorkspaceID: w.workspaceID}
	if err = w.store.List("profile", &state.Profiles); err != nil {
		return state, err
	}
	if state.Profiles == nil {
		state.Profiles = []domain.Profile{}
	}
	if err = w.store.List("proxy", &state.Proxies); err != nil {
		return state, err
	}
	if state.Proxies == nil {
		state.Proxies = []domain.Proxy{}
	}
	sort.Slice(state.Proxies, func(i, j int) bool {
		if state.Proxies[i].CreatedAt != state.Proxies[j].CreatedAt {
			return state.Proxies[i].CreatedAt > state.Proxies[j].CreatedAt
		}
		return state.Proxies[i].ID > state.Proxies[j].ID
	})
	state.ProxyCount = len(state.Proxies)
	if len(state.Proxies) > 500 {
		state.Proxies = state.Proxies[:500]
		state.ProxiesTruncated = true
	}
	if err = w.store.List("group", &state.Groups); err != nil {
		return state, err
	}
	if state.Groups == nil {
		state.Groups = []domain.Group{}
	}
	if err = w.store.List("template", &state.Templates); err != nil {
		return state, err
	}
	if state.Templates == nil {
		state.Templates = []domain.Template{}
	}
	if err = w.store.List("bulk", &state.BulkOperations); err != nil {
		return state, err
	}
	if state.BulkOperations == nil {
		state.BulkOperations = []domain.BulkOperation{}
	}
	state.BulkOperations = limitSettled(state.BulkOperations, 50, func(b domain.BulkOperation) bool {
		return b.Status == "running" || b.Status == "pending"
	})
	state.Sessions = limitSettled(sessions, 100, func(s domain.Session) bool {
		return reserved(s) || s.Status == "crashed"
	})
	state.Collections, err = w.store.CollectionSummaries()
	if err != nil {
		return state, err
	}
	if err = w.store.List("proposal", &state.Proposals); err != nil {
		return state, err
	}
	state.Proposals = limitSettled(state.Proposals, 200, func(p domain.Proposal) bool {
		return p.Status == "pending" || p.Status == "executing" || p.Status == "uncertain"
	})
	state.Operations, state.OperationCount, err = w.store.StateOperations()
	if err != nil {
		return state, err
	}
	state.OperationsOmitted = state.OperationCount - len(state.Operations)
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
	canvasProfiles := map[string]string{}
	for _, p := range state.Profiles {
		if p.Engine == "native-fingerprint" {
			canvasProfiles[p.ID] = filepath.Join(w.dataDir, "profiles", p.ID)
		}
	}
	state.ProfileEngines, err = w.runtime.ProfileEngines(ctx, canvasProfiles)
	if err != nil {
		return state, asError(err)
	}
	state.Settings, err = w.settings()
	if err != nil {
		return state, err
	}
	tasks, e := w.store.TaskSummaries()
	if e != nil {
		return state, e
	}
	state.TaskCount = len(tasks)
	state.Tasks = tasks
	if len(state.Tasks) > 100 {
		state.Tasks = state.Tasks[:100]
	}
	state.TasksOmitted = state.TaskCount - len(state.Tasks)
	runs, e := w.store.RunSummaries()
	if e != nil {
		return state, e
	}
	state.RunCount = len(runs)
	state.Runs = []domain.RunSummary{}
	for _, r := range runs {
		if !r.Status.Terminal() {
			state.UnresolvedRunCount++
		}
	}
	for _, priority := range []int{0, 1, 2} {
		for _, r := range runs {
			rank := 1
			if r.Status == "running" || r.Status == "waiting-human" || r.Status == "pausing" || r.Status == "cancelling" {
				rank = 0
			} else if r.Status.Terminal() {
				rank = 2
			}
			if rank == priority && len(state.Runs) < 100 {
				state.Runs = append(state.Runs, r)
			}
		}
	}
	state.RunsOmitted = state.RunCount - len(state.Runs)
	attention, e := w.listAttention(domain.Command{}, principal)
	if e != nil {
		return state, e
	}
	state.Attention = &domain.AttentionSummary{Count: attention.Total, Items: attention.Items}
	state.ReconciliationCount, e = w.store.ReconciliationCount()
	if e != nil {
		return state, e
	}
	state.Reconciliations, e = w.reconciliations()
	if e != nil {
		return state, e
	}
	if len(state.Reconciliations) > 100 {
		state.Reconciliations = state.Reconciliations[:100]
	}

	state.Version = buildinfo.Current().Version
	if state.Engines == nil {
		state.Engines = []domain.EngineStatus{}
	}
	addInputPacing(&state)
	return publicState(state), nil
}

func (w *Workspace) expireIdle(ctx context.Context) {
	settings, err := w.settings()
	if err != nil || settings.IdleTimeoutMinutes == 0 {
		return
	}
	sessions, err := w.sessions()
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-time.Duration(settings.IdleTimeoutMinutes) * time.Minute)
	for _, s := range sessions {
		if s.Status == "running" && s.Control == "agent" {
			_, _ = w.stopAuthorized(ctx, s.ID, nil, nil, &cutoff)
		}
	}
}
func (w *Workspace) lostSession(ctx context.Context, id string) error {
	m := w.lock(id)
	m.Lock()
	defer m.Unlock()
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil || !active(s) {
		w.controlMu.Unlock()
		return err
	}
	w.retainCleanupGrant(s)
	s.Status = "crashed"
	s.Dialog = nil
	s.FailureReason = new("The browser closed outside the workspace. Inspect saved state before continuing.")
	s.CleanupPending = true
	s.StoppedAt = nil
	s.Recording = false
	updated, err := w.revokeLocked(s, "attention", nil, "The browser closed outside the workspace. Inspect saved state before continuing.")
	w.controlMu.Unlock()
	if err != nil {
		return err
	}
	s = *updated
	if err = w.interruptSavedDownloads(id, "browser_closed"); err != nil {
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
			p.Error = new("Browser closed before verification.")
			p.UpdatedAt = now()
			if err := w.transitionProposal(p, "uncertain", *p.Error, true); err != nil {
				return err
			}
		}
	}
	ops, err := w.store.UnsettledOperations()
	if err != nil {
		return err
	}
	for _, op := range ops {
		if paired[op.ID] || op.SessionID == nil || *op.SessionID != id || op.Status != "running" {
			continue
		}
		op.Status = "uncertain"
		op.Detail = new("Browser closed before the outcome could be verified.")
		op.CompletedAt = new(now())
		if err := w.store.Set("operation", op.ID, op, nil); err != nil {
			return err
		}
	}
	_, err = w.runtime.Stop(ctx, id)
	if err == nil {
		if p, e := w.profile(s.ProfileID); e == nil && p.Disposable {
			if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", p.ID)); err != nil {
				return err
			}
			if err := w.store.Remove("profile", p.ID); err != nil {
				return err
			}
		}
		if _, err := w.updateSession(id, new(""), func(s *domain.Session) { s.CleanupPending = false; s.StoppedAt = new(now()) }); err != nil {
			return err
		}
		if err := w.store.Remove("cleanup-grant", id); err != nil {
			return err
		}
	}
	return nil
}
func limitSettled[T any](values []T, n int, unsettled func(T) bool) []T {
	out := []T{}
	completed := 0
	for _, value := range values {
		if unsettled(value) {
			out = append(out, value)
		} else if completed < n {
			out = append(out, value)
			completed++
		}
	}
	return out
}
