package workspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
	"aperture/internal/store"
)

// The non-secret label and scope are also included in the archive manifest.
// Reject collisions with known transport credentials before storing either.
func validateCaptureMetadata(policy *domain.CapturePolicy, origins []string, proxy *domain.RuntimeProxy) error {
	if policy == nil || proxy == nil {
		return nil
	}
	for _, secret := range domain.AppendCaptureProxySecrets(nil, proxy) {
		if policy.Variant == secret || (len(secret) >= 4 && strings.Contains(policy.Variant, secret)) {
			return fail("validation_error", "Choose a public capture variant unrelated to the proxy connection.", 400)
		}
		for _, origin := range origins {
			_, host, _ := strings.Cut(origin, "://")
			if strings.EqualFold(host, secret) || (len(secret) >= 4 && strings.Contains(strings.ToLower(origin), strings.ToLower(secret))) {
				return fail("validation_error", "Choose capture origins unrelated to the proxy connection.", 400)
			}
		}
	}
	return nil
}

// The launch controller is generation one. A takeover, handoff or recovery
// ends consent to export the buffer, even if a former owner later returns.
func captureActive(s domain.Session) bool {
	return s.Capture != nil && s.Generation == 1 && s.Status == "running" && !s.CleanupPending && s.External == nil
}

func (w *Workspace) captureStats(ctx context.Context, id string) (*domain.CaptureStats, error) {
	if _, err := w.running(id); err != nil {
		return nil, err
	}
	queue := w.lock(id)
	queue.Lock()
	defer queue.Unlock()
	s, err := w.inspectableSession(id)
	if err != nil {
		return nil, err
	}
	snapshot, err := w.runtime.CaptureEvidence(ctx, id, false)
	if errors.Is(err, domain.ErrNotImplemented) {
		return nil, fail("capture_unavailable", "The runtime does not provide a transfer report.", 409)
	}
	if err != nil {
		return nil, asError(err)
	}
	if snapshot == nil || snapshot.Stats.SessionID != id {
		return nil, fail("capture_unavailable", "The runtime did not provide this session's transfer report.", 409)
	}
	current, err := w.inspectableSession(id)
	if err != nil {
		return nil, err
	}
	if current.Generation != s.Generation {
		return nil, fail("stale_observation", "The controller changed. Request a fresh report.", 409)
	}
	snapshot.Stats.Enabled = captureActive(current)
	return &snapshot.Stats, ctx.Err()
}

type captureReceipt struct {
	OperationID string                `json:"operationId"`
	Summary     domain.CaptureSummary `json:"summary"`
}

func (w *Workspace) captureControllerLocked(c domain.Command, p domain.Principal) (domain.Session, error) {
	if _, err := w.grantLocked(c.SessionID, p, c.Lease); err != nil {
		return domain.Session{}, err
	}
	s, err := w.running(c.SessionID)
	if err != nil {
		return s, err
	}
	if s.Capture == nil {
		return s, fail("capture_disabled", "Enable response capture with explicit allowed origins when starting a new session.", 409)
	}
	if !captureActive(s) {
		return s, fail("capture_expired", "Control changed. Start a fresh capture session before exporting responses.", 409)
	}
	return s, nil
}

func (w *Workspace) prepareCapture(c domain.Command, p domain.Principal) (domain.Session, *domain.CommandData, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	s, err := w.captureControllerLocked(c, p)
	if err != nil {
		return s, nil, err
	}
	// Recheck authority even on replay. Request fingerprints omit leases.
	retry, err := w.taskRetry(c, p)
	if err != nil || retry == nil {
		return s, nil, err
	}
	if retry.Capture == nil || retry.ArtifactID == "" {
		return s, nil, fail("replay_expired", "The capture receipt is no longer available.", 409)
	}
	data, err := w.taskRequestResult(*retry)
	if err != nil {
		return s, nil, err
	}
	data.OperationID = retry.Capture.OperationID
	data.CaptureSummary = &retry.Capture.Summary
	return s, &data, nil
}

func (w *Workspace) exportCapture(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	if _, err := w.running(c.SessionID); err != nil {
		return data, err
	}
	queue := w.lock(c.SessionID)
	queue.Lock()
	defer queue.Unlock()
	if err := ctx.Err(); err != nil {
		return data, err
	}
	s, replay, err := w.prepareCapture(c, p)
	if err != nil {
		return data, err
	}
	if replay != nil {
		return *replay, nil
	}
	requestCtx, cancel, err := w.beginInput(ctx, s.ID, p, s.Generation, c.Lease)
	if err != nil {
		return data, err
	}
	defer cancel()
	artifact, summary, err := w.stageCapture(requestCtx, s, nil)
	if err != nil {
		return data, err
	}
	defer artifact.discard()
	op := w.operation("", s, p, c.Type, "Exported response evidence", "succeeded")
	op.CompletedAt = new(artifact.CreatedAt)
	receipt := taskRequest{ArtifactID: artifact.ID, Capture: &captureReceipt{OperationID: op.ID, Summary: *summary}}
	if err = w.commitCapture(requestCtx, c, p, artifact, op, receipt); err != nil {
		return data, err
	}
	artifact.committed = true
	w.publishOperation(op)
	return domain.CommandData{Artifact: &artifact.Artifact, CaptureSummary: summary, OperationID: op.ID}, nil
}

func (w *Workspace) stageCapture(requestCtx context.Context, s domain.Session, run domain.RunCapture) (*stagedArtifact, *domain.CaptureSummary, error) {
	var snapshot *domain.ResponseEvidence
	var err error
	if run != nil {
		snapshot, err = run.Evidence(requestCtx)
	} else {
		snapshot, err = w.runtime.CaptureEvidence(requestCtx, s.ID, true)
	}
	if errors.Is(err, domain.ErrNotImplemented) {
		return nil, nil, fail("capture_unavailable", "This browser runtime cannot provide response evidence.", 409)
	}
	if err != nil {
		if requestCtx.Err() != nil {
			return nil, nil, asError(requestCtx.Err())
		}
		// A raw browser error may contain response data or an upstream URL.
		return nil, nil, fail("capture_unavailable", "The browser could not provide response evidence.", 409)
	}
	if err = requestCtx.Err(); err != nil {
		return nil, nil, asError(err)
	}
	var summary *domain.CaptureSummary
	artifact, err := w.stageArtifact(requestCtx, domain.CaptureArchiveLimit, func(out io.Writer) error {
		var writeErr error
		summary, writeErr = writeCaptureArchive(requestCtx, out, s, snapshot)
		return writeErr
	})
	if err != nil {
		return nil, nil, err
	}
	artifact.Kind = domain.CaptureArtifactKind
	artifact.CapturedBodyBytes = summary.StoredBytes
	artifact.Name = "capture-" + s.ID + ".jsonl.gz"
	artifact.Owner = &domain.ArtifactOwner{Kind: "session", ID: s.ID}
	artifact.ProfileID = new(s.ProfileID)
	artifact.MIMEType = "application/gzip"
	artifact.CreatedAt = now()
	return artifact, summary, nil
}

// Manual exports belong to a Session. Automatic evidence is deleted with
// its Run, but still needs the original Session ID for scope and quota checks.
func captureSessionID(a domain.Artifact) string {
	if a.Owner == nil || a.Owner.ID == "" {
		return ""
	}
	switch a.Owner.Kind {
	case "session":
		if a.CaptureSessionID == "" {
			return a.Owner.ID
		}
	case "run":
		return a.CaptureSessionID
	}
	return ""
}

// Publication shares the revocation fence and one transaction for capacity,
// private artifact metadata, audit operation and retry receipt. No CDP or
// compression work happens with the control lock held.
func (w *Workspace) commitCapture(ctx context.Context, c domain.Command, p domain.Principal, artifact *stagedArtifact, op domain.Operation, receipt taskRequest) error {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	session, err := w.captureControllerLocked(c, p)
	if err != nil {
		return err
	}
	if retry, err := w.taskRetry(c, p); err != nil {
		return err
	} else if retry != nil {
		return fail("request_conflict", "Check the existing capture receipt before requesting another export.", 409)
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		if err := commitCaptureArtifact(ctx, tx, session, artifact, op); err != nil {
			return err
		}
		return w.saveTaskRequestLocked(tx, c, p, receipt)
	})
}

func commitCaptureArtifact(ctx context.Context, tx *store.Tx, session domain.Session, artifact *stagedArtifact, op domain.Operation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var artifacts []domain.Artifact
	if err := tx.List("artifact", &artifacts); err != nil {
		return err
	}
	available := int64(domain.CaptureWorkspaceLimit)
	remaining := session.Capture.MaxTotalBytes
	for _, prior := range artifacts {
		if prior.Kind != domain.CaptureArtifactKind {
			continue
		}
		if prior.Bytes < 0 || prior.Bytes > available {
			available = 0
			break
		}
		available -= prior.Bytes
		if captureSessionID(prior) == session.ID {
			if prior.CapturedBodyBytes < 0 || prior.CapturedBodyBytes > remaining {
				remaining = -1
				break
			}
			remaining -= prior.CapturedBodyBytes
		}
	}
	if artifact.CapturedBodyBytes > remaining {
		return fail("capture_quota", "This export exceeds the remaining session budget. Reuse a saved export or review earlier evidence before deleting any.", 409)
	}
	if artifact.Bytes > available {
		return fail("capture_quota", "The workspace evidence quota is full. Review saved exports before deleting any.", 409)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := artifact.commit(tx); err != nil {
		return err
	}
	if err := tx.Set("operation", op.ID, op, nil); err != nil {
		return err
	}
	return ctx.Err()
}

// Lookup reads a private artifact by ID only. There is no live session, page
// evaluation, network fallback or runtime call on this path.
func (w *Workspace) lookupCapture(ctx context.Context, c domain.Command) (*domain.CapturedResponse, error) {
	var query domain.CaptureLookup
	if err := strict(c.Input, &query); err != nil {
		return nil, err
	}
	query, err := query.Normalize()
	if err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	a, raw, err := w.readCaptureArchive(ctx, c.ArtifactID)
	if err != nil {
		return nil, err
	}
	return lookupCaptureArchive(ctx, bytes.NewReader(raw), a, query)
}

func (w *Workspace) readCaptureArchive(ctx context.Context, id string) (domain.Artifact, []byte, error) {
	a, err := get[domain.Artifact](w.store, "artifact", id, "Artifact not found.")
	if err != nil {
		return domain.Artifact{}, nil, err
	}
	if a.Kind != domain.CaptureArtifactKind || a.ID != id || !filepath.IsLocal(a.ID) || filepath.Base(a.ID) != a.ID {
		return domain.Artifact{}, nil, fail("artifact_not_found", "Capture artifact not found.", 404)
	}
	if err := ctx.Err(); err != nil {
		return domain.Artifact{}, nil, err
	}
	raw, err := privatefs.ReadFile(filepath.Join(w.dataDir, "artifacts", a.ID), domain.CaptureArchiveLimit, true)
	if err != nil {
		return domain.Artifact{}, nil, fail("capture_unavailable", "The private capture file is unavailable or outside its limits.", 409)
	}
	return a, raw, nil
}
