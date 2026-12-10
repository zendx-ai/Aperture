package workspace

import (
	"aperture/internal/uploads"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type evaluationOutcome struct {
	Data       domain.CommandData `json:"data"`
	Error      *Error             `json:"error,omitempty"`
	StatusCode int                `json:"statusCode,omitempty"`
}

type evaluationRequest struct {
	OperationID string `json:"operationId"`
	Rejection   *Error `json:"rejection,omitempty"`
	StatusCode  int    `json:"statusCode,omitempty"`
	PrunedAt    string `json:"prunedAt,omitempty"`
	OutcomeCode string `json:"outcomeCode,omitempty"`
}

func (w *Workspace) evaluateCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	s, err := w.session(c.SessionID)
	if err != nil {
		return domain.CommandData{}, err
	}

	world := c.World
	if world == "" {
		world = domain.WorldIsolated
	}
	timeout := 5000
	if c.TimeoutMS != nil {
		timeout = *c.TimeoutMS
	}
	credential := p.CredentialID
	if credential == "" {
		credential = p.Kind + ":" + p.ID
	}
	binding := sensitiveReplyBinding{CredentialID: credential, Client: p.ID, Command: c.Type, SessionID: c.SessionID, RequestID: c.RequestID, Generation: s.Generation}
	payload := map[string]any{"pageId": c.PageID, "frame": c.Frame, "expression": c.Expression, "world": world, "timeoutMs": timeout}
	id := hash(canonicalJSON([]string{binding.CredentialID, binding.Client, binding.RequestID}))
	key := "evaluation:" + id
	fingerprint := hash(canonicalJSON(map[string]any{"command": c.Type, "sessionId": c.SessionID, "payload": payload}))
	stored, previous, found, err := w.store.Request(key)
	if err != nil {
		return domain.CommandData{}, err
	}
	var prior evaluationRequest
	if found {
		if stored != fingerprint {
			return domain.CommandData{}, fail("request_conflict", "Use a new request ID for a different evaluation.", 409)
		}
		if err := json.Unmarshal(previous, &prior); err != nil {
			return domain.CommandData{}, err
		}
		if prior.PrunedAt != "" {
			problem := fail("replay_expired", "The evaluation receipt expired under workspace retention. Inspect state before retrying.", 409)
			problem.OperationID = prior.OperationID
			return domain.CommandData{OperationID: prior.OperationID}, problem
		}
		if prior.Rejection != nil {
			prior.Rejection.StatusCode = prior.StatusCode
			return domain.CommandData{OperationID: prior.OperationID}, prior.Rejection
		}
		var reservation sensitiveReservation
		if present, err := w.store.Get("sensitive-reply", id, &reservation); err != nil {
			return domain.CommandData{}, err
		} else if !present {
			problem := fail("replay_expired", "The private evaluation reply expired. Inspect the original operation before a new request.", 409)
			problem.OperationID = prior.OperationID
			return domain.CommandData{OperationID: prior.OperationID}, problem
		}
	}
	reject := func(cause error) (domain.CommandData, error) {
		if found {
			problem := *asError(cause)
			problem.OperationID = prior.OperationID
			return domain.CommandData{OperationID: prior.OperationID}, &problem
		}
		op := w.operation("", s, p, c.Type, "Evaluate JavaScript", "failed")
		problem := *asError(cause)
		problem.OperationID = op.ID
		op.CompletedAt = new(now())
		op.Detail = new(problem.Message)
		if err := w.store.Transaction(func(tx *store.Tx) error {
			if err := tx.Set("operation", op.ID, op, nil); err != nil {
				return err
			}
			return tx.SaveRequest(key, fingerprint, evaluationRequest{OperationID: op.ID, Rejection: &problem, StatusCode: problem.StatusCode})
		}); err != nil {
			return domain.CommandData{}, err
		}
		return domain.CommandData{OperationID: op.ID}, &problem
	}
	if s.External != nil || s.Control == "external" {
		return reject(fail("externally_controlled", "Detach external control before evaluating.", 409))
	}
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return reject(err)
	}
	binding.Generation = generation
	op := w.operation("", s, p, c.Type, "Evaluate JavaScript", "running")
	created := false
	w.controlMu.Lock()
	reply, err := w.sensitiveReply(binding, payload, time.Now(), func() error {
		current, err := w.grantLocked(c.SessionID, p, c.Lease)
		if err == nil && current != generation {
			return fail("stale_lease", "Control changed. Acquire a new lease before evaluating.", 409)
		}
		return err
	}, func(r sensitiveReservation) bool { return r.Binding.Generation == generation }, func(tx *store.Tx, _ sensitiveReservation) (any, error) {
		if err := tx.Set("operation", op.ID, op, nil); err != nil {
			return nil, err
		}
		if err := tx.SaveRequest(key, fingerprint, evaluationRequest{OperationID: op.ID}); err != nil {
			return nil, err
		}
		created = true
		return evaluationOutcome{Data: domain.CommandData{OperationID: op.ID}, Error: fail("operation_uncertain", "The evaluation has no settled receipt. Inspect before issuing another request.", 409), StatusCode: 409}, nil
	})
	w.controlMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}
	if !created {
		var outcome evaluationOutcome
		if err := json.Unmarshal(reply, &outcome); err != nil {
			return domain.CommandData{}, err
		}
		if outcome.Error != nil {
			outcome.Error.StatusCode = outcome.StatusCode
			outcome.Error.OperationID = outcome.Data.OperationID
			return outcome.Data, outcome.Error
		}
		return outcome.Data, nil
	}
	inputCtx, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	data := domain.CommandData{OperationID: op.ID}
	status := "failed"
	if err == nil {
		defer cancel()
		deadline, done := context.WithTimeout(inputCtx, time.Duration(timeout)*time.Millisecond+time.Second)
		defer done()
		value, e := w.runtime.Evaluate(deadline, c.SessionID, domain.EvaluateInput{PageID: c.PageID, Frame: c.Frame, Expression: c.Expression, World: world, TimeoutMS: timeout, BeforeDispatch: func() error { return w.checkGeneration(c.SessionID, p, generation, c.Lease) }})
		undispatched := e != nil && preDispatchError(e, deadline.Err() != nil)
		err = e
		if err == nil {
			err = deadline.Err()
		}
		if err == nil {
			err = w.checkGeneration(c.SessionID, p, generation, c.Lease)
		}
		status = "uncertain"
		if err == nil {
			data.Evaluation = &value
			status = "succeeded"
			w.touch(c.SessionID)
		} else if undispatched {
			status = "failed"
		}
	}
	outcome := evaluationOutcome{Data: data}
	op.Status = status
	op.CompletedAt = new(now())
	if err != nil {
		problem := *asError(err)
		problem.OperationID = op.ID
		outcome.Error = &problem
		outcome.StatusCode = problem.StatusCode
		op.Detail = new("Evaluation did not complete; inspect its recorded outcome.")
	} else {
		op.Detail = new("Evaluation returned; this does not confirm a website transaction.")
	}
	var reservation sensitiveReservation
	if ok, e := w.store.Get("sensitive-reply", id, &reservation); e != nil || !ok {
		if e != nil {
			return data, e
		}
		return data, fail("receipt_failed", "Evaluation receipt is unavailable. Inspect before retrying.", 500)
	}
	encoded, errSeal := json.Marshal(outcome)
	if errSeal != nil {
		return data, errSeal
	}
	sealed, errSeal := w.seal(sealedSensitiveReply{Binding: reservation.Binding, Fingerprint: reservation.Fingerprint, Reply: encoded})
	if errSeal != nil {
		return data, errSeal
	}
	if e := w.store.Transaction(func(tx *store.Tx) error {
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
		return tx.Set("sensitive-reply", id, reservation, &sealed)
	}); e != nil {
		return data, fail("receipt_failed", "Evaluation receipt could not be saved. Inspect before retrying.", 500)
	}
	if outcome.Error != nil {
		return data, outcome.Error
	}
	return data, nil
}

func (w *Workspace) diagnosticCommand(ctx context.Context, c domain.Command) (*domain.DiagnosticPage, error) {
	session, err := w.session(c.SessionID)
	if err != nil {
		return nil, err
	}
	if c.Type == "session.console" && !session.ConsoleCapture {
		return &domain.DiagnosticPage{Enabled: false, Items: []domain.DiagnosticEntry{}}, nil
	}
	query := domain.DiagnosticQuery{PageID: c.PageID, Cursor: c.Cursor, Limit: 50}
	if c.Limit != nil {
		query.Limit = *c.Limit
	}
	var result domain.DiagnosticPage
	if c.Type == "session.console" {
		result, err = w.runtime.Console(ctx, c.SessionID, query)
	} else {
		result, err = w.runtime.Network(ctx, c.SessionID, query)
	}
	if err != nil {
		return nil, asError(err)
	}
	return &result, nil
}

func (w *Workspace) rememberDiagnosticSecrets(id string, values ...string) {
	if runtime, ok := w.runtime.(interface{ RememberDiagnosticSecrets(string, ...string) }); ok {
		filtered := make([]string, 0, len(values))
		for _, value := range values {
			if len(value) >= 6 {
				filtered = append(filtered, value)
			}
		}
		runtime.RememberDiagnosticSecrets(id, filtered...)
	}
}
func (w *Workspace) rememberDiagnosticUpload(id, fileID string) {
	file, release, err := uploads.Open(filepath.Join(w.dataDir, "uploads"), fileID)
	if err != nil {
		return
	}
	defer release()
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err == nil && len(data) <= 4096 && strings.HasPrefix(http.DetectContentType(data), "text/") {
		if runtime, ok := w.runtime.(interface{ RememberDiagnosticSecrets(string, ...string) }); ok {
			runtime.RememberDiagnosticSecrets(id, string(data))
		}
	}
	raw, err := os.ReadFile(filepath.Join(w.dataDir, "uploads", fileID+".json"))
	if err != nil {
		return
	}
	var meta struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &meta) == nil {
		w.rememberDiagnosticSecrets(id, meta.Name)
	}
}
func (w *Workspace) rememberDiagnosticCommand(c domain.Command) {
	if c.Lease != nil {
		w.rememberDiagnosticSecrets(c.SessionID, c.Lease.Token)
	}
	if c.Action != nil {
		w.rememberDiagnosticSecrets(c.SessionID, c.Action.Text)
		if c.Action.Type == "upload" {
			w.rememberDiagnosticUpload(c.SessionID, c.Action.FileID)
		}
	}
	if c.PromptText != nil {
		w.rememberDiagnosticSecrets(c.SessionID, *c.PromptText)
	}
}
