package workspace

import (
	"context"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type proposalPayload struct {
	Action       domain.BrowserAction `json:"action"`
	Verification domain.Verification  `json:"verification"`
	Target       proposalTarget       `json:"target"`
}
type proposalTarget struct {
	PageID      string `json:"pageId"`
	Revision    int    `json:"revision"`
	URL         string `json:"url"`
	DraftDigest string `json:"draftDigest"`
}

func proposalLocators(a domain.BrowserAction) []domain.Locator {
	switch a.Type {
	case "click", "fill", "type", "upload", "select", "hover":
		return []domain.Locator{{Ref: a.Ref, Selector: a.Selector, Frames: a.Frames, Shadow: a.Shadow}}
	}
	return nil
}

func validateVerification(v *domain.Verification) error {
	if v == nil {
		return fail("invalid_verification", "Verification settings are invalid.", 400)
	}
	if v.Ref != "" || v.Selector != "" {
		if err := (domain.Locator{Ref: v.Ref, Selector: v.Selector, Frames: v.Frames, Shadow: v.Shadow}).Validate(); err != nil {
			return fail("invalid_verification", "verification: "+err.Error(), 400)
		}
	}
	if !validSelector(v.Selector) || domain.UTF16Len(v.Text) > 4000 || domain.UTF16Len(v.URLIncludes) > 4000 {
		return fail("invalid_verification", "Verification settings are invalid.", 400)
	}
	if v.TimeoutMS != nil && (*v.TimeoutMS < 0 || *v.TimeoutMS > 30000) {
		return fail("invalid_verification", "Verification settings are invalid.", 400)
	}
	return nil
}
func publicAction(a domain.BrowserAction) domain.BrowserAction {
	if a.Type == "fill" || a.Type == "type" {
		a.Text = "[redacted]"
	}
	return a
}
func (w *Workspace) propose(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	if err := validateAction(c.Action); err != nil {
		return data, err
	}
	if err := validateVerification(c.Verification); err != nil {
		return data, err
	}
	title := strings.TrimSpace(c.Title)
	if title == "" || domain.UTF16Len(title) > 200 {
		return data, fail("invalid_title", "Provide a short proposal title.", 400)
	}
	canonical := canonicalJSON(map[string]any{
		"type":         c.Type,
		"sessionId":    c.SessionID,
		"principalId":  p.ID,
		"credentialId": p.CredentialID,
		"title":        title,
		"action":       c.Action,
		"verification": c.Verification,
	})
	h := "v2:" + hash(canonical)
	if c.RequestID != "" {
		old, err := w.previousRequest(c.RequestID, h)
		if err != nil {
			return data, err
		}
		if old != nil && old.PrunedAt != "" {
			problem := fail("replay_expired", "The proposal receipt expired under workspace retention. Inspect state before retrying.", 409)
			problem.OperationID = old.ProposalID
			return data, problem
		}
		if old != nil && old.ProposalID != "" {
			data.Proposal, err = w.proposalPointer(old.ProposalID)
			return data, err
		}
	}
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return data, err
	}
	observation, err := w.runtime.PageInfo(ctx, c.SessionID, "")
	if err != nil {
		return data, asError(err)
	}
	digest, err := w.runtime.DraftDigest(ctx, c.SessionID, proposalLocators(*c.Action)...)
	if err != nil {
		return data, asError(err)
	}
	if err = w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
		return data, err
	}
	session, _ := w.session(c.SessionID)
	at := now()
	proposal := domain.Proposal{ID: newID(), SessionID: session.ID, ProfileID: session.ProfileID, Title: title, Destination: observation.URL, Action: publicAction(*c.Action), Verification: *c.Verification, Status: "pending", CreatedAt: at, UpdatedAt: at}
	payload := proposalPayload{Action: *c.Action, Verification: *c.Verification, Target: proposalTarget{PageID: observation.ID, Revision: observation.Revision, URL: observation.URL, DraftDigest: digest}}
	sealed, err := w.seal(payload)
	if err != nil {
		return data, err
	}
	operation := w.operation(proposal.ID, session, p, "proposal.submit", title, "waiting")
	err = w.withUploadReferences(func() error {
		return w.store.Transaction(func(tx *store.Tx) error {
			if err := tx.Set("proposal", proposal.ID, proposal, &sealed); err != nil {
				return err
			}
			if err := tx.Set("operation", proposal.ID, operation, nil); err != nil {
				return err
			}
			if c.RequestID != "" {
				return tx.SaveRequest(c.RequestID, h, requestRecord{SessionID: session.ID, ProposalID: proposal.ID})
			}
			return nil
		})
	})
	if err != nil {
		if c.RequestID != "" {
			if prior, lookupErr := w.previousRequest(c.RequestID, h); lookupErr == nil && prior != nil && prior.ProposalID != "" {
				data.Proposal, err = w.proposalPointer(prior.ProposalID)
				return data, err
			}
		}
		return data, err
	}
	if p.Kind == "agent" {
		profile, _ := w.profile(session.ProfileID)
		if profile.AllowUnattendedWrites {
			data.Proposal, err = w.dispatchProposal(ctx, proposal.ID, p, c.Lease)
			return data, err
		}
	}
	data.Proposal = &proposal
	return data, nil
}
func (w *Workspace) proposalPointer(id string) (*domain.Proposal, error) {
	p, e := w.proposal(id)
	if e != nil {
		return nil, e
	}
	return &p, nil
}
func (w *Workspace) verifyResult(ctx context.Context, sessionID string, v domain.Verification) (domain.VerificationResult, error) {
	if v.Ref == "" && v.Selector == "" && v.Text == "" && v.URLIncludes == "" {
		return domain.VerificationResult{Confirmed: false, Evidence: "No observable postcondition was supplied. Inspect before retrying."}, nil
	}
	result, err := w.runtime.Verify(ctx, sessionID, v)
	if scopeErr := w.attentionForScopeError(sessionID, err); scopeErr != nil {
		return result, scopeErr
	}
	return result, err
}

// transitionProposal keeps a proposal and its receipt in one durable state.
// The private proposal payload is preserved by Tx.Set with a nil secret.
func (w *Workspace) transitionProposal(proposal domain.Proposal, operationStatus, detail string, complete bool) error {
	var operation domain.Operation
	ok, err := w.store.Get("operation", proposal.ID, &operation)
	if err != nil {
		return err
	}
	if !ok {
		return fail("operation_missing", "The proposal receipt is unavailable.", 500)
	}
	operation.Status = operationStatus
	if complete {
		operation.Detail = &detail
		operation.CompletedAt = new(now())
	} else {
		operation.Detail = nil
		operation.CompletedAt = nil
	}
	return w.withUploadReferences(func() error {
		return w.store.Transaction(func(tx *store.Tx) error {
			if err := tx.Set("proposal", proposal.ID, proposal, nil); err != nil {
				return err
			}
			return tx.Set("operation", operation.ID, operation, nil)
		})
	})
}

func (w *Workspace) dispatchProposal(ctx context.Context, id string, p domain.Principal, lease *domain.Lease) (*domain.Proposal, error) {
	proposal, err := w.proposal(id)
	if err != nil {
		return nil, err
	}
	m := w.lock(proposal.SessionID)
	m.Lock()
	defer m.Unlock()
	proposal, err = w.proposal(id)
	if err != nil {
		return nil, err
	}
	if proposal.Status != "pending" {
		return &proposal, nil
	}
	generation, err := w.grant(proposal.SessionID, p, lease)
	if err != nil {
		return nil, err
	}
	secret, err := w.store.Secret("proposal", id)
	if err != nil {
		return nil, err
	}
	if secret == "" {
		return nil, fail("proposal_corrupt", "Proposal payload is unavailable.", 500)
	}
	var payload proposalPayload
	if err = w.unseal(secret, &payload); err != nil {
		return nil, fail("proposal_corrupt", "Proposal payload is unavailable.", 500)
	}
	proposal.Status = "executing"
	proposal.UpdatedAt = now()
	if err := w.transitionProposal(proposal, "running", "", false); err != nil {
		return nil, err
	}
	dispatched := false
	failure := func(cause error) (*domain.Proposal, error) {
		current, err := w.proposal(id)
		if err != nil {
			return nil, err
		}
		operationStatus := "failed"
		if dispatched {
			current.Status = "uncertain"
			current.Error = new("Dispatch began, but the final outcome could not be verified. Inspect before retrying.")
			operationStatus = "uncertain"
		} else {
			current.Status = "failed"
			current.Error = new(asError(cause).Message)
		}
		current.UpdatedAt = now()
		if err := w.transitionProposal(current, operationStatus, *current.Error, true); err != nil {
			return nil, err
		}
		if err := w.attentionForScopeError(proposal.SessionID, cause); err != nil {
			return nil, err
		}
		return &current, nil
	}
	if err = w.checkGeneration(proposal.SessionID, p, generation, lease); err != nil {
		return failure(err)
	}
	observation, err := w.runtime.PageInfo(ctx, proposal.SessionID, "")
	if err != nil {
		return failure(err)
	}
	if observation.ID != payload.Target.PageID || observation.Revision != payload.Target.Revision || observation.URL != payload.Target.URL {
		return failure(fail("stale_proposal", "The proposal page or document changed. Prepare a new proposal after inspection.", 409))
	}
	before := payload.Verification
	before.TimeoutMS = new(100)
	result, err := w.verifyResult(ctx, proposal.SessionID, before)
	if err != nil {
		return failure(err)
	}
	if result.Confirmed {
		return failure(fail("preexisting_confirmation", "The requested confirmation was already present before dispatch. Use a new, distinguishable receipt condition.", 409))
	}
	checkDraft := func(ctx context.Context, pageID string) error {
		if pageID != payload.Target.PageID {
			return fail("stale_proposal", "The page changed before confirmation.", 409)
		}
		digest, e := w.runtime.DraftDigest(ctx, proposal.SessionID, proposalLocators(payload.Action)...)
		if e != nil {
			return e
		}
		if digest != payload.Target.DraftDigest {
			return fail("draft_changed", "Draft inputs changed after preparation. Review the current content and prepare a new proposal.", 409)
		}
		return nil
	}
	if err = checkDraft(ctx, observation.ID); err != nil {
		return failure(err)
	}
	if err = w.checkGeneration(proposal.SessionID, p, generation, lease); err != nil {
		return failure(err)
	}
	policy, err := w.inputPolicy(proposal.SessionID)
	if err != nil {
		return failure(err)
	}
	inputCtx, cancel, err := w.beginInput(ctx, proposal.SessionID, p, generation, lease)
	if err != nil {
		return failure(err)
	}
	defer cancel()
	if payload.Action.Type == "click" {
		inputCtx = domain.WithClickCheck(inputCtx, checkDraft)
	}
	dispatched = true
	w.rememberDiagnosticCommand(domain.Command{SessionID: proposal.SessionID, Action: &payload.Action})
	err = w.runtime.Act(inputCtx, proposal.SessionID, payload.Action, policy)
	if err != nil {
		if preDispatchError(err, inputCtx.Err() != nil) {
			dispatched = false
		}
		return failure(err)
	}
	result, err = w.verifyResult(inputCtx, proposal.SessionID, payload.Verification)
	if err != nil {
		return failure(err)
	}
	if err = w.checkGeneration(proposal.SessionID, p, generation, lease); err != nil {
		return failure(err)
	}
	current, err := w.proposal(id)
	if err != nil {
		return nil, err
	}
	operationStatus := "uncertain"
	detail := "The requested postcondition was not observed. Inspect before retrying."
	if result.Confirmed {
		current.Status = "confirmed"
		operationStatus = "succeeded"
		detail = "The requested postcondition was observed."
	} else {
		current.Status = "uncertain"
	}
	evidence := domain.TruncateText(result.Evidence, 4000)
	current.Evidence = &evidence
	current.Error = nil
	current.UpdatedAt = now()
	if err := w.transitionProposal(current, operationStatus, detail, true); err != nil {
		return nil, err
	}
	w.touch(proposal.SessionID)
	return &current, nil
}
func (w *Workspace) rejectProposal(id string) (*domain.Proposal, error) {
	proposal, err := w.proposal(id)
	if err != nil {
		return nil, err
	}
	m := w.lock(proposal.SessionID)
	m.Lock()
	defer m.Unlock()
	proposal, err = w.proposal(id)
	if err != nil {
		return nil, err
	}
	if proposal.Status != "pending" && proposal.Status != "rejected" {
		return nil, fail("proposal_not_pending", "Only a pending proposal can be rejected.", 409)
	}
	proposal.Status = "rejected"
	proposal.UpdatedAt = now()
	if err := w.transitionProposal(proposal, "failed", "Proposal rejected before dispatch.", true); err != nil {
		return nil, err
	}
	return &proposal, nil
}
func (w *Workspace) verifyProposal(ctx context.Context, id string) (*domain.Proposal, error) {
	proposal, err := w.proposal(id)
	if err != nil {
		return nil, err
	}
	m := w.lock(proposal.SessionID)
	m.Lock()
	defer m.Unlock()
	proposal, err = w.proposal(id)
	if err != nil {
		return nil, err
	}
	if proposal.Status == "confirmed" {
		return &proposal, nil
	}
	if proposal.Status != "uncertain" {
		return nil, fail("proposal_not_uncertain", "Only an uncertain operation can be reconciled.", 409)
	}
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	sessionID := ""
	for _, s := range sessions {
		if s.ID == proposal.SessionID && s.Status == "running" {
			sessionID = s.ID
			break
		}
	}
	if sessionID == "" {
		for _, s := range sessions {
			if s.ProfileID == proposal.ProfileID && s.Status == "running" {
				sessionID = s.ID
				break
			}
		}
	}
	if sessionID == "" {
		return nil, fail("session_not_running", "Open this profile to inspect the operation outcome.", 409)
	}
	// The original queue serializes changes to the proposal. A replacement
	// has a different queue, which takeover and external attachment drain.
	if sessionID != proposal.SessionID {
		currentQueue := w.lock(sessionID)
		currentQueue.Lock()
		defer currentQueue.Unlock()
	}
	w.controlMu.Lock()
	actual, err := w.running(sessionID)
	if err == nil {
		err = w.rejectExternalSessionLocked(actual)
	}
	w.controlMu.Unlock()
	if err != nil {
		return nil, err
	}
	result, err := w.verifyResult(ctx, sessionID, proposal.Verification)
	if err != nil {
		return nil, asError(err)
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	current, err := w.running(sessionID)
	if err != nil {
		return nil, err
	}
	if err = w.rejectExternalSessionLocked(current); err != nil {
		return nil, err
	}
	if current.Generation != actual.Generation {
		return nil, fail("stale_lease", "Control changed while inspecting the operation outcome.", 409)
	}
	if result.Confirmed {
		proposal.Status = "confirmed"
		proposal.Error = nil
	}
	evidence := domain.TruncateText(result.Evidence, 4000)
	proposal.Evidence = &evidence
	proposal.UpdatedAt = now()
	if result.Confirmed {
		if err := w.transitionProposal(proposal, "succeeded", "The requested postcondition was observed during read-only reconciliation.", true); err != nil {
			return nil, err
		}
	} else if err := w.store.Set("proposal", id, proposal, nil); err != nil {
		return nil, err
	}
	return &proposal, nil
}
