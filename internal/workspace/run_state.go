package workspace

import (
	"slices"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func atEpoch(epoch int, statuses ...domain.RunStatus) func(domain.Run) bool {
	return func(r domain.Run) bool {
		return r.Epoch == epoch && (len(statuses) == 0 || slices.Contains(statuses, r.Status))
	}
}

// Caller holds runMu. Extra writes share the Run's transaction, including page
// evidence and request receipts; callers retain any Session generation lock.
func (w *Workspace) updateRunLocked(id string, fence func(domain.Run) bool, change func(*domain.Run) error, commit func(*store.Tx, domain.Run) error) (domain.Run, bool, error) {
	r, err := w.getRun(id)
	if err != nil || fence != nil && !fence(r) {
		return r, false, err
	}
	if err = change(&r); err != nil {
		return r, false, err
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("run", r.ID, r, nil); err != nil {
			return err
		}
		if commit != nil {
			return commit(tx, r)
		}
		return nil
	})
	if err == nil {
		w.publishRun(r)
	}
	return r, err == nil, err
}

type runStop struct {
	Archive *domain.RunArchive
	To      domain.RunStatus
	Reason  string
	Cause   error
	Fence   bool
	Stage   string
}

func humanWait(r domain.Run, end time.Time) int64 {
	if r.Attention == nil || r.Attention.ResolvedAt != "" {
		return 0
	}
	begin, err := time.Parse(time.RFC3339Nano, r.Attention.CreatedAt)
	if err != nil {
		return 0
	}
	if deadline, err := time.Parse(time.RFC3339Nano, r.Attention.Deadline); err == nil && end.After(deadline) {
		end = deadline
	}
	return max(0, end.Sub(begin).Milliseconds())
}

func (w *Workspace) applyStopLocked(r *domain.Run, s runStop) {
	w.chargeActiveLocked(r)
	if s.Fence {
		r.Epoch++
	}
	at := time.Now()
	stamp := at.UTC().Format(time.RFC3339Nano)
	newAttention := s.To == domain.RunWaitingHuman && (r.Attention == nil || r.Attention.ResolvedAt != "" || r.Attention.Code != s.Reason)
	if s.To.Terminal() || newAttention {
		r.Clocks.HumanWaitMS += humanWait(*r, at)
	}
	if archivePending(*r) && s.To != domain.RunQueued {
		r.Result.Archive = s.Archive
		if r.Result.Archive == nil {
			r.Result.Archive = &domain.RunArchive{Status: "skipped", Reason: "run_interrupted"}
		}
	}
	r.Status = s.To
	r.Progress.Stage = string(s.To)
	if s.Stage != "" {
		r.Progress.Stage = s.Stage
	}
	r.Clocks.ActiveStartedAt = ""
	r.Result.StopReason = s.Reason
	r.LastError = safeMessage(s.Cause)
	r.FinishedAt = ""
	switch {
	case s.To == domain.RunQueued:
		r.SuspendedAt = ""
		r.LastError = ""
	case s.To.Stopping():
		r.Result.Completeness = "partial"
	case s.To.Suspended():
		r.SuspendedAt = stamp
		r.Result.Completeness = "partial"
		if newAttention {
			r.Attention = &domain.RunAttention{ID: newID(), Code: s.Reason, Message: attentionMessage(s.Reason), CreatedAt: stamp, Deadline: at.Add(time.Duration(r.Config.Limits.AttentionSeconds) * time.Second).UTC().Format(time.RFC3339Nano)}
		}
	case s.To.Terminal():
		r.SuspendedAt = ""
		r.FinishedAt = stamp
		r.Result.Completeness = "partial"
		if s.To == domain.RunCompleted && s.Reason == "source_exhausted" && r.Progress.Conflicts == 0 && r.Progress.Missing == 0 && r.Progress.FailedDetails == 0 && len(r.Result.Issues) == 0 {
			r.Result.Completeness = "complete-within-scope"
		}
	}
}

func expiry(r domain.Run, at time.Time) (runStop, bool) {
	if r.Status.Terminal() {
		return runStop{}, false
	}
	if deadline, err := time.Parse(time.RFC3339Nano, r.Clocks.AuthorizationExpiresAt); err == nil && !at.Before(deadline) {
		return runStop{To: domain.RunFailed, Reason: "authority_expired", Fence: true}, true
	}
	if r.Status.Suspended() && r.Attention != nil && r.Attention.ResolvedAt == "" && !at.Before(mustTime(r.Attention.Deadline)) {
		return runStop{To: domain.RunFailed, Reason: "attention_expired", Fence: true}, true
	}
	return runStop{}, false
}

func expiryMessage(reason string) string {
	if reason == "authority_expired" {
		return "Run authorization expired."
	}
	return "The human attention deadline expired."
}

func (w *Workspace) getRun(id string) (domain.Run, error) {
	return get[domain.Run](w.store, "run", id, "Run not found.")
}

func runEvent(r domain.Run, kind, message string) domain.RunEvent {
	return domain.RunEvent{RunID: r.ID, At: now(), Kind: kind, Message: message}
}

func cleanRun(r domain.Run) domain.Run {
	r.CredentialID = ""
	r.ProfileDigest = ""
	r.Config.Source.URL = domain.PublicURL(r.Config.Source.URL)
	if r.Cursor != nil {
		v := *r.Cursor
		v.URL = domain.PublicURL(v.URL)
		v.NextURL = domain.PublicURL(v.NextURL)
		r.Cursor = &v
	}
	r.LastError = domain.RedactText(r.LastError)
	return r
}

func safeMessage(e error) string {
	if e == nil {
		return ""
	}
	return asError(e).Message
}

func mustTime(value string) time.Time { v, _ := time.Parse(time.RFC3339Nano, value); return v }

// Caller holds runMu. Projection never persists running or human-wait clock
// samples, so repeated polling cannot double-count a completed interval.
func (w *Workspace) projectRunLocked(r domain.Run) domain.Run {
	if worker := w.runWorkers[r.ID]; worker != nil && worker.epoch == r.Epoch && r.Status == "running" {
		w.chargeActiveLocked(&r)
	}
	if r.Status.Suspended() {
		r.Clocks.HumanWaitMS += humanWait(r, time.Now())
	}
	return cleanRun(r)
}

func (w *Workspace) runFence(id string, epoch int) error {
	w.runMu.Lock()
	defer w.runMu.Unlock()
	r, e := w.getRun(id)
	if e != nil {
		return e
	}
	if r.Epoch != epoch || r.Status != "running" {
		return fail("run_state_conflict", "Run control changed.", 409)
	}
	return nil
}

// finishRun records a worker's outcome. It returns nil when a newer epoch or
// a non-running status already owns the Run, and the error when the outcome
// could not be read or persisted.
func (w *Workspace) finishRun(id string, epoch int, stop runStop) error {
	status, reason := stop.To, stop.Reason
	w.runMu.Lock()
	r, updated, err := w.updateRunLocked(id, atEpoch(epoch, domain.RunRunning, domain.RunQueued), func(r *domain.Run) error {
		w.applyStopLocked(r, stop)
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		return tx.AddRunEvent(runEvent(r, string(status), attentionMessage(reason)))
	})
	// Revoke while holding runMu (order runMu → controlMu): a resume between the
	// save and the revoke would otherwise lose its new lease to this one.
	if updated && status == "waiting-human" && r.SessionID != "" {
		w.controlMu.Lock()
		session, e := w.session(r.SessionID)
		if e == nil && runHoldsSession(session, r.ID) {
			_, _ = w.revokeLocked(session, "attention", nil, attentionMessage(reason))
		}
		w.controlMu.Unlock()
	}
	w.runMu.Unlock()
	return err
}

func attentionMessage(reason string) string {
	if safe, ok := safeRuntimeMessages[reason]; ok {
		return safe
	}
	switch reason {
	case "human_takeover":
		return "Session control changed. Explain what changed before resuming."
	case "auth_attention":
		return "Sign in or resolve the source's attention request, then resume."
	case "schema_mismatch", "unverified_empty":
		return "Inspect the current source and configured fields before resuming."
	case "source_exhausted":
		return "The configured source traversal reached its observed end."
	case "single_page":
		return "Single-page capture finished; other pages were not traversed."
	case "binding_mismatch":
		return "The destination changed an exact input value; inspect before continuing."
	case "pagination_loop":
		return "Pagination repeated prior content; inspect its next control."
	case "worker_stopped":
		return "The Run stopped before recording its outcome; inspect saved results, then explicitly resume."
	case "stale_lease":
		return "Session control changed during the Run; inspect the page, then explicitly resume."
	default:
		return "Run stopped: " + reason + ". Saved results remain available."
	}
}

// Caller holds runMu. In-process accounting uses the monotonic worker clock.
func (w *Workspace) chargeActiveLocked(r *domain.Run) {
	if worker := w.runWorkers[r.ID]; worker != nil && worker.epoch == r.Epoch && !worker.activeStart.IsZero() {
		r.Clocks.ActiveMS = min(int64(r.Config.Limits.ActiveSeconds)*1000, worker.activeBase+time.Since(worker.activeStart).Milliseconds())
	}
}
