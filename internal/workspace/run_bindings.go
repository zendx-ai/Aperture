package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/uploads"
)

var managedFileID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (w *Workspace) uploadReferences() (map[string]bool, error) {
	refs := map[string]bool{}
	var tasks []domain.Task
	if err := w.store.List("task", &tasks); err != nil {
		return nil, err
	}
	for _, task := range tasks {
		for _, binding := range task.Config.Source.Bindings {
			if binding.Value.Kind == "file" {
				refs[binding.Value.FileID] = true
			}
		}
	}
	var proposals []domain.Proposal
	if err := w.store.List("proposal", &proposals); err != nil {
		return nil, err
	}
	for _, proposal := range proposals {
		if (proposal.Status == "pending" || proposal.Status == "executing" || proposal.Status == "uncertain") && proposal.Action.Type == "upload" {
			refs[proposal.Action.FileID] = true
		}
	}
	return refs, nil
}

func (w *Workspace) withUploadReferences(change func() error) error {
	return uploads.UpdateReferences(filepath.Join(w.dataDir, "uploads"), time.Now(), change)
}

func (w *Workspace) bindingSource(v domain.ValueRef, parameters map[string]string, profileID string) (string, string, error) {
	if e := validateValueRef(v, parameters); e != nil {
		return "", "", e
	}
	switch v.Kind {
	case "parameter":
		return parameters[v.Name], "", nil
	case "text":
		return *v.Text, "", nil
	case "record":
		r, e := w.getRun(v.RunID)
		if e != nil {
			return "", "", e
		}
		if r.Config.ProfileID != profileID {
			return "", "", fail("binding_forbidden", "Record bindings must belong to the selected profile.", 403)
		}
		row, e := w.store.RunRecord(v.RunID, v.RecordID)
		if e != nil || row.ContentDigest != v.Digest {
			return "", "", fail("binding_missing", "The pinned record version is unavailable.", 409)
		}
		field, ok := row.Fields[v.Field]
		if !ok || field.Value == nil || field.Truncated {
			return "", "", fail("binding_missing", "The requested exact record field is unavailable or truncated.", 409)
		}
		return *field.Value, "", nil
	case "file":
		if !managedFileID.MatchString(v.FileID) {
			return "", "", fail("binding_missing", "Use a managed workspace upload ID.", 400)
		}
		path := filepath.Join(w.dataDir, "uploads", v.FileID)
		file, release, e := uploads.Open(filepath.Dir(path), v.FileID)
		if e != nil {
			return "", "", fail("binding_missing", "The pinned upload is unavailable or changed.", 409)
		}
		defer release()
		info, e := file.Stat()
		if e != nil || info.Size() != v.SizeBytes {
			return "", "", fail("binding_missing", "The pinned upload is unavailable or changed.", 409)
		}
		digest := sha256.New()
		n, e := io.Copy(digest, io.LimitReader(file, uploads.MaxBytes+1))
		if e != nil || n != v.SizeBytes || hex.EncodeToString(digest.Sum(nil)) != v.Digest {
			return "", "", fail("binding_missing", "The upload bytes do not match the pinned digest.", 409)
		}
		var meta struct {
			Name     string `json:"name"`
			MIMEType string `json:"mimeType"`
		}
		raw, e := os.ReadFile(path + ".json")
		if e != nil || json.Unmarshal(raw, &meta) != nil {
			return "", "", fail("binding_missing", "Upload filename metadata is unavailable.", 409)
		}
		name := filepath.Base(strings.ReplaceAll(meta.Name, "\\", "/"))
		if name == "" || name == "." || name == "/" {
			name = "upload"
		}
		return "", name, nil
	}
	return "", "", fail("binding_invalid", "Binding source is invalid.", 400)
}
func (w *Workspace) bindCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	var b domain.FieldBinding
	if e := strict(c.Input, &b); e != nil {
		return d, e
	}
	receipt, e := w.bindValue(ctx, c.SessionID, c.Lease, p, b, nil, c.RequestID)
	d.Binding = receipt
	return d, e
}
func (w *Workspace) bindValue(ctx context.Context, sid string, lease *domain.Lease, p domain.Principal, b domain.FieldBinding, parameters map[string]string, requestID string) (*domain.BindingReceipt, error) {
	if e := (domain.Locator{Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow}).Validate(); e != nil {
		return nil, fail("binding_invalid", "binding: "+e.Error(), 400)
	}
	generation, e := w.grant(sid, p, lease)
	if e != nil {
		return nil, e
	}
	m := w.lock(sid)
	m.Lock()
	defer m.Unlock()
	c := domain.Command{Type: "session.bind", SessionID: sid, Input: canonicalJSON(b), RequestID: requestID}
	if requestID != "" {
		w.runMu.Lock()
		retry, e := w.taskRetry(c, p)
		if e != nil {
			w.runMu.Unlock()
			return nil, e
		}
		if retry != nil {
			d, e := w.taskRequestResult(*retry)
			w.runMu.Unlock()
			return d.Binding, e
		}
		w.runMu.Unlock()
	}
	session, e := w.session(sid)
	if e != nil {
		return nil, e
	}
	text, fileName, e := w.bindingSource(b.Value, parameters, session.ProfileID)
	if e != nil {
		return nil, e
	}
	input, cancel, e := w.beginInput(ctx, sid, p, generation, lease)
	if e != nil {
		return nil, e
	}
	defer cancel()
	before, e := w.runtime.ReadBindingTarget(input, sid, domain.BindingTarget{Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow})
	if e != nil {
		if scopeErr := w.attentionForScopeError(sid, e); scopeErr != nil {
			return nil, scopeErr
		}
		return nil, asError(e)
	}
	policy, e := w.inputPolicy(sid)
	if e != nil {
		return nil, e
	}
	action := domain.BrowserAction{Type: "fill", Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow, Revision: &before.Revision, Text: text}
	if b.Value.Kind == "file" {
		action = domain.BrowserAction{Type: "upload", Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow, Revision: &before.Revision, FileID: b.Value.FileID}
	}
	op := w.operation("", session, p, "session.bind", "Bind an exact value", "running")
	receipt := &domain.BindingReceipt{OperationID: op.ID, Coverage: "Outcome has not been verified."}
	e = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if requestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{Binding: receipt})
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	failure := func(cause error, status string) (*domain.BindingReceipt, error) {
		detail := "Exact input verification did not complete. Inspect before retrying."
		if status == "failed" {
			detail = "Input was not dispatched. Inspect the target before retrying."
		}
		if e := w.finishOperation(op.ID, status, detail); e != nil {
			return receipt, fail("receipt_failed", "Input may have run, but its receipt could not be saved.", 500)
		}
		if e := w.attentionForScopeError(sid, cause); e != nil {
			return receipt, e
		}
		return receipt, asError(cause)
	}
	w.rememberDiagnosticSecrets(sid, text, fileName)
	if action.Type == "upload" {
		w.rememberDiagnosticUpload(sid, action.FileID)
	}
	if e = w.runtime.Act(input, sid, action, policy); e != nil {
		status := "uncertain"
		if preDispatchError(e, input.Err() != nil) {
			status = "failed"
		}
		return failure(e, status)
	}
	after, e := w.runtime.ReadBindingTarget(input, sid, domain.BindingTarget{Ref: b.Ref, Selector: b.Selector, Frames: b.Frames, Shadow: b.Shadow, PageID: before.PageID, Revision: &before.Revision})
	if e == nil {
		e = input.Err()
	}
	if e != nil {
		return failure(e, "uncertain")
	}
	if e = w.checkGeneration(sid, p, generation, lease); e != nil {
		return failure(e, "uncertain")
	}
	if b.Value.Kind == "file" {
		receipt.Coverage = "Pinned local bytes and selected browser File bytes/name/size verified; remote server receipt is not verified."
	} else {
		receipt.Coverage = "Exact destination text value matched."
	}
	if !bindingMatches(b.Value, text, fileName, after) || after.PageID != before.PageID || after.Revision != before.Revision {
		return failure(fail("binding_mismatch", "The destination did not retain the exact input value.", 409), "uncertain")
	}
	if e = w.finishOperation(op.ID, "succeeded", receipt.Coverage); e != nil {
		return receipt, fail("receipt_failed", "Input may have run, but its verified receipt could not be saved.", 500)
	}
	receipt.Verified = true
	return receipt, nil
}

func bindingMatches(source domain.ValueRef, text, fileName string, actual domain.BindingValue) bool {
	if source.Kind != "file" {
		return actual.Value == text
	}
	return len(actual.Files) == 1 && actual.Files[0].Name == fileName &&
		actual.Files[0].Size == source.SizeBytes && actual.Files[0].Digest == source.Digest
}

// A subsequent edit can reset an earlier control. Read the complete set again
// on the original document before the task is allowed to apply the filter.
func (w *Workspace) verifyBindings(ctx context.Context, sid string, lease *domain.Lease, p domain.Principal, bindings []domain.FieldBinding, parameters map[string]string, pageID string, revision int) error {
	generation, err := w.grant(sid, p, lease)
	if err != nil {
		return err
	}
	m := w.lock(sid)
	m.Lock()
	defer m.Unlock()
	session, err := w.session(sid)
	if err != nil {
		return err
	}
	input, cancel, err := w.beginInput(ctx, sid, p, generation, lease)
	if err != nil {
		return err
	}
	defer cancel()
	if err := w.checkBindingSet(input, sid, session.ProfileID, bindings, parameters, pageID, revision); err != nil {
		return err
	}
	return w.checkGeneration(sid, p, generation, lease)
}

func (w *Workspace) checkBindingSet(input context.Context, sid, profileID string, bindings []domain.FieldBinding, parameters map[string]string, pageID string, revision int) error {
	for _, binding := range bindings {
		text, name, err := w.bindingSource(binding.Value, parameters, profileID)
		if err != nil {
			return err
		}
		value, err := w.runtime.ReadBindingTarget(input, sid, domain.BindingTarget{Ref: binding.Ref, Selector: binding.Selector, Frames: binding.Frames, Shadow: binding.Shadow, PageID: pageID, Revision: &revision})
		if err != nil {
			return err
		}
		if !bindingMatches(binding.Value, text, name, value) || value.PageID != pageID || value.Revision != revision {
			return fail("binding_mismatch", "The complete destination input set no longer matches the pinned values.", 409)
		}
	}
	return input.Err()
}
