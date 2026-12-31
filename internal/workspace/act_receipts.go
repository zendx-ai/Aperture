package workspace

import (
	"context"
	"encoding/json"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func validateAction(a *domain.BrowserAction) error {
	if a == nil {
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	bad := func() error { return fail("invalid_action", "Browser action is invalid.", 400) }
	if a.Revision != nil && *a.Revision < 0 {
		return bad()
	}
	switch a.Type {
	case "navigate":
		if a.URL == "" || domain.UTF16Len(a.URL) > 8000 {
			return bad()
		}
		if a.WaitUntil != "" && a.WaitUntil != "domcontentloaded" && a.WaitUntil != "commit" && a.WaitUntil != "none" {
			return fail("invalid_action", "waitUntil must be domcontentloaded, commit, or none.", 400)
		}
		return validURL(a.URL)
	case "newPage":
		if domain.UTF16Len(a.URL) > 8000 {
			return bad()
		}
		if a.WaitUntil != "" && a.WaitUntil != "domcontentloaded" && a.WaitUntil != "commit" && a.WaitUntil != "none" {
			return fail("invalid_action", "waitUntil must be domcontentloaded, commit, or none.", 400)
		}
		if a.URL != "" {
			return validURL(a.URL)
		}
	case "click", "fill", "type", "upload", "hover", "select":
		if a.Ref == "" && a.Selector == "" {
			return fail("invalid_action", "Provide an observed reference or selector.", 400)
		}
		if !validSelector(a.Selector) || domain.UTF16Len(a.Ref) > 500 || domain.UTF16Len(a.Text) > 16000 {
			return bad()
		}
		if a.Type == "upload" && !managedFileID.MatchString(a.FileID) {
			return bad()
		}
	case "wait":
		if a.TimeoutMS == nil || *a.TimeoutMS < 1 || *a.TimeoutMS > 60000 || a.Condition == nil {
			return bad()
		}
		if err := a.Condition.Validate(); err != nil {
			return fail("invalid_action", err.Error(), 400)
		}
	case "dialog":
		if a.Policy != domain.DialogAuto && a.Policy != domain.DialogAttention {
			return bad()
		}
	case "press":
		if a.Key == "" || domain.UTF16Len(a.Key) > 100 {
			return bad()
		}
	case "scroll":
		if a.Y == nil || *a.Y < -50000 || *a.Y > 50000 || a.X != nil && (*a.X < -50000 || *a.X > 50000) {
			return bad()
		}
	case "back", "forward", "reload":
	case "switchPage", "closePage":
		if a.PageID == "" || domain.UTF16Len(a.PageID) > 200 {
			return bad()
		}
	case "pointer":
		if a.X == nil || a.Y == nil || *a.X < 0 || *a.Y < 0 || *a.X > 100000 || *a.Y > 100000 || a.Button != "" && a.Button != "left" && a.Button != "right" {
			return bad()
		}
	default:
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	return nil
}

type replayedError struct{ err error }

func (e replayedError) Error() string { return e.err.Error() }
func (e replayedError) Unwrap() error { return e.err }

type actOutcome struct {
	Data       domain.CommandData `json:"data"`
	Error      *Error             `json:"error,omitempty"`
	StatusCode int                `json:"statusCode,omitempty"`
}

func (w *Workspace) rememberBatchObservation(opID string, obs domain.Observation) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.batchObs == nil {
		w.batchObs = map[string]domain.Observation{}
	}
	if _, exists := w.batchObs[opID]; !exists {
		w.batchObsOrder = append(w.batchObsOrder, opID)
		for len(w.batchObsOrder) > 32 {
			evict := w.batchObsOrder[0]
			w.batchObsOrder = w.batchObsOrder[1:]
			delete(w.batchObs, evict)
		}
	}
	w.batchObs[opID] = obs
}

func (w *Workspace) batchObservation(opID string) (domain.Observation, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	obs, ok := w.batchObs[opID]
	return obs, ok
}

func (w *Workspace) replayAct(record requestRecord) (domain.CommandData, error) {
	data := domain.CommandData{OperationID: record.OperationID}
	if record.PrunedAt != "" {
		problem := fail("replay_expired", "The operation receipt expired under workspace retention. Inspect current state before retrying.", 409)
		problem.OperationID = record.OperationID
		return data, problem
	}
	var outcome actOutcome
	if ok, err := w.store.Get("act-outcome", record.OperationID, &outcome); err != nil {
		return data, err
	} else if ok {
		if outcome.Data.Observation == nil {
			if obs, hasObs := w.batchObservation(record.OperationID); hasObs {
				outcome.Data.Observation = &obs
			}
		}
		if outcome.Error != nil {
			outcome.Error.StatusCode = outcome.StatusCode
			return outcome.Data, replayedError{outcome.Error}
		}
		return outcome.Data, nil
	}
	op, err := get[domain.Operation](w.store, "operation", record.OperationID, "Operation receipt is unavailable.")
	if err != nil {
		return data, err
	}
	w.mu.Lock()
	attempting := w.actAttempts[op.ID]
	w.mu.Unlock()
	if op.Status == "running" && attempting {
		problem := fail("request_in_progress", "This request is still running. Use this ID to read its first outcome.", 409)
		problem.OperationID = record.OperationID
		return data, problem
	}
	problem := fail("operation_uncertain", "The original outcome is unavailable. Inspect the operation before preparing another action.", 409)
	problem.OperationID = record.OperationID
	return data, problem
}

func (w *Workspace) settleAct(op domain.Operation, data domain.CommandData, status string, cause error, replayable bool) (domain.CommandData, error) {
	liveData := w.publicData(data)
	var liveErr *Error
	if cause != nil {
		safe := *asError(cause)
		safe.OperationID = op.ID
		if data.Batch != nil {
			safe.Batch = data.Batch
		}
		liveErr = &safe
	}
	storedData := liveData
	if storedData.Observation != nil {
		if replayable {
			w.rememberBatchObservation(op.ID, *storedData.Observation)
		}
		// Never persist untrusted page text or element values inside act-outcome.
		storedData.Observation = nil
	}
	outcome := actOutcome{Data: storedData}
	if liveErr != nil {
		copyErr := *liveErr
		outcome.Error = &copyErr
		outcome.StatusCode = copyErr.StatusCode
	}
	op.Status = status
	op.CompletedAt = new(now())
	if liveErr != nil {
		op.Detail = new(liveErr.Message)
	} else {
		op.Detail = new("Input dispatch completed; this is not a website transaction confirmation.")
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		var current domain.Operation
		if found, err := tx.Operation(op.ID, &current); err != nil {
			return err
		} else if found {
			op.Dialog = current.Dialog
			op.DialogEvents = current.DialogEvents
		}
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if replayable {
			return tx.Set("act-outcome", op.ID, outcome, nil)
		}
		return nil
	}); err != nil {
		problem := fail("receipt_failed", "The action receipt could not be saved. Inspect before preparing another action.", 500)
		problem.OperationID = op.ID
		return data, problem
	}
	w.publishOperation(op)
	if liveErr != nil {
		return liveData, liveErr
	}
	return liveData, nil
}

func (w *Workspace) actCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	return w.executeInputOp(ctx, c, p, inputOpSpec{
		kind:    "session.act",
		summary: "Browser " + c.Action.Type,
		payload: c.Action,
		actions: []domain.BrowserAction{*c.Action},
		validate: func() error {
			return validateAction(c.Action)
		},
	})
}

type requestRecord struct {
	ProposalID   string `json:"proposalId,omitempty"`
	OperationID  string `json:"operationId,omitempty"`
	SessionID    string `json:"sessionId"`
	Command      string `json:"command,omitempty"`
	CredentialID string `json:"credentialId,omitempty"`
	Client       string `json:"client,omitempty"`
	OutcomeCode  string `json:"outcomeCode,omitempty"`
	PrunedAt     string `json:"prunedAt,omitempty"`
}

func (w *Workspace) previousRequest(key, h string) (*requestRecord, error) {
	stored, result, found, err := w.store.Request(key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	if stored != h {
		if strings.HasPrefix(h, "v2:") && !strings.HasPrefix(stored, "v2:") {
			var legacy requestRecord
			if json.Unmarshal(result, &legacy) == nil && (legacy.ProposalID != "" || (legacy.PrunedAt != "" && (legacy.Command == "" || legacy.Command == "proposal.submit" || legacy.Command == "proposal.create"))) {
				return nil, fail("replay_expired", "This legacy proposal receipt predates principal-scoped request IDs. Inspect state before retrying.", 409)
			}
		}
		return nil, fail("request_conflict", "This request ID was already used with a different command.", 409)
	}
	var record requestRecord
	if err = json.Unmarshal(result, &record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (w *Workspace) operation(id string, s domain.Session, p domain.Principal, kind, summary, status string) domain.Operation {
	if id == "" {
		id = newID()
	}
	return domain.Operation{ID: id, SessionID: new(s.ID), ProfileID: new(s.ProfileID), Actor: p.ID, Type: kind, Summary: summary, Status: status, CreatedAt: now()}
}

func (w *Workspace) finishOperation(id, status, detail string) error {
	var settled domain.Operation
	if err := w.store.Transaction(func(tx *store.Tx) error {
		var op domain.Operation
		ok, err := tx.Operation(id, &op)
		if err != nil {
			return err
		}
		if !ok {
			return fail("operation_missing", "Operation receipt is unavailable.", 500)
		}
		op.Status = status
		op.Detail = &detail
		op.CompletedAt = new(now())
		settled = op
		return tx.Set("operation", id, op, nil)
	}); err != nil {
		return err
	}
	w.publishOperation(settled)
	return nil
}
