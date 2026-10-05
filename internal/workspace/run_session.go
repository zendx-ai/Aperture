package workspace

import (
	"aperture/internal/domain"
	"context"
	"time"
)

func runHoldsSession(s domain.Session, runID string) bool {
	controller := runController(runID)
	return s.CredentialID == controller.CredentialID && s.Owner != nil && *s.Owner == controller.ID
}
func runMayStopSession(s domain.Session, runID string) bool {
	controller := runController(runID)
	return s.CredentialID == controller.CredentialID && (s.Owner == nil || *s.Owner == controller.ID)
}
func reusableRunSession(s domain.Session, r domain.Run) bool {
	return s.ID != "" && s.ID == r.SessionID && s.Status == "running" && !s.CleanupPending && s.Owner == nil && s.Control == "agent"
}
func (w *Workspace) stopRunSession(ctx context.Context, r domain.Run, lease *domain.Lease) error {
	controller := runController(r.ID)
	controller.Kind = "run-cleanup"
	_, err := w.stopAuthorized(ctx, r.SessionID, &controller, lease, nil)
	if err != nil && asError(err).Code == "control_busy" {
		return nil
	}
	return err
}

func (w *Workspace) releaseHeldRunSession(ctx context.Context, r domain.Run) {
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := w.stopRunSession(call, r, nil)
	w.runMu.Lock()
	defer w.runMu.Unlock()
	_, _, _ = w.updateRunLocked(r.ID, func(current domain.Run) bool { return current.SessionID == r.SessionID }, func(r *domain.Run) error { r.CleanupPending = err != nil; return nil }, nil)

}

// Caller holds runMu; register cleanup before releasing the durable transition.
func (w *Workspace) queueRunCleanupLocked(ctx context.Context, r *domain.Run) {
	if r.SessionID == "" || w.runWorkers[r.ID] != nil {
		return
	}
	s, e := w.session(r.SessionID)
	if e != nil || !reserved(s) || !runMayStopSession(s, r.ID) {
		return
	}
	call, finish, e := w.beginCall(ctx)
	if e != nil {
		return
	}
	current, updated, e := w.updateRunLocked(r.ID, atEpoch(r.Epoch, r.Status), func(r *domain.Run) error { r.CleanupPending = true; return nil }, nil)
	if e != nil || !updated {
		finish()
		return
	}
	*r = current
	go func() { defer finish(); w.releaseHeldRunSession(call, current) }()

}

func (w *Workspace) cleanupFinishedRunSession(runID, sessionID string, lease *domain.Lease) {
	w.runMu.Lock()
	r, e := w.getRun(runID)
	w.runMu.Unlock()
	if e != nil || !r.Status.Terminal() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cleanup := r
	cleanup.SessionID = sessionID
	e = w.stopRunSession(ctx, cleanup, lease)
	if e != nil {
		w.runMu.Lock()
		_, _, _ = w.updateRunLocked(runID, nil, func(r *domain.Run) error { r.CleanupPending = true; return nil }, nil)
		w.runMu.Unlock()
	}
}
