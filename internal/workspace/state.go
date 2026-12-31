package workspace

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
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
	return w.state(ctx, viewer, true)
}

func applyLiveSession(s *domain.Session, info domain.RuntimeSessionInfo) {
	s.RuntimeEnabled = info.RuntimeEnabled
	s.RuntimeEnabledReason = info.RuntimeEnabledReason
	if s.Challenge != nil && s.Challenge.Phase == "manual_attention" && (info.Challenge == nil || info.Challenge.Phase != "manual_attention") {
		// Manual attention is a workspace decision; a later runtime snapshot
		// claiming solved must not silently clear it without destination evidence.
	} else {
		s.Challenge = domain.CloneChallengeState(info.Challenge)
	}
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
	if s == nil {
		return nil
	}
	if s.Status == "running" && !s.CleanupPending {
		info, err := w.runtime.Info(ctx, s.ID)
		if err == nil {
			applyLiveSession(s, info)
			if domain.IsHumanInput(ctx) {
				return nil
			}
		} else {
			switch asError(err).Code {
			case "session_closed", "session_not_found":
				if err := w.lostSession(ctx, s.ID); err != nil {
					hideExcludedPageSnapshot(s)
					return err
				}
				if updated, err := w.session(s.ID); err == nil {
					*s = updated
				}
			}
		}
	}
	hideExcludedPageSnapshot(s)
	return nil
}

// Inspect independent browsers concurrently. Apply any crash transitions in
// session order before opening the state snapshot, outside the worker pool.
func (w *Workspace) inspectWindows(ctx context.Context, principal domain.Principal) (map[string]domain.RuntimeSessionInfo, error) {
	ids, err := w.store.RunningSessionIDs(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	inspect := inspectionContext(ctx, principal)
	type reply struct {
		info domain.RuntimeSessionInfo
		err  error
	}
	replies := make([]reply, len(ids))
	workers := min(4, len(ids))
	read := func(offset int) {
		for i := offset; i < len(ids) && ctx.Err() == nil; i += workers {
			replies[i].info, replies[i].err = w.runtime.Info(inspect, ids[i])
		}
	}
	// The common single-window refresh needs no additional goroutine.
	var group sync.WaitGroup
	for offset := 1; offset < workers; offset++ {
		group.Go(func() { read(offset) })
	}
	read(0)
	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	live := make(map[string]domain.RuntimeSessionInfo, len(ids))
	for i, r := range replies {
		if r.err == nil {
			live[ids[i]] = r.info
			continue
		}
		switch asError(r.err).Code {
		case "session_closed", "session_not_found":
			if err := w.lostSession(ctx, ids[i]); err != nil {
				return nil, err
			}
		}
	}
	return live, nil
}

func (w *Workspace) state(ctx context.Context, principal domain.Principal, inspectLiveWindows bool) (domain.WorkspaceState, error) {
	if err := ctx.Err(); err != nil {
		return domain.WorkspaceState{}, err
	}
	var live map[string]domain.RuntimeSessionInfo
	if inspectLiveWindows {
		var err error
		live, err = w.inspectWindows(ctx, principal)
		if err != nil {
			return domain.WorkspaceState{}, err
		}
	}
	snapshot, err := w.store.ReadWorkspaceState(ctx)
	if err != nil {
		return domain.WorkspaceState{}, err
	}
	state := snapshot.Data
	state.WorkspaceID = w.workspaceID
	if snapshot.HasSettings {
		state.Settings = normalizeWorkspaceSettings(state.Settings)
	} else {
		state.Settings = defaults()
	}
	sessions := state.Sessions
	state.Capacity = workspaceCapacity(state.Settings.MaxSessions, sessions, principal)
	if !validSessionLimit(state.Settings.MaxSessions) {
		// Keep Settings and existing session controls reachable on cold start.
		state.Capacity.Unavailable = true
		state.Capacity.Available = 0
	}
	for i := range sessions {
		s := &sessions[i]
		if info, ok := live[s.ID]; ok && s.Status == "running" && !s.CleanupPending {
			applyLiveSession(s, info)
			if principal.Kind == "human" && principal.ID != "" {
				continue
			}
		}
		hideExcludedPageSnapshot(s)
	}
	state.BulkOperations = limitSettled(state.BulkOperations, 50, func(b domain.BulkOperation) bool {
		return b.Status == "running" || b.Status == "pending"
	})
	state.Proposals = limitSettled(state.Proposals, 200, func(p domain.Proposal) bool {
		return p.Status == "pending" || p.Status == "executing" || p.Status == "uncertain"
	})
	state.OperationsOmitted = state.OperationCount - len(state.Operations)
	state.Engines, err = w.runtime.Engines(ctx)
	if err != nil {
		return domain.WorkspaceState{}, asError(err)
	}
	pinnedProfiles := map[string]domain.ProfileEngineRef{}
	for _, p := range state.Profiles {
		if p.Engine.HasBuildPins() {
			pinnedProfiles[p.ID] = domain.ProfileEngineRef{
				Engine: p.Engine,
				Dir:    filepath.Join(w.dataDir, "profiles", p.ID),
			}
		}
	}
	state.ProfileEngines, err = w.runtime.ProfileEngines(ctx, pinnedProfiles)
	if err != nil {
		return domain.WorkspaceState{}, asError(err)
	}
	state.TaskCount = len(state.Tasks)
	if len(state.Tasks) > 100 {
		state.Tasks = state.Tasks[:100]
	}
	state.TasksOmitted = state.TaskCount - len(state.Tasks)
	runs := state.Runs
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
	attention := attentionPage(projectAttention(snapshot.Attention, principal), 100, resourceCursor{})
	state.Attention = &domain.AttentionSummary{Count: attention.Total, Items: attention.Items}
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

// stopIdleSessions lets a human operator bulk-stop idle sessions (optionally
// including stale attention sessions) while skipping active input and
// maintenance sessions.
func (w *Workspace) stopIdleSessions(ctx context.Context, c domain.Command, p domain.Principal) (*domain.StopIdleResult, error) {
	if err := human(p); err != nil {
		return nil, err
	}
	var payload struct {
		IncludeAttention bool `json:"includeAttention,omitempty"`
		IdleMinutes      int  `json:"idleMinutes,omitempty"`
	}
	if len(c.Input) > 0 && string(c.Input) != "null" {
		if err := strict(c.Input, &payload); err != nil {
			return nil, err
		}
	}
	if payload.IdleMinutes < 0 || payload.IdleMinutes > 1440 {
		return nil, fail("validation_error", "idleMinutes must be an integer from 0 to 1440.", 400)
	}
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	var cutoff *time.Time
	if payload.IdleMinutes > 0 {
		t := time.Now().Add(-time.Duration(payload.IdleMinutes) * time.Minute)
		cutoff = &t
	}
	res := &domain.StopIdleResult{Stopped: []string{}}
	for _, s := range sessions {
		if !reserved(s) || s.Purpose == domain.LaunchMaintenance {
			continue
		}
		// Eligibility (control, busy state, idle cutoff) is re-checked
		// atomically under controlMu inside stopIdleCandidate so concurrent
		// human takeovers or newly started inputs are never interrupted.
		stopped, stopErr := w.stopIdleCandidate(ctx, s.ID, p, cutoff, payload.IncludeAttention)
		if stopErr != nil {
			ce := asError(stopErr)
			res.Failed = append(res.Failed, domain.StopIdleFailure{SessionID: s.ID, Code: ce.Code, Message: ce.Message})
		} else if stopped {
			res.Stopped = append(res.Stopped, s.ID)
		} else {
			res.Skipped++
		}
	}
	return res, nil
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
	s.LaunchFailed = s.Status == "starting"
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
	// Select small indices before allocating the result: growing slices of
	// large session records repeatedly copies and allocates their full structs.
	indices := make([]int, 0, min(len(values), max(n, 0)))
	completed := 0
	for i := range values {
		if unsettled(values[i]) {
			indices = append(indices, i)
		} else if completed < n {
			indices = append(indices, i)
			completed++
		}
	}
	out := make([]T, len(indices))
	for i, index := range indices {
		out[i] = values[index]
	}
	return out
}
