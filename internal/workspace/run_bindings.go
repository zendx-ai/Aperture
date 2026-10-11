package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

var managedFileID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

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
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() != v.SizeBytes || info.Size() > 20<<20 {
			return "", "", fail("binding_missing", "The pinned upload is unavailable or changed.", 409)
		}
		digest, e := hashFile(path)
		if e != nil || digest != v.Digest {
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
	if b.Selector == "" || !validSelector(b.Selector) {
		return nil, fail("binding_invalid", "Choose one input selector.", 400)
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
	before, e := w.runtime.ReadBindingTarget(input, sid, domain.BindingTarget{Selector: b.Selector})
	if e != nil {
		return nil, asError(e)
	}
	policy, e := w.inputPolicy(sid)
	if e != nil {
		return nil, e
	}
	action := domain.BrowserAction{Type: "fill", Selector: b.Selector, Revision: &before.Revision, Text: text}
	if b.Value.Kind == "file" {
		action = domain.BrowserAction{Type: "upload", Selector: b.Selector, Revision: &before.Revision, FileID: b.Value.FileID}
	}
	op := w.operation("", session, p, "session.bind", "Bind an exact value", "running")
	receipt := &domain.BindingReceipt{OperationID: op.ID, Coverage: "Outcome has not been verified."}
	e = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if requestID != "" {
			return saveTaskRequest(tx, c, p, taskRequest{Binding: receipt})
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
		return receipt, asError(cause)
	}
	if e = w.runtime.Act(input, sid, action, policy); e != nil {
		status := "uncertain"
		if preDispatchError(e, input.Err() != nil) {
			status = "failed"
		}
		return failure(e, status)
	}
	after, e := w.runtime.ReadBindingTarget(input, sid, domain.BindingTarget{Selector: b.Selector, PageID: before.PageID, Revision: &before.Revision})
	if e == nil {
		e = input.Err()
	}
	if e != nil {
		return failure(e, "uncertain")
	}
	if e = w.checkGeneration(sid, p, generation, lease); e != nil {
		return failure(e, "uncertain")
	}
	matched := after.Value == text
	if b.Value.Kind == "file" {
		matched = len(after.Files) == 1 && after.Files[0].Name == fileName && after.Files[0].Size == b.Value.SizeBytes && after.Files[0].Digest == b.Value.Digest
		receipt.Coverage = "Pinned local bytes and selected browser File bytes/name/size verified; remote server receipt is not verified."
	} else {
		receipt.Coverage = "Exact destination text value matched."
	}
	if !matched || after.PageID != before.PageID || after.Revision != before.Revision {
		return failure(fail("binding_mismatch", "The destination did not retain the exact input value.", 409), "uncertain")
	}
	if e = w.finishOperation(op.ID, "succeeded", receipt.Coverage); e != nil {
		return receipt, fail("receipt_failed", "Input may have run, but its verified receipt could not be saved.", 500)
	}
	receipt.Verified = true
	return receipt, nil
}
