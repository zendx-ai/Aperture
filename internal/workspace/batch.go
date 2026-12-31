package workspace

import (
	"context"
	"errors"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type inputOpSpec struct {
	kind          string
	summary       string
	payload       any
	actions       []domain.BrowserAction
	batch         bool
	validate      func() error
	observePageID string
	observeOpts   *domain.ObserveOptions
}

func (w *Workspace) batchCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var in domain.BatchInput
	if err := strict(c.Input, &in); err != nil {
		return domain.CommandData{}, err
	}
	if len(in.Actions) == 0 || len(in.Actions) > 20 {
		return domain.CommandData{}, fail("validation_error", "Provide 1 to 20 actions for session.batch.", 400)
	}
	for i := range in.Actions {
		if err := validateAction(&in.Actions[i]); err != nil {
			return domain.CommandData{}, err
		}
	}
	var observeOpts *domain.ObserveOptions
	var observePageID string
	if in.Observe != nil {
		observePageID = in.Observe.PageID
		var register func(*domain.Artifact) error
		if in.Observe.ToFile != nil && *in.Observe.ToFile {
			register = w.observeArtifactRegistrar(c.SessionID)
		}
		opts, err := in.Observe.ToObserveOptions(register)
		if err != nil {
			return domain.CommandData{}, fail("validation_error", err.Error(), 400)
		}
		observeOpts = &opts
	}
	return w.executeInputOp(ctx, c, p, inputOpSpec{
		kind:          "session.batch",
		summary:       "Browser batch",
		payload:       in,
		actions:       in.Actions,
		batch:         true,
		observePageID: observePageID,
		observeOpts:   observeOpts,
	})
}

func (w *Workspace) executeInputOp(ctx context.Context, c domain.Command, p domain.Principal, spec inputOpSpec) (domain.CommandData, error) {
	var data domain.CommandData
	payloadField := "input"
	if spec.kind == "session.act" {
		payloadField = "action"
	}
	fingerprint := map[string]any{
		"type":         c.Type,
		"sessionId":    c.SessionID,
		"principalId":  p.ID,
		"credentialId": p.CredentialID,
		payloadField:   spec.payload,
	}
	if c.ExpectedTarget != nil {
		fingerprint["expectedTarget"] = c.ExpectedTarget
	}
	canonical := canonicalJSON(fingerprint)
	h := hash(canonical)
	key := c.RequestID
	if c.RequestID != "" {
		old, err := w.previousRequest(key, h)
		if err != nil {
			return data, err
		}
		if old != nil {
			return w.replayAct(*old)
		}
	}
	session, err := w.session(c.SessionID)
	if err != nil {
		return data, err
	}
	op := w.operation("", session, p, spec.kind, spec.summary, "running")
	data.OperationID = op.ID
	w.mu.Lock()
	w.actAttempts[op.ID] = true
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.actAttempts, op.ID); w.mu.Unlock() }()
	err = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if c.RequestID != "" {
			return tx.SaveRequest(key, h, requestRecord{
				SessionID:    c.SessionID,
				OperationID:  op.ID,
				Command:      c.Type,
				CredentialID: p.CredentialID,
				Client:       p.ID,
			})
		}
		return nil
	})
	if err != nil {
		if c.RequestID != "" {
			if old, e := w.previousRequest(key, h); e == nil && old != nil {
				return w.replayAct(*old)
			}
		}
		return data, err
	}
	rejected := func(err error) (domain.CommandData, error) {
		return w.settleAct(op, data, "failed", err, c.RequestID != "")
	}
	if spec.validate != nil {
		if err = spec.validate(); err != nil {
			return rejected(err)
		}
	}
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return rejected(err)
	}
	for _, action := range spec.actions {
		if action.Type != "navigate" && action.Type != "newPage" && action.Type != "reload" {
			continue
		}
		if err := w.ensureRuntimeHealth(ctx, session, action.URL); err != nil {
			return rejected(err)
		}
		break
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	ctx, err = w.guardExpectedTarget(ctx, c.SessionID, c.ExpectedTarget, p, c.Lease)
	if err != nil {
		return rejected(err)
	}
	if err = w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
		return rejected(err)
	}
	policy, err := w.inputPolicy(c.SessionID)
	if err != nil {
		return rejected(err)
	}
	inputCtx, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	if err != nil {
		return rejected(err)
	}
	if err = inputCtx.Err(); err != nil {
		cancel()
		return rejected(err)
	}
	if c.Lease != nil {
		w.rememberDiagnosticSecrets(c.SessionID, c.Lease.Token)
	}
	for i := range spec.actions {
		w.rememberDiagnosticCommand(domain.Command{SessionID: c.SessionID, Action: &spec.actions[i]})
	}
	var completed int
	if !spec.batch {
		err = w.runtime.Act(inputCtx, c.SessionID, spec.actions[0], policy)
		if err == nil {
			completed = 1
		}
	} else {
		completed, err = w.runtime.ActBatch(inputCtx, c.SessionID, spec.actions, policy)
		if errors.Is(err, domain.ErrNotImplemented) && completed == 0 {
			err = nil
			for _, action := range spec.actions {
				if err = w.runtime.Act(inputCtx, c.SessionID, action, policy); err != nil {
					break
				}
				completed++
			}
		}
	}
	cancelled := inputCtx.Err() != nil
	if err == nil {
		err = inputCtx.Err()
	}
	interrupted := cancelled && ctx.Err() == nil
	cancel()
	if spec.batch {
		data.Batch = &domain.BatchResult{Completed: completed, Total: len(spec.actions)}
	}
	preDispatch := inputPreDispatchError(spec.actions[:completed], err, cancelled)
	if interrupted && !preDispatch && asError(err).Code != "scope_violation" {
		err = fail("action_interrupted", "Control changed while input was in flight. Inspect the page before preparing another action.", 409)
	}
	if persistErr := w.persistDialogPrefix(c.SessionID, spec.actions[:completed]); persistErr != nil {
		if err == nil {
			err = persistErr
		}
		return w.settleAct(op, data, "uncertain", err, c.RequestID != "")
	}
	if err != nil {
		status := "uncertain"
		if preDispatch {
			status = "failed"
		}
		return w.settleAct(op, data, status, err, c.RequestID != "")
	}
	if err = w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
		return w.settleAct(op, data, "uncertain", err, c.RequestID != "")
	}
	if spec.observeOpts != nil {
		o, obsErr := w.runtime.Observe(ctx, c.SessionID, spec.observePageID, *spec.observeOpts)
		if obsErr != nil {
			w.touch(c.SessionID)
			data.Session, _ = w.sessionPointer(c.SessionID)
			return w.settleAct(op, data, "succeeded", obsErr, c.RequestID != "")
		}
		data.Observation = &o
	}
	w.touch(c.SessionID)
	data.Session, err = w.sessionPointer(c.SessionID)
	if err != nil {
		return w.settleAct(op, data, "uncertain", err, c.RequestID != "")
	}
	return w.settleAct(op, data, "succeeded", nil, c.RequestID != "")
}

func (w *Workspace) persistDialogPrefix(sessionID string, executed []domain.BrowserAction) error {
	var policy domain.DialogPolicy
	for _, action := range executed {
		if action.Type == "dialog" {
			policy = action.Policy
		}
	}
	if policy == "" {
		return nil
	}
	_, err := w.updateSession(sessionID, nil, func(s *domain.Session) { s.Dialogs = policy })
	return err
}

func inputPreDispatchError(executed []domain.BrowserAction, err error, cancelled bool) bool {
	if err == nil {
		return false
	}
	var dispatched interface{ DispatchedValue() bool }
	if errors.As(err, &dispatched) {
		return !dispatched.DispatchedValue()
	}
	for _, action := range executed {
		if action.Type != "wait" {
			return false
		}
	}
	return preDispatchError(err, cancelled)
}
