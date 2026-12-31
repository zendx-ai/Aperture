package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"time"
)

func (w *Workspace) controlRun(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	w.authorityScheduling.atAdmission(c)
	w.runMu.Lock()
	if e := ctx.Err(); e != nil {
		w.runMu.Unlock()
		return d, e
	}
	retry, e := w.taskRetry(c, p)
	if e != nil {
		w.runMu.Unlock()
		return d, e
	}
	if retry != nil {
		d, e = w.taskRequestResult(*retry)
		w.runMu.Unlock()
		return d, e
	}
	r, e := w.getRun(c.RunID)
	if e != nil {
		w.runMu.Unlock()
		return d, e
	}
	if e = runOwned(r, p); e != nil {
		w.runMu.Unlock()
		return d, e
	}
	if c.Type == "run.resume" {
		worker := w.runWorkers[r.ID]
		w.runMu.Unlock()
		if worker != nil {
			select {
			case <-worker.done:
			case <-ctx.Done():
				return d, ctx.Err()
			case <-time.After(5 * time.Second):
				return d, fail("run_state_conflict", "The previous worker is still draining.", 409)
			}
		}
		return w.resumeRun(ctx, c, p)
	}
	target, transient := domain.RunPaused, domain.RunPausing
	if c.Type == "run.cancel" {
		target, transient = domain.RunCancelled, domain.RunCancelling
	}
	if r.Status == target || r.Status == transient {
		e = w.store.Transaction(func(tx *store.Tx) error { return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID}) })
		d.Run = &r
		w.runMu.Unlock()
		return d, e
	}
	if r.Status == "cancelling" {
		w.runMu.Unlock()
		return d, fail("run_state_conflict", "Cancellation is already committed and cannot be changed to pause.", 409)
	}
	if r.Status.Terminal() {
		d.Run = &r
		w.runMu.Unlock()
		return d, fail("run_state_conflict", "A finished run cannot be controlled. Repeat it to start new work.", 409)
	}
	worker := w.runWorkers[r.ID]
	r, _, e = w.updateRunLocked(r.ID, atEpoch(r.Epoch), func(r *domain.Run) error {
		w.applyStopLocked(r, runStop{To: transient, Reason: string(target), Fence: true})
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		if e := tx.AddRunEvent(runEvent(r, string(transient), "Stopping mediated work before acknowledging control.")); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID})
	})
	if e == nil && worker != nil {
		worker.cancel()
	}
	w.runMu.Unlock()
	if e != nil {
		return d, e
	}
	// The durable transition belongs to the Workspace, not the HTTP caller.
	// Register its finisher before waiting so disconnects cannot strand it.
	_, finish, registrationErr := w.beginCall(w.callContext)
	if registrationErr != nil {
		return d, registrationErr
	}
	finished := make(chan struct{})
	var drain <-chan struct{}
	if worker != nil {
		drain = worker.done
	}
	runID, epoch := r.ID, r.Epoch
	go func() { defer close(finished); defer finish(); w.finishRunControl(runID, epoch, target, drain) }()
	select {
	case <-finished:
	case <-ctx.Done():
		return d, ctx.Err()
	case <-time.After(5 * time.Second):
		w.runMu.Lock()
		current, _, readErr := w.updateRunLocked(runID, atEpoch(epoch, domain.RunPausing, domain.RunCancelling), func(r *domain.Run) error { r.CleanupPending = true; return nil }, nil)
		w.runMu.Unlock()
		d.Run = &current
		return d, readErr
	}

	r, e = w.getRun(r.ID)
	d.Run = &r
	return d, e
}
func (w *Workspace) finishRunControl(id string, epoch int, target domain.RunStatus, wait <-chan struct{}) {
	if wait != nil {
		select {
		case <-wait:
		case <-w.callContext.Done():
			return
		}
	}
	w.runMu.Lock()
	r, e := w.getRun(id)
	valid := e == nil && r.Epoch == epoch && (r.Status == "pausing" || r.Status == "cancelling")
	w.runMu.Unlock()
	if !valid {
		return
	}
	sessionCleanupPending := false
	if r.SessionID != "" {
		if target == "cancelled" {
			ctx, cancel := context.WithTimeout(w.callContext, 10*time.Second)
			e = w.stopRunSession(ctx, r, nil)
			cancel()
		} else {
			w.controlMu.Lock()
			s, se := w.session(r.SessionID)
			if se == nil {
				sessionCleanupPending = s.CleanupPending
				if runHoldsSession(s, r.ID) {
					_, e = w.revokeLocked(s, "attention", nil, "Run paused. Inspect or explicitly resume.")
				}
			}
			w.controlMu.Unlock()
		}
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	_, _, _ = w.updateRunLocked(id, atEpoch(epoch, domain.RunPausing, domain.RunCancelling), func(r *domain.Run) error {
		w.applyStopLocked(r, runStop{To: target, Reason: string(target)})
		if target == "cancelled" {
			r.CleanupPending = e != nil
		} else {
			r.CleanupPending = sessionCleanupPending || e != nil
		}
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		return tx.AddRunEvent(runEvent(r, string(target), "Run "+string(target)+"; saved results are retained."))
	})
}
func (w *Workspace) resumeRun(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var in struct {
		ExpectedEpoch int    `json:"expectedEpoch"`
		AttentionID   string `json:"attentionId,omitempty"`
		Note          string `json:"note,omitempty"`
	}
	if e := strict(c.Input, &in); e != nil {
		return d, e
	}
	if domain.UTF16Len(in.Note) > 2000 {
		return d, fail("validation_error", "Resume note exceeds 2,000 characters.", 400)
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	if e := ctx.Err(); e != nil {
		return d, e
	}
	r, e := w.getRun(c.RunID)
	if e != nil {
		return d, e
	}
	if e = runOwned(r, p); e != nil {
		return d, e
	}
	if r.Epoch != in.ExpectedEpoch || r.Status != "paused" && r.Status != "waiting-human" || w.runWorkers[r.ID] != nil {
		return d, fail("run_state_conflict", "Run changed or has not finished draining; reload it before resuming.", 409)
	}
	if r.Attention != nil && r.Attention.ResolvedAt == "" {
		if !time.Now().Before(mustTime(r.Attention.Deadline)) {
			return d, fail("attention_expired", "This attention deadline expired; repeat the task with new authorization.", 409)
		}
		if p.Kind != "human" {
			return d, fail("human_required", "A person must resolve this attention request.", 403)
		}
		if in.AttentionID != r.Attention.ID || in.Note == "" {
			return d, fail("attention_required", "Provide the current attention ID and a note describing what changed.", 400)
		}
		resolvedAt := time.Now()
		r.Clocks.HumanWaitMS += humanWait(r, resolvedAt)
		r.Attention.ResolvedAt = resolvedAt.UTC().Format(time.RFC3339Nano)
		r.Attention.ResolvedBy = p.ID
		r.Attention.Note = in.Note

	}
	expiry, _ := time.Parse(time.RFC3339Nano, r.Clocks.AuthorizationExpiresAt)
	if !time.Now().Before(expiry) {
		return d, fail("authority_expired", "Run authority expired; repeat the task with new authorization.", 409)
	}
	completed := collectionLimit(r)
	if r.Cursor != nil && r.Cursor.CollectionStop != "" {
		completed = r.Cursor.CollectionStop
	}
	if completed == "" && r.Clocks.ActiveMS >= int64(r.Config.Limits.ActiveSeconds)*1000 {
		return d, fail("budget_exhausted", "The active execution budget is exhausted; repeat with reviewed limits.", 409)
	}
	if r.SessionID != "" {
		var proposals []domain.Proposal
		if e = w.store.List("proposal", &proposals); e != nil {
			return d, e
		}
		for _, proposal := range proposals {
			if proposal.SessionID == r.SessionID && (proposal.Status == "uncertain" || proposal.Status == "executing") {
				return d, fail("unresolved_write", "A declared write in this session is unresolved. Verify its original outcome before continuing; it will not be replayed.", 409)
			}
		}
	}
	if completed == "" && r.SessionID != "" {
		w.controlMu.Lock()
		s, se := w.session(r.SessionID)
		if se == nil && s.Status == "running" {
			controller := runController(r.ID)
			if s.Owner != nil && *s.Owner != controller.ID && p.Kind != "human" {
				w.controlMu.Unlock()
				return d, fail("control_busy", "A person currently controls this session.", 409)
			}
			_, e = w.revokeLocked(s, "agent", nil, "")
		}
		w.controlMu.Unlock()
		if e != nil {
			return d, e
		}
	}
	previousEpoch := r.Epoch
	stop := runStop{To: domain.RunQueued, Fence: true}
	kind, message := "resumed", "Explicit resume accepted. The page will be observed again."
	if completed != "" {
		stop.To, stop.Reason = domain.RunCompleted, completed
		kind, message = "completed", "The saved collection was already finished. No navigation or archive retry was needed."
	}
	w.applyStopLocked(&r, stop)
	if completed == "" && r.Cursor != nil && statefulPagination(r.Config.Collection.Next) {
		r.Cursor.RestartRequired = true
	}
	prepared := r
	r, _, e = w.updateRunLocked(r.ID, atEpoch(previousEpoch, domain.RunPaused, domain.RunWaitingHuman), func(r *domain.Run) error { *r = prepared; return nil }, func(tx *store.Tx, r domain.Run) error {
		if e := tx.AddRunEvent(runEvent(r, kind, message)); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID})
	})
	if e == nil && r.Status == domain.RunCompleted {
		w.queueRunCleanupLocked(w.callContext, &r)
	}
	d.Run = &r
	return d, e
}
func (w *Workspace) pauseRunForSession(sessionID string, reasons ...string) error {
	reason := "human_takeover"
	if len(reasons) != 0 {
		reason = reasons[0]
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	runs, err := w.store.ActiveRuns()
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.SessionID != sessionID || r.Status != "running" {
			continue
		}
		stop := runStop{To: domain.RunWaitingHuman, Reason: reason, Fence: true}
		kind, message := "paused", "Session control changed; explicitly resume after inspecting the page."
		if r.Cursor != nil && r.Cursor.CollectionStop != "" {
			stop = runStop{To: domain.RunCompleted, Reason: r.Cursor.CollectionStop, Fence: true}
			kind, message = "completed", "Collection finished before session control changed."
			if archivePending(r) {
				stop.Archive = &domain.RunArchive{Status: "skipped", Reason: "control_changed"}
				message = "Collection completed. Session control changed before archiving."
			}
			if expired, ok := expiry(r, time.Now()); ok {
				stop = expired
				kind, message = "failed", expiryMessage(expired.Reason)
			}
		}
		if _, _, e := w.updateRunLocked(r.ID, atEpoch(r.Epoch, domain.RunRunning), func(r *domain.Run) error {
			w.applyStopLocked(r, stop)
			return nil
		}, func(tx *store.Tx, r domain.Run) error {
			return tx.AddRunEvent(runEvent(r, kind, message))
		}); e != nil {
			return e
		}
		if worker := w.runWorkers[r.ID]; worker != nil {
			worker.cancel()
		}
	}
	return nil
}

func (w *Workspace) acceptRunLocked(c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	if e := human(p); e != nil {
		return d, e
	}
	var in struct {
		ExpectedResultRevision int  `json:"expectedResultRevision"`
		AcknowledgePartial     bool `json:"acknowledgePartial,omitempty"`
	}
	if e := strict(c.Input, &in); e != nil {
		return d, e
	}
	r, e := w.getRun(c.RunID)
	if e != nil {
		return d, e
	}
	if !r.Status.Terminal() || r.Result.Revision != in.ExpectedResultRevision {
		return d, fail("run_state_conflict", "The result changed or is still running. Review it before accepting.", 409)
	}
	if r.Result.Completeness != "complete-within-scope" && !in.AcknowledgePartial {
		return d, fail("partial_acknowledgment_required", "Explicitly acknowledge the partial result before accepting it as a baseline.", 400)
	}
	t, e := w.task(r.TaskID)
	if e != nil {
		return d, e
	}
	t.AcceptedRunID = r.ID
	r, _, e = w.updateRunLocked(r.ID, atEpoch(r.Epoch, r.Status), func(r *domain.Run) error { r.Result.AcceptedAt = now(); return nil }, func(tx *store.Tx, r domain.Run) error {
		if e := tx.Set("task", t.ID, t, nil); e != nil {
			return e
		}
		if e := tx.AddRunEvent(runEvent(r, "accepted", "A person accepted this result as the comparison baseline.")); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID})
	})
	d.Run = &r
	return d, e
}
