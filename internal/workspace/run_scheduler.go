package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"sort"
	"sync"
	"time"
)

type runWorker struct {
	cancel      context.CancelFunc
	done        chan struct{}
	epoch       int
	activeStart time.Time
	activeBase  int64
}

func runController(id string) domain.Principal {
	return domain.Principal{Kind: "agent", ID: "run:" + id, CredentialID: "run:" + id}
}

func runOwned(r domain.Run, p domain.Principal) error {
	if p.Kind == "human" || r.PrincipalID == p.ID && r.CredentialID == p.CredentialID {
		return nil
	}
	return fail("run_forbidden", "This run belongs to another controller.", 403)
}

func (w *Workspace) enqueueRunLocked(c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var task domain.Task
	var repeat string
	archivedSource := false
	if c.Type == "run.repeat" {
		old, e := w.getRun(c.RunID)
		if e != nil {
			return d, e
		}
		if e = runOwned(old, p); e != nil {
			return d, e
		}
		task = domain.Task{ID: old.TaskID, Name: old.Name, Revision: old.TaskRevision, Config: old.Config}
		repeat = old.ID
		current, e := w.task(old.TaskID)
		if e != nil {
			return d, e
		}
		archivedSource = current.Archived
	} else {
		var e error
		task, e = w.task(c.TaskID)
		if e != nil {
			return d, e
		}
		if task.Archived {
			return d, fail("task_archived", "Restore this task before starting it.", 409)
		}
		var in struct {
			TaskRevision *int `json:"taskRevision,omitempty"`
		}
		if len(c.Input) > 0 {
			if e := strict(c.Input, &in); e != nil {
				return d, e
			}
		}
		if in.TaskRevision != nil && *in.TaskRevision < 1 {
			return d, fail("validation_error", "Use a positive taskRevision or omit it.", 400)
		}
		if in.TaskRevision != nil && *in.TaskRevision != task.Revision {
			return d, fail("task_revision_conflict", "Task revision changed; inspect the latest configuration.", 409)
		}
	}
	// The API promotes an explicit revision to admin authority. Check the
	// resolved snapshot under runMu so an unapproved start or repeat cannot
	// enable capture, even if a Task was edited after the caller's review.
	if task.Config.Capture != nil && c.CaptureRevision == nil {
		return d, fail("capture_approval_required", "Review the archive settings and supply captureRevision with administrator access.", 403)
	}
	if c.CaptureRevision != nil && (task.Config.Capture == nil || *c.CaptureRevision != task.Revision || task.Revision < 1) {
		return d, fail("task_revision_conflict", "Review the archive settings for this Task revision before starting or repeating the Run.", 409)
	}
	if e := w.validateTaskConfig(&task.Config); e != nil {
		return d, e
	}
	queued, e := w.store.CountRuns(domain.RunQueued)
	if e != nil {
		return d, e
	}
	if queued >= domain.DefaultTaskSettings().MaxQueued {
		return d, fail("queue_full", "The pending run queue is full.", 409)
	}
	// taskCommand already holds runMu. Keep lifecycleMu through the
	// transaction so a concurrent profile launch or connection edit cannot
	// slip between review, execution snapshot and durable queue admission.
	if c.ExpectedProfile != nil {
		w.lifecycleMu.Lock()
		defer w.lifecycleMu.Unlock()
	}
	profile, e := w.profile(task.Config.ProfileID)
	if e != nil {
		return d, e
	}
	if e = w.checkProfileReview(profile, c.ExpectedProfile); e != nil {
		return d, e
	}
	if c.ExpectedProfile != nil {
		if e = w.inactive(profile.ID); e != nil {
			return d, e
		}
	}
	if c.ExpectedProfile != nil && w.authorityScheduling != nil && w.authorityScheduling.runReviewed != nil {
		w.authorityScheduling.runReviewed()
	}
	if profile.Purging {
		return d, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if profile.TrashedAt != nil {
		return d, fail("profile_trashed", "Restore this trashed profile before starting a Run.", 409)
	}
	w.mu.Lock()
	reserved := w.profileLocks[profile.ID]
	w.mu.Unlock()
	if reserved {
		return d, fail("profile_busy", "Stop this profile before changing, copying, deleting, or checkpointing it.", 409)
	}
	var proxyMu *sync.Mutex
	if profile.ProxyID != nil && *profile.ProxyID != "" {
		proxyMu = w.proxyLock(*profile.ProxyID)
		proxyMu.Lock()
	}
	var proxyID string
	var proxyRevision int
	var resolvedProxy *domain.Proxy
	var profileDigest string
	var digestErr error
	resolvedProxy, _, digestErr = w.resolveRuntimeProxy(profile)
	if digestErr == nil && resolvedProxy != nil {
		proxyID = resolvedProxy.ID
		proxyRevision = resolvedProxy.Revision
	}
	digestVersion := 2
	if profile.Persona != nil || profile.DeviceID != "" || len(profile.ExtensionPins) > 0 || profile.Engine == domain.EngineChromiumPersona || profile.Engine == domain.EngineAndroidDevice {
		digestVersion = 3
	}
	if digestErr == nil {
		profileDigest, digestErr = w.profileExecutionDigestWithSnapshot(profile, digestVersion, resolvedProxy, nil)
	}
	if proxyMu != nil {
		proxyMu.Unlock()
	}
	if digestErr != nil {
		return d, digestErr
	}
	r := domain.Run{ArchivedSource: archivedSource, ProfileDigest: profileDigest, DigestVersion: digestVersion, ID: newID(), TaskID: task.ID, TaskRevision: task.Revision, Name: task.Name, Config: task.Config, ConfigDigest: hash(canonicalJSON(task.Config)), PrincipalID: p.ID, CredentialID: p.CredentialID, Status: "queued", Epoch: 1, CreatedAt: now(), SessionHistory: []string{}, Identity: domain.RunIdentity{ProfileID: profile.ID, ProxyID: proxyID, ProxyRevision: proxyRevision, Engine: profile.Engine, Location: "local", Locale: profile.Locale, Timezone: profile.Timezone, Viewport: profile.Viewport, Seed: profile.Seed}, Progress: domain.RunProgress{Stage: "queued"}, Clocks: domain.RunClocks{AuthorizationExpiresAt: time.Now().Add(time.Duration(task.Config.Limits.AuthorizationSeconds) * time.Second).UTC().Format(time.RFC3339Nano)}, Result: domain.RunResult{Completeness: "unknown", ArtifactIDs: []string{}, Issues: []string{}}, RepeatOfRunID: repeat}
	if task.Config.Capture != nil {
		r.Result.Archive = &domain.RunArchive{Status: "pending"}
	}
	// Legacy runs used normal loading. Keep their empty digest comparable
	// without retaining a second copy of a profile's patterns or test origin.
	if !profile.PageLoading.Normal() {
		r.Identity.PageLoadingDigest = w.hmacHex(canonicalJSON(profile.PageLoading))
	}
	e = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("run", r.ID, r, nil); e != nil {
			return e
		}
		if e := tx.AddRunEvent(runEvent(r, "queued", "Run saved and queued.")); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID})
	})
	d.Run = &r
	if e == nil {
		w.publishRun(r)
	}
	return d, e
}

func (w *Workspace) startRunLoop() {
	ctx, done, e := w.beginCall(w.callContext)
	if e != nil {
		return
	}
	go func() {
		defer done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.admitRuns(ctx)
			}
		}
	}()
}

func (w *Workspace) admitRuns(ctx context.Context) {
	sessions, e := w.sessions()
	if e != nil {
		return
	}
	settings, e := w.settings()
	if e != nil {
		return
	}
	// Invalid settings must not dispatch work. Keep cleanup and expiry running.
	canStart := validSessionLimit(settings.MaxSessions)
	admission := newRunAdmission(sessions, settings.MaxSessions)
	w.runMu.Lock()
	defer w.runMu.Unlock()
	runs, readErr := w.store.ActiveRuns()
	if readErr != nil {
		return
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt < runs[j].CreatedAt })
	for _, r := range runs {
		suspended := mustTime(r.SuspendedAt)
		eligible := r.Status.Terminal() || r.Status.Suspended() && !suspended.IsZero() && time.Since(suspended) >= 10*time.Minute
		if !r.CleanupPending && eligible {
			w.queueRunCleanupLocked(ctx, &r)
		}
		if w.orphanRunLocked(ctx, r) || w.expireRunLocked(ctx, r) {
			continue
		}
		if r.Status.Suspended() && r.Attention != nil && r.Attention.ResolvedAt == "" {
			continue
		}
		if !canStart || r.Status != domain.RunQueued || w.runWorkers[r.ID] != nil || !admission.try(r) {
			continue
		}
		call, finish, e := w.beginCall(ctx)
		if e != nil {
			return
		}
		call, cancel := context.WithCancel(call)
		worker := &runWorker{cancel: cancel, done: make(chan struct{}), epoch: r.Epoch}
		w.runWorkers[r.ID] = worker
		go func(r domain.Run, worker *runWorker) {
			defer finish()
			defer cancel()
			defer close(worker.done)
			defer func() { w.runMu.Lock(); delete(w.runWorkers, r.ID); w.runMu.Unlock() }()
			w.executeRun(call, r, worker)
		}(r, worker)
	}
}

func (w *Workspace) recoverRuns() error {
	w.runMu.Lock()
	defer w.runMu.Unlock()
	var proposals []domain.Proposal
	if e := w.store.List("proposal", &proposals); e != nil {
		return e
	}
	uncertain := map[string]bool{}
	for _, p := range proposals {
		if p.Status == "uncertain" || p.Status == "executing" {
			uncertain[p.SessionID] = true
		}
	}
	runs, e := w.store.ActiveRuns()
	if e != nil {
		return e
	}
	for _, r := range runs {
		if r.Status.Terminal() {
			if r.CleanupPending && r.SessionID != "" {
				session, e := w.session(r.SessionID)
				if e == nil && !reserved(session) {
					if _, _, e = w.updateRunLocked(r.ID, atEpoch(r.Epoch, r.Status), func(r *domain.Run) error { r.CleanupPending = false; return nil }, nil); e != nil {
						return e
					}
				}
			}
			continue
		}
		stop := runStop{To: domain.RunPaused, Reason: "workspace_restarted", Fence: true}
		if uncertain[r.SessionID] {
			stop.To, stop.Reason = domain.RunUncertain, "unresolved_write"
		} else if r.Status == domain.RunCancelling {
			stop.To, stop.Reason = domain.RunCancelled, "cancelled"
		}
		if r.Clocks.ActiveStartedAt != "" {
			r.Clocks.ActiveMS = min(int64(r.Config.Limits.ActiveSeconds)*1000, r.Clocks.ActiveMS+int64(r.Config.Limits.StepSeconds)*1000)
			r.Result.Issues = appendUnique(r.Result.Issues, "restart_inflight_time_reserved")
		}
		previousEpoch := r.Epoch
		w.applyStopLocked(&r, stop)
		if r.Cursor != nil && statefulPagination(r.Config.Collection.Next) {
			r.Cursor.RestartRequired = true
		}
		prepared := r
		if _, _, e := w.updateRunLocked(r.ID, atEpoch(previousEpoch), func(r *domain.Run) error { *r = prepared; return nil }, func(tx *store.Tx, r domain.Run) error {
			return tx.AddRunEvent(runEvent(r, "recovered", "Workspace restarted. Re-observe and explicitly resume; browser state does not restore a task cursor."))
		}); e != nil {
			return e
		}

	}
	return nil
}

type runAdmission struct {
	busy      map[string]bool
	live      map[string]domain.Session
	capacity  int
	unlimited bool
}

func newRunAdmission(sessions []domain.Session, capacity int) runAdmission {
	a := runAdmission{busy: map[string]bool{}, live: map[string]domain.Session{}, capacity: capacity, unlimited: capacity == 0}
	for _, s := range sessions {
		if reserved(s) {
			a.busy[s.ProfileID] = true
			a.live[s.ProfileID] = s
			if !a.unlimited {
				a.capacity--
			}
		}
	}
	return a
}
func (a *runAdmission) try(r domain.Run) bool {
	reuse := reusableRunSession(a.live[r.Config.ProfileID], r)
	if a.busy[r.Config.ProfileID] && !reuse || !reuse && !a.unlimited && a.capacity <= 0 {
		return false
	}
	a.busy[r.Config.ProfileID] = true
	delete(a.live, r.Config.ProfileID)
	if !reuse && !a.unlimited {
		a.capacity--
	}
	return true
}
func (w *Workspace) orphanRunLocked(ctx context.Context, r domain.Run) bool {
	if r.Status != domain.RunRunning || w.runWorkers[r.ID] != nil {
		return false
	}
	// Retry an outcome the worker could not persist under its original epoch.
	if _, finish, err := w.beginCall(ctx); err == nil {
		go func() {
			defer finish()
			_ = w.finishRun(r.ID, r.Epoch, runStop{To: domain.RunWaitingHuman, Reason: "worker_stopped"})
		}()
	}
	return true
}
func (w *Workspace) expireRunLocked(ctx context.Context, r domain.Run) bool {
	stop, expired := expiry(r, time.Now())
	if !expired {
		return false
	}
	if work := w.runWorkers[r.ID]; work != nil {
		work.cancel()
	}
	current, saved, err := w.updateRunLocked(r.ID, atEpoch(r.Epoch), func(r *domain.Run) error { w.applyStopLocked(r, stop); return nil }, func(tx *store.Tx, r domain.Run) error {
		return tx.AddRunEvent(runEvent(r, "stopped", expiryMessage(stop.Reason)))
	})
	if err == nil && saved {
		w.queueRunCleanupLocked(ctx, &current)
	}
	return true
}
