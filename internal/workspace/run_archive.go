package workspace

import (
	"context"
	"errors"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func archivePending(r domain.Run) bool {
	return r.Config.Capture != nil && r.Result.Archive != nil && r.Result.Archive.Status == "pending"
}

// A detail tab has its own Chromium target and response buffer. Pin only
// this approved page before closing it. Ordinary Tasks never allocate one.
func (rn *runner) retainDetailPage(ctx context.Context, pageID string) {
	if !archivePending(rn.r) || rn.r.Config.Capture.CaptureBodies == "none" || rn.r.Epoch != 1 || pageID == "" || ctx.Err() != nil {
		return
	}
	rt, ok := rn.w.runtime.(domain.RunCaptureRuntime)
	if !ok || rn.w.runFence(rn.r.ID, rn.worker.epoch) != nil {
		return
	}
	id := rn.session.ID
	queue := rn.w.lock(id)
	queue.Lock()
	defer queue.Unlock()
	read, done, err := rn.w.beginInput(ctx, id, rn.controller, 1, rn.lease)
	if err != nil {
		return
	}
	defer done()
	if rn.archive == nil {
		rn.archive = rt.NewRunCapture(id)
	}
	if rn.archive != nil {
		rn.archive.RetainPage(read, pageID)
	}
}

// Page transactions have already saved the collected rows. Losing the
// original grant cancels evidence collection. A storage or capture failure
// is a separate outcome and must never trigger another trip to the site.
func (rn *runner) finishWithArchive(stop runStop) {
	w := rn.w
	switch {
	case rn.ctx.Err() != nil:
		stop = rn.archiveDeadline(stop, false)
	case rn.session == nil || rn.lease == nil || rn.r.Epoch != 1 || len(rn.r.SessionHistory) != 1:
		stop.Archive = &domain.RunArchive{Status: "skipped", Reason: "run_interrupted"}
	default:
		err := rn.archiveRun(stop)
		if err == nil {
			return
		}
		var archiveErr *Error
		errors.As(err, &archiveErr)
		switch {
		case rn.ctx.Err() != nil:
			stop = rn.archiveDeadline(stop, true)
		case errors.Is(err, context.DeadlineExceeded) || archiveErr != nil && archiveErr.Code == "browser_timeout":
			stop.Archive = &domain.RunArchive{Status: "failed", Reason: "archive_timeout"}
		case archiveErr != nil && archiveErr.Code == "capture_quota":
			stop.Archive = &domain.RunArchive{Status: "failed", Reason: "capture_quota"}
		default:
			stop.Archive = &domain.RunArchive{Status: "failed", Reason: "archive_failed"}
			if _, e := w.grant(rn.session.ID, rn.controller, rn.lease); e != nil {
				stop.Archive = &domain.RunArchive{Status: "skipped", Reason: "control_changed"}
			}
		}
	}
	_ = w.finishRun(rn.r.ID, rn.worker.epoch, stop)
}

// The active budget covers the work of archiving. Exhausting it must not
// change a committed source_exhausted result into a partial collection.
func (rn *runner) archiveDeadline(stop runStop, started bool) runStop {
	if rn.w.callContext.Err() != nil || !time.Now().Before(mustTime(rn.r.Clocks.AuthorizationExpiresAt)) {
		return *rn.fail(rn.ctx.Err())
	}
	if started {
		stop.Archive = &domain.RunArchive{Status: "failed", Reason: "archive_timeout"}
	} else {
		stop.Archive = &domain.RunArchive{Status: "skipped", Reason: "active_limit"}
	}
	return stop
}

func (rn *runner) archiveRun(stop runStop) error {
	w := rn.w
	if err := w.runFence(rn.r.ID, rn.worker.epoch); err != nil {
		return err
	}
	ctx, cancel := rn.stepContext()
	defer cancel()
	sid := rn.session.ID
	queue := w.lock(sid)
	queue.Lock()
	defer queue.Unlock()
	cmd := domain.Command{Type: "session.capture.export", SessionID: sid, Lease: rn.lease}
	w.controlMu.Lock()
	s, err := w.captureControllerLocked(cmd, rn.controller)
	w.controlMu.Unlock()
	if err != nil {
		return err
	}
	requestCtx, release, err := w.beginInput(ctx, s.ID, rn.controller, s.Generation, rn.lease)
	if err != nil {
		return err
	}
	defer release()
	if err = requestCtx.Err(); err != nil {
		return err
	}
	a, summary, err := w.stageCapture(requestCtx, s, rn.archive)
	if err != nil {
		return err
	}
	defer a.discard()
	a.Owner = &domain.ArtifactOwner{Kind: "run", ID: rn.r.ID}
	a.CaptureSessionID = s.ID
	op := w.operation("", s, rn.controller, cmd.Type, "Archived Run response evidence", "succeeded")
	op.CompletedAt = new(a.CreatedAt)
	stop.Archive = &domain.RunArchive{Status: "saved", ArtifactID: a.ID, OperationID: op.ID,
		Records: summary.Records, Complete: summary.Complete, StoredBytes: summary.StoredBytes, Truncated: summary.Truncated, Reasons: summary.Reasons}
	saved, err := rn.commitArchive(requestCtx, cmd, stop, a, op)
	if saved {
		a.committed = true
		w.publishOperation(op)
	}
	return err
}

// The terminal Run is the durable receipt. Its epoch and the original
// Session grant fence one transaction with the archive and audit operation.
// Browser I/O, compression and file sync have already finished.
func (rn *runner) commitArchive(ctx context.Context, cmd domain.Command, stop runStop, a *stagedArtifact, op domain.Operation) (bool, error) {
	w := rn.w
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.captureControllerLocked(cmd, rn.controller)
	if err != nil {
		return false, err
	}
	_, saved, err := w.updateRunLocked(rn.r.ID, atEpoch(rn.worker.epoch, domain.RunRunning), func(r *domain.Run) error {
		if !archivePending(*r) || r.SessionID != s.ID || !runHoldsSession(s, r.ID) || r.ConfigDigest != rn.r.ConfigDigest {
			return fail("run_state_conflict", "The approved Run changed before archiving.", 409)
		}
		if _, expired := expiry(*r, time.Now()); expired || ctx.Err() != nil {
			return context.DeadlineExceeded
		}
		w.applyStopLocked(r, stop)
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		if err := commitCaptureArtifact(ctx, tx, s, a, op); err != nil {
			return err
		}
		if err := tx.AddRunEvent(runEvent(r, "archived", "Saved response evidence in Artifacts.")); err != nil {
			return err
		}
		if err := tx.AddRunEvent(runEvent(r, string(r.Status), attentionMessage(stop.Reason))); err != nil {
			return err
		}
		return ctx.Err()
	})
	return saved, err
}
