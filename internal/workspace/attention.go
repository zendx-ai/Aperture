package workspace

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func attentionRevision(value any) int { return domain.AttentionEvidenceRevision(value) }

func (w *Workspace) attentionItems(viewer domain.Principal) ([]domain.AttentionItem, error) {
	sources, err := w.store.AttentionSources()
	if err != nil {
		return nil, err
	}
	items := []domain.AttentionItem{}
	sessions := sources.Sessions
	waitingBySession := map[string]domain.RunSummary{}
	for _, r := range sources.Runs {
		if r.Status != domain.RunUncertain && r.SessionID != "" {
			waitingBySession[r.SessionID] = r
		}
	}
	for _, s := range sessions {
		if s.Control != "attention" || !reserved(s) {
			continue
		}
		reason := "Review the session before continuing."
		if s.AttentionReason != nil {
			reason = domain.RedactText(*s.AttentionReason)
		}
		item := domain.AttentionItem{ID: "session:" + s.ID, Kind: "session", Title: "Session needs attention", Reason: reason, CreatedAt: s.StartedAt, SessionID: s.ID, Revision: s.Generation, Actions: []string{}}
		if _, runOwned := waitingBySession[s.ID]; runOwned {
			continue
		}
		if s.AttentionStartedAt != "" {
			item.CreatedAt = s.AttentionStartedAt
		}
		if viewer.Kind == "human" && s.Dialog != nil {
			item.Actions = []string{"session.dialog"}
		} else if viewer.Kind == "human" && s.CleanupPending {
			item.Actions = []string{"session.stop"}
		} else if viewer.Kind == "human" && s.Status == "running" && s.Dialog == nil {
			if s.AgentResumeAvailable && s.External == nil {
				item.Actions = []string{"session.resume.agent", "session.takeover"}
			} else {
				item.Actions = []string{"session.resume"}
			}
		}
		items = append(items, item)
	}
	proposals := sources.Proposals
	operations := sources.Operations
	resolved := map[string]map[int]bool{}
	for _, record := range sources.Reconciliations {
		if resolved[record.ItemID] == nil {
			resolved[record.ItemID] = map[int]bool{}
		}
		resolved[record.ItemID][record.Revision] = true
	}
	operations = slices.DeleteFunc(operations, func(op domain.Operation) bool { return resolved["operation:"+op.ID][attentionRevision(op)] })
	byOperation := map[string]domain.Operation{}
	for _, op := range operations {
		byOperation[op.ID] = op
	}
	paired := map[string]bool{}
	for _, proposal := range proposals {
		if proposal.Status != "pending" && proposal.Status != "uncertain" {
			continue
		}
		item := domain.AttentionItem{ID: "proposal:" + proposal.ID, Kind: "proposal", Title: domain.RedactText(proposal.Title), Reason: "Review the proposed action.", CreatedAt: proposal.CreatedAt, SessionID: proposal.SessionID, ProposalID: proposal.ID, Revision: attentionRevision(proposal), Actions: []string{}}
		if proposal.Status == "pending" {
			if viewer.Kind == "human" {
				item.Actions = []string{"proposal.review"}
			}
		} else {
			item.Kind = "outcome"
			item.Reason = "The effect has not been verified."
			if op, ok := byOperation[proposal.ID]; ok && op.Status == "uncertain" {
				item.OperationID = op.ID
				item.Revision = attentionRevision([]any{proposal, op})
				paired[op.ID] = true
			}
			if viewer.Kind == "human" {
				item.Actions = append(item.Actions, "outcome.reconcile")
			}
			if viewer.Kind == "human" {
				for _, s := range sessions {
					if s.ProfileID == proposal.ProfileID && s.Status == "running" && !s.CleanupPending && s.External == nil {
						item.Actions = append(item.Actions, "proposal.verify")
						break
					}
				}
			}
		}
		items = append(items, item)
	}
	evaluations := map[string][]domain.Operation{}
	for _, op := range operations {
		if op.Status != "uncertain" || paired[op.ID] {
			continue
		}
		if op.Type == "session.evaluate" && op.SessionID != nil {
			evaluations[*op.SessionID] = append(evaluations[*op.SessionID], op)
			continue
		}
		item := domain.AttentionItem{ID: "operation:" + op.ID, Kind: "outcome", Title: domain.RedactText(op.Summary), Reason: "The effect has not been verified.", CreatedAt: op.CreatedAt, OperationID: op.ID, Revision: attentionRevision(op), Actions: []string{}}
		if op.SessionID != nil {
			item.SessionID = *op.SessionID
		}
		if viewer.Kind == "human" {
			item.Actions = []string{"outcome.reconcile"}
		}
		items = append(items, item)
	}
	for sessionID, ops := range evaluations {
		slices.SortFunc(ops, func(a, b domain.Operation) int {
			if order := strings.Compare(b.CreatedAt, a.CreatedAt); order != 0 {
				return order
			}
			return strings.Compare(b.ID, a.ID)
		})
		members := make([]domain.EvaluationMember, len(ops))
		for i, op := range ops {
			members[i] = domain.EvaluationMember{ID: op.ID, ExpectedRevision: attentionRevision(op)}
		}
		item := domain.AttentionItem{ID: "evaluations:" + sessionID, Kind: "evaluations", SessionID: sessionID, Title: "Uncertain evaluations", Reason: "Inspect the effects of these evaluations before reconciling.", CreatedAt: ops[0].CreatedAt, Revision: attentionRevision(members), Count: len(members), Members: members, Actions: []string{}}
		if viewer.Kind == "human" {
			item.Actions = []string{"outcome.reconcile"}
		}
		items = append(items, item)
	}
	runs := sources.Runs
	for _, r := range runs {
		if r.Status != domain.RunWaitingHuman && r.Status != domain.RunUncertain && !(r.Status == domain.RunPaused && r.Attention != nil && r.Attention.ResolvedAt == "") {
			continue
		}
		item := domain.AttentionItem{ID: "run:" + r.ID, Kind: "run", Title: domain.RedactText(r.Name), Reason: "Resume the Run with a recovery note.", CreatedAt: r.CreatedAt, RunID: r.ID, SessionID: r.SessionID, Revision: attentionRevision(r), Actions: []string{}}
		item.RunEpoch = r.Epoch
		if r.Attention != nil {
			item.AttentionID = r.Attention.ID
		}
		if r.Status == domain.RunUncertain {
			item.Kind = "outcome"
			item.Reason = "The Run ended with an uncertain outcome."
			if viewer.Kind == "human" {
				item.Actions = []string{"outcome.reconcile"}
			}
		} else {
			if r.Attention != nil {
				item.Reason = domain.RedactText(r.Attention.Message)
				item.CreatedAt = r.Attention.CreatedAt
			}
			if viewer.Kind == "human" {
				item.Actions = []string{"run.resume", "session.takeover"}
			}
		}
		items = append(items, item)
	}
	return slices.DeleteFunc(items, func(item domain.AttentionItem) bool { return resolved[item.ID][item.Revision] }), nil
}

func (w *Workspace) reconciliations() ([]domain.Reconciliation, error) {
	records := []domain.Reconciliation{}
	if err := w.store.Reconciliations(&records); err != nil {
		return nil, err
	}
	slices.SortFunc(records, func(a, b domain.Reconciliation) int { return strings.Compare(b.At, a.At) })
	return records, nil
}

func uncertainItem(items []domain.AttentionItem, kind, id string) *domain.AttentionItem {
	for _, item := range items {
		if item.Kind == "evaluations" && kind == "operation" {
			for _, member := range item.Members {
				if member.ID == id {
					return &domain.AttentionItem{ID: "operation:" + id, Kind: "outcome", SessionID: item.SessionID, OperationID: id, Revision: member.ExpectedRevision}
				}
			}
		}
		if item.Kind == "outcome" && (kind == "operation" && item.OperationID == id || kind == "proposal" && item.ProposalID == id || kind == "run" && item.RunID == id) {
			return &item
		}
	}
	return nil
}

func (w *Workspace) reconcileOutcome(c domain.Command, p domain.Principal) (*domain.Reconciliation, error) {
	if err := human(p); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(c.Reason)
	if reason == "" || textLength(reason) > 2000 {
		return nil, fail("validation_error", "Provide a reconciliation reason of 1 to 2000 characters.", 400)
	}
	items, err := w.attentionItems(p)
	if err != nil {
		return nil, err
	}
	lockSession := c.SessionID
	if item := uncertainItem(items, c.Kind, c.ID); item != nil {
		lockSession = item.SessionID
	}
	if lockSession != "" {
		m := w.lock(lockSession)
		m.Lock()
		defer m.Unlock()
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	key := "reconcile:" + hash([]byte(p.Kind+"\x00"+p.ID+"\x00"+p.CredentialID)) + ":" + c.RequestID
	fingerprint := hash(canonicalJSON(c))
	oldHash, saved, found, err := w.store.Request(key)
	if err != nil {
		return nil, err
	}
	if found {
		if oldHash != fingerprint {
			return nil, fail("request_conflict", "Reuse the request ID only with the identical reconciliation.", 409)
		}
		var record domain.Reconciliation
		if err := json.Unmarshal(saved, &record); err != nil {
			return nil, err
		}
		return &record, nil
	}
	if c.Kind == "evaluations" {
		return w.reconcileEvaluations(c, p, key, fingerprint)
	}
	items, err = w.attentionItems(p)
	if err != nil {
		return nil, err
	}
	item := uncertainItem(items, c.Kind, c.ID)
	if item == nil {
		return nil, fail("outcome_not_uncertain", "Choose an unresolved uncertain outcome from Attention.", 409)
	}
	if item.Revision != *c.ExpectedRevision {
		return nil, fail("revision_conflict", "The evidence changed. Refresh Attention before reconciling.", 409)
	}
	record := domain.Reconciliation{ID: newID(), TargetID: c.ID, ItemID: item.ID, Kind: c.Kind, Outcome: c.Outcome, Reason: domain.RedactText(reason), Revision: item.Revision, Actor: p.ID, At: now()}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("reconciliation", record.ID, record, nil); err != nil {
			return err
		}
		return tx.SaveRequest(key, fingerprint, record)
	}); err != nil {
		return nil, err
	}
	return &record, nil
}

func (w *Workspace) listAttention(c domain.Command, viewer domain.Principal) (*domain.AttentionPage, error) {
	limit := 100
	if c.Limit != nil {
		limit = *c.Limit
	}
	if limit < 1 || limit > 500 {
		return nil, fail("validation_error", "limit must be 1 to 500.", 400)
	}
	cursor, err := decodeResourceCursor(c.Cursor, "attention-list", viewer.Kind+":"+viewer.ID)
	if err != nil {
		return nil, err
	}
	items, err := w.attentionItems(viewer)
	if err != nil {
		return nil, err
	}
	page := keysetPage(items, limit, cursor, func(item domain.AttentionItem) (string, string) { return item.CreatedAt, item.ID })
	return &domain.AttentionPage{Items: page.Items, Total: page.Total, NextCursor: page.NextCursor}, nil
}

// AttentionIDs reads saved attention without querying engines or live browser pages.
func (w *Workspace) AttentionIDs(ctx context.Context) ([]string, error) {
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items, err := w.attentionItems(domain.Principal{})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.Kind != "evaluations" {
			ids = append(ids, item.ID)
		}
	}
	return ids, nil
}

func (w *Workspace) reconcileEvaluations(c domain.Command, p domain.Principal, key, fingerprint string) (*domain.Reconciliation, error) {
	result := domain.Reconciliation{ID: newID(), Kind: "evaluations", Outcome: c.Outcome, Reason: domain.RedactText(strings.TrimSpace(c.Reason)), Actor: p.ID, At: now(), Records: []domain.Reconciliation{}}
	err := w.store.Transaction(func(tx *store.Tx) error {
		for _, member := range c.Members {
			var op domain.Operation
			found, err := tx.Operation(member.ID, &op)
			if err != nil {
				return err
			}
			if !found || op.Type != "session.evaluate" || op.Status != "uncertain" || op.SessionID == nil || *op.SessionID != c.SessionID || attentionRevision(op) != member.ExpectedRevision {
				return fail("revision_conflict", "The evaluation evidence changed. Refresh Attention before reconciling.", 409)
			}
			resolved, err := tx.OperationReconciled(op.ID, member.ExpectedRevision)
			if err != nil {
				return err
			}
			if resolved {
				return fail("revision_conflict", "An evaluation was already reconciled. Refresh Attention.", 409)
			}
			record := domain.Reconciliation{ID: newID(), TargetID: op.ID, ItemID: "operation:" + op.ID, Kind: "operation", Outcome: c.Outcome, Reason: result.Reason, Revision: member.ExpectedRevision, Actor: p.ID, At: result.At}
			if err := tx.Set("reconciliation", record.ID, record, nil); err != nil {
				return err
			}
			result.Records = append(result.Records, record)
		}
		return tx.SaveRequest(key, fingerprint, result)
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
