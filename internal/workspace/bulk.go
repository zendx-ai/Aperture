package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/uploads"
)

func (w *Workspace) getBulk(id string) (*domain.BulkOperation, error) {
	op, err := get[domain.BulkOperation](w.store, "bulk", id, "Bulk operation not found.")
	if err != nil {
		return nil, err
	}
	pub := publicBulkOperation(op)
	return &pub, nil
}

type validatedBulkPlan struct {
	input       domain.BulkInput
	tags        []string
	groupID     *string
	assignments map[string]string
	startOpts   struct {
		Display        domain.DisplayMode  `json:"display,omitempty"`
		InputMode      domain.InputMode    `json:"inputMode,omitempty"`
		Dialogs        domain.DialogPolicy `json:"dialogs,omitempty"`
		AllowedOrigins []string            `json:"allowedOrigins,omitempty"`
	}
	cookieFormat string
	cookieMode   string
	cookieFileID string
	cookieBytes  []byte
}

func (w *Workspace) validateBulkPlan(in domain.BulkInput) (validatedBulkPlan, error) {
	var plan validatedBulkPlan
	plan.input = in
	params := in.Params
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}

	switch in.Action {
	case "addTags", "removeTags":
		var p struct {
			Tags []string `json:"tags"`
		}
		if err := strict(params, &p); err != nil {
			return plan, err
		}
		clean, err := normalizeTags(p.Tags)
		if err != nil {
			return plan, err
		}
		if len(clean) == 0 {
			return plan, fail("validation_error", "Provide at least one tag.", 400)
		}
		plan.tags = clean
	case "setGroup":
		var p struct {
			GroupID *string `json:"groupId"`
		}
		if err := bulkAssignment(params, &p); err != nil {
			return plan, err
		}
		if p.GroupID != nil {
			if *p.GroupID == "" {
				return plan, fail("validation_error", "Choose a group or use null to clear the group.", 400)
			}
			if _, err := get[domain.Group](w.store, "group", *p.GroupID, "Group not found."); err != nil {
				return plan, err
			}
			plan.groupID = p.GroupID
		}
	case "assignProxies":
		var p struct {
			ProxyID  *string  `json:"proxyId,omitempty"`
			ProxyIDs []string `json:"proxyIds,omitempty"`
		}
		if err := bulkAssignment(params, &p); err != nil {
			return plan, err
		}
		var pool []string
		if p.ProxyID != nil {
			pool = []string{*p.ProxyID}
		} else if p.ProxyIDs != nil {
			pool = p.ProxyIDs
		} else {
			return plan, fail("validation_error", "Choose a saved connection or provide an empty proxyIds list to clear it.", 400)
		}
		plan.assignments = make(map[string]string, len(in.ProfileIDs))
		for _, pid := range pool {
			if pid == "" {
				return plan, fail("validation_error", "proxyIds cannot contain empty entries.", 400)
			}
			if _, _, err := w.readProxySecret(pid); err != nil {
				return plan, err
			}
		}
		for i, profileID := range in.ProfileIDs {
			if len(pool) == 0 {
				plan.assignments[profileID] = ""
			} else {
				plan.assignments[profileID] = pool[i%len(pool)]
			}
		}
	case "start":
		if err := strict(params, &plan.startOpts); err != nil {
			return plan, err
		}
		// Explicit empty policies must not become defaults when the single
		// session command below is marshaled with omitempty.
		var supplied map[string]json.RawMessage
		_ = json.Unmarshal(params, &supplied)
		for _, value := range supplied {
			if bytes.Equal(value, []byte(`""`)) {
				return plan, fail("validation_error", "Choose a value for each supplied session setting.", 400)
			}
		}
		opts := plan.startOpts
		start := domain.Command{Type: "session.start", ProfileID: in.ProfileIDs[0], Display: opts.Display, InputMode: opts.InputMode, Dialogs: opts.Dialogs}
		if opts.AllowedOrigins != nil {
			start.AllowedOrigins = &opts.AllowedOrigins
		}
		if err := domain.ValidateCommand(start); err != nil {
			return plan, fail("validation_error", "Invalid bulk start settings. "+err.Error(), 400)
		}
	case "stop", "trash":
		if string(params) != "{}" {
			var empty struct{}
			if err := strict(params, &empty); err != nil {
				return plan, err
			}
		}
	case "cookieExport":
		var p struct {
			Format string `json:"format"`
		}
		if err := strict(params, &p); err != nil {
			return plan, err
		}
		if p.Format != "json" && p.Format != "netscape" {
			return plan, fail("validation_error", "format must be json or netscape.", 400)
		}
		plan.cookieFormat = p.Format
	case "cookieImport":
		var p struct {
			Format string `json:"format"`
			Mode   string `json:"mode"`
			FileID string `json:"fileId"`
		}
		if err := strict(params, &p); err != nil {
			return plan, err
		}
		if p.Format != "json" && p.Format != "netscape" {
			return plan, fail("validation_error", "format must be json or netscape.", 400)
		}
		if p.Mode != "merge" && p.Mode != "replace" {
			return plan, fail("validation_error", "mode must be merge or replace.", 400)
		}
		if p.FileID == "" {
			return plan, fail("validation_error", "fileId is required.", 400)
		}
		plan.cookieFormat = p.Format
		plan.cookieMode = p.Mode
		plan.cookieFileID = p.FileID
	default:
		return plan, fail("validation_error", "Unsupported bulk action.", 400)
	}
	return plan, nil
}

// An empty assignment must never be mistaken for an explicit clear.
// The enclosing BulkInput has already checked the permitted null paths.
func bulkAssignment(raw json.RawMessage, out any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 1 {
		return fail("validation_error", "Supply exactly one assignment field.", 400)
	}
	if err := domain.DecodeStrict(bytes.NewReader(raw), out); err != nil || domain.CheckConfigFields(raw, out) != nil {
		return fail("validation_error", "Bulk parameters are invalid.", 400)
	}
	return nil
}

func recomputeBulkCounts(op *domain.BulkOperation) {
	var c domain.BulkCounts
	c.Total = len(op.Items)
	for _, it := range op.Items {
		switch it.Status {
		case "succeeded":
			c.Succeeded++
		case "failed":
			c.Failed++
		case "skipped":
			c.Skipped++
		default:
			c.Pending++
		}
	}
	op.Counts = c
	if c.Pending == 0 {
		switch {
		case c.Failed == 0:
			op.Status = "succeeded"
		case c.Succeeded == 0 && c.Skipped == 0:
			op.Status = "failed"
		default:
			op.Status = "partial"
		}
	}
}

func (w *Workspace) startBulkProfileOp(c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	var in domain.BulkInput
	if err := strict(c.Input, &in); err != nil {
		return domain.CommandData{}, err
	}

	w.lifecycleMu.Lock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		w.lifecycleMu.Unlock()
		var wsErr *Error
		if errors.As(e, &wsErr) && wsErr.Code == "idempotency_conflict" {
			return domain.CommandData{}, fail("request_conflict", "Use a new request ID for a different bulk operation.", 409)
		}
		return domain.CommandData{}, e
	} else if retry != nil {
		d, err := w.taskRequestResult(*retry)
		w.lifecycleMu.Unlock()
		return d, err
	}

	if (in.Action == "start" || in.Action == "stop") && principal.Kind != "human" {
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, fail("human_required", "Bulk session start and stop require a person because agent sessions require per-session leases.", 403)
	}

	plan, err := w.validateBulkPlan(in)
	if err != nil {
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, err
	}
	if plan.input.Action == "cookieImport" {
		rawBytes, readErr := w.readStagedUploadBytes(plan.cookieFileID)
		if readErr != nil {
			w.lifecycleMu.Unlock()
			return domain.CommandData{}, readErr
		}
		if _, _, fatalErr := parseCookiesPayload(plan.cookieFormat, rawBytes); fatalErr != nil {
			w.lifecycleMu.Unlock()
			return domain.CommandData{}, fatalErr
		}
		plan.cookieBytes = rawBytes
	}

	ts := now()
	items := make([]domain.ItemOutcome, len(in.ProfileIDs))
	for i, pid := range in.ProfileIDs {
		items[i] = domain.ItemOutcome{
			Index:  i,
			Key:    pid,
			Status: "pending",
		}
	}
	op := domain.BulkOperation{
		ID:          newID(),
		Action:      in.Action,
		ProfileIDs:  in.ProfileIDs,
		Params:      in.Params,
		Assignments: plan.assignments,
		Status:      "running",
		Counts: domain.BulkCounts{
			Total:   len(items),
			Pending: len(items),
		},
		Items:       items,
		PrincipalID: principal.ID,
		CreatedAt:   ts,
		UpdatedAt:   ts,
	}

	err = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("bulk", op.ID, op, nil); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{BulkID: op.ID})
	})
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}
	w.publishBulk(op)

	w.mu.Lock()
	if !w.closing {
		bwCtx, cancel := context.WithCancel(w.callContext)
		bw := &bulkWorker{
			credentialID: principal.CredentialID,
			cancel:       cancel,
			done:         make(chan struct{}),
		}
		w.bulkWorkers[op.ID] = bw
		w.calls.Add(1)
		go func() {
			defer func() {
				cancel()
				w.mu.Lock()
				delete(w.bulkWorkers, op.ID)
				w.mu.Unlock()
				close(bw.done)
				w.calls.Done()
			}()
			w.runBulkOperation(bwCtx, bw, op.ID, plan, principal)
		}()
	}
	w.mu.Unlock()

	pub := publicBulkOperation(op)
	return domain.CommandData{Bulk: &pub, OperationID: op.ID}, nil
}

func (w *Workspace) runBulkOperation(ctx context.Context, bw *bulkWorker, opID string, plan validatedBulkPlan, principal domain.Principal) {
	if plan.cookieFileID != "" {
		defer func() {
			_ = uploads.Consume(filepath.Join(w.dataDir, "uploads"), plan.cookieFileID)
		}()
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var saveMu sync.Mutex

	for i, profileID := range plan.input.ProfileIDs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(idx int, pid string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			outcome := w.executeBulkItem(ctx, idx, pid, plan, opID, principal)

			saveMu.Lock()
			defer saveMu.Unlock()
			w.lifecycleMu.Lock()
			cur, err := get[domain.BulkOperation](w.store, "bulk", opID, "Bulk operation not found.")
			if err == nil && idx < len(cur.Items) && cur.Status == "running" {
				cur.Items[idx] = outcome
				cur.UpdatedAt = now()
				recomputeBulkCounts(&cur)
				if saveErr := w.store.Set("bulk", opID, cur, nil); saveErr != nil {
					log.Printf("bulk save item %s[%d]: %s", opID, idx, domain.RedactText(saveErr.Error()))
				} else {
					w.publishBulk(cur)
				}
			}
			w.lifecycleMu.Unlock()
		}(i, profileID)
	}
	wg.Wait()

	if ctx.Err() != nil {
		w.lifecycleMu.Lock()
		cur, err := get[domain.BulkOperation](w.store, "bulk", opID, "Bulk operation not found.")
		if err == nil && cur.Status == "running" {
			codeVal, msgVal := "workspace_restarted", "Workspace closed before this item finished."
			if bw != nil && bw.revoked.Load() {
				codeVal, msgVal = "credential_revoked", "Agent credential was revoked before this item finished."
			}
			for i := range cur.Items {
				if cur.Items[i].Status == "pending" || cur.Items[i].Status == "" {
					if saved, ok := w.loadBulkItemReceipt(opID, cur.Items[i].Key); ok {
						cur.Items[i] = saved
						continue
					}
					cur.Items[i].Status = "failed"
					cur.Items[i].Code = codeVal
					cur.Items[i].Message = msgVal
				}
			}
			recomputeBulkCounts(&cur)
			if bw != nil && !bw.revoked.Load() && cur.Counts.Failed > 0 {
				cur.Status = "interrupted"
			}
			cur.UpdatedAt = now()
			if saveErr := w.store.Set("bulk", opID, cur, nil); saveErr != nil {
				log.Printf("bulk save cancel finalize %s: %s", opID, domain.RedactText(saveErr.Error()))
			} else {
				w.publishBulk(cur)
			}
		}
		w.lifecycleMu.Unlock()
	}
}

func (w *Workspace) loadBulkItemReceipt(opID, profileID string) (domain.ItemOutcome, bool) {
	_, raw, found, err := w.store.Request("bulkitem:" + opID + ":" + profileID)
	if err != nil || !found || len(raw) == 0 {
		return domain.ItemOutcome{}, false
	}
	var out domain.ItemOutcome
	if json.Unmarshal(raw, &out) != nil || out.Status == "" || out.Status == "pending" {
		return domain.ItemOutcome{}, false
	}
	return out, true
}

func (w *Workspace) executeBulkItem(ctx context.Context, idx int, profileID string, plan validatedBulkPlan, opID string, principal domain.Principal) domain.ItemOutcome {
	out := domain.ItemOutcome{Index: idx, Key: profileID, ID: profileID, Status: "succeeded"}
	itemReqKey := "bulkitem:" + opID + ":" + profileID
	if saved, ok := w.loadBulkItemReceipt(opID, profileID); ok {
		return saved
	}
	if err := ctx.Err(); err != nil {
		return domain.ItemOutcome{
			Index:   idx,
			Key:     profileID,
			Status:  "failed",
			Code:    "credential_revoked",
			Message: "Bulk operation stopped before this item executed.",
		}
	}

	saveReceipt := func(tx *store.Tx) error { return tx.SaveRequest(itemReqKey, opID, out) }
	var itemErr error
	switch plan.input.Action {
	case "addTags", "removeTags":
		w.lifecycleMu.Lock()
		if err := w.inactive(profileID); err != nil {
			itemErr = err
		} else if p, err := w.profile(profileID); err != nil {
			itemErr = err
		} else if p.Purging {
			itemErr = fail("profile_purging", "Profile is being permanently deleted.", 409)
		} else if p.TrashedAt != nil {
			itemErr = fail("profile_trashed", "Restore this trashed profile before editing it.", 409)
		} else {
			tagSet := make(map[string]bool, len(p.Tags))
			for _, t := range p.Tags {
				tagSet[t] = true
			}
			var nextTags []string
			if plan.input.Action == "addTags" {
				nextTags = append([]string{}, p.Tags...)
				for _, t := range plan.tags {
					if !tagSet[t] {
						nextTags = append(nextTags, t)
						tagSet[t] = true
					}
				}
			} else {
				removeSet := make(map[string]bool, len(plan.tags))
				for _, t := range plan.tags {
					removeSet[t] = true
				}
				for _, t := range p.Tags {
					if !removeSet[t] {
						nextTags = append(nextTags, t)
					}
				}
			}
			if clean, err := normalizeTags(nextTags); err != nil {
				itemErr = err
			} else {
				p.Tags = clean
				p.UpdatedAt = now()
				itemErr = w.store.Transaction(func(tx *store.Tx) error {
					if e := tx.Set("profile", p.ID, p, nil); e != nil {
						return e
					}
					return saveReceipt(tx)
				})
			}
		}
		w.lifecycleMu.Unlock()
		if itemErr == nil {
			return out
		}
	case "setGroup", "assignProxies":
		var input domain.ProfileInput
		field := "groupId"
		value := plan.groupID
		if plan.input.Action == "assignProxies" {
			field = "proxyId"
			value = nil
			if id := plan.assignments[profileID]; id != "" {
				value = &id
			}
			input.ProxyID = value
		} else {
			input.GroupID = value
		}
		// Include explicit nulls when clearing an assignment.
		rawPatch, _ := json.Marshal(map[string]*string{field: value})
		_, itemErr = w.updateProfile(profileID, input, rawPatch, principal, nil, saveReceipt)
		if itemErr == nil {
			return out
		}
	case "start":
		display := plan.startOpts.Display
		if display == "" {
			display = domain.DisplayWindow
			if principal.Kind == "agent" {
				display = domain.DisplayHeadless
			}
		}
		mode := plan.startOpts.InputMode
		if mode == "" {
			mode = "rules"
		}
		var d domain.CommandData
		d, itemErr = w.startScoped(ctx, profileID, principal, display, mode, plan.startOpts.AllowedOrigins, "", sessionStartOptions{Dialogs: plan.startOpts.Dialogs, OpenStartURL: true})
		if itemErr == nil && d.Session != nil {
			out.ID = d.Session.ID
		}
	case "stop":
		sessions, sErr := w.sessions()
		if sErr != nil {
			itemErr = sErr
		} else {
			found := false
			for _, s := range sessions {
				if s.ProfileID == profileID && reserved(s) {
					found = true
					var sess *domain.Session
					sess, itemErr = w.stopAuthorized(ctx, s.ID, &principal, nil, nil)
					if itemErr == nil && sess != nil {
						out.ID = sess.ID
					}
					break
				}
			}
			if !found {
				out.Status = "skipped"
				return out
			}
		}
	case "trash":
		_, itemErr = w.trashProfileWithReceipt(ctx, profileID, saveReceipt)
		if itemErr == nil {
			return out
		}
	case "cookieExport":
		res, e := w.exportCookies(ctx, profileID, plan.cookieFormat, principal)
		itemErr = e
		if itemErr == nil && res != nil && res.Artifact != nil {
			out.ID = res.Artifact.ID
		}
	case "cookieImport":
		res, e := w.importCookiesFromBytes(ctx, profileID, plan.cookieFormat, plan.cookieMode, plan.cookieBytes, principal, nil)
		itemErr = e
		if itemErr == nil && res != nil {
			if res.BackupArtifactID != "" {
				out.ID = res.BackupArtifactID
			}
			if res.Failed > 0 {
				out.Status = "failed"
				out.Code = "cookie_rejected"
				out.Message = fmt.Sprintf("%d cookie(s) failed (%d applied).", res.Failed, res.Applied)
				return out
			}
		}
	}

	if itemErr != nil {
		we := asError(itemErr)
		out.Status = "failed"
		out.Code = we.Code
		out.Message = we.Message
		return out
	}
	if out.ID == "" {
		out.ID = profileID
	}
	if err := w.store.Transaction(saveReceipt); err != nil {
		log.Printf("bulk %s[%d]: could not save a separate receipt", opID, idx)
	}
	return out
}

func (w *Workspace) recoverInterruptedBulkOps() error {
	var ops []domain.BulkOperation
	if err := w.store.List("bulk", &ops); err != nil {
		return err
	}
	for _, op := range ops {
		if op.Status != "running" && op.Status != "pending" {
			continue
		}
		interrupted := false
		for i := range op.Items {
			if op.Items[i].Status == "pending" || op.Items[i].Status == "" {
				if saved, ok := w.loadBulkItemReceipt(op.ID, op.Items[i].Key); ok {
					op.Items[i] = saved
					continue
				}
				interrupted = true
				op.Items[i].Status = "failed"
				op.Items[i].Code = "workspace_restarted"
				op.Items[i].Message = "Workspace restarted before this item finished."
			}
		}
		recomputeBulkCounts(&op)
		if interrupted {
			op.Status = "interrupted"
		}
		op.UpdatedAt = now()
		if err := w.store.Set("bulk", op.ID, op, nil); err != nil {
			return err
		}
	}
	return nil
}
