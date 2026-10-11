package workspace

import (
	"context"
	"encoding/json"
	"slices"

	"aperture/internal/domain"
)

func (w *Workspace) Execute(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandResult, error) {
	var out domain.CommandResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	ctx, done, callErr := w.beginCall(ctx)
	if callErr != nil {
		return out, callErr
	}
	defer done()
	if (p.Kind != "human" && p.Kind != "agent") || p.ID == "" {
		return out, fail("validation_error", "Authenticated principal is required.", 400)
	}
	data, err := w.executeData(ctx, c, p)
	if err != nil {
		return out, err
	}
	out.State, err = w.state(ctx)
	if data.Session != nil && c.Type != "session.act" {
		for _, session := range out.State.Sessions {
			if session.ID == data.Session.ID {
				data.Session = new(session)
				break
			}
		}
	}
	out.Data = w.publicData(data)
	return out, err
}
func (w *Workspace) executeData(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	if err := domain.ValidateCommand(c); err != nil {
		return domain.CommandData{}, fail("validation_error", "Command settings are invalid: "+err.Error(), 400)
	}
	if isTaskCommand(c.Type) {
		return w.taskCommand(ctx, c, p)
	}
	var data domain.CommandData
	var err error
	switch c.Type {
	case "profile.create":
		var input domain.ProfileInput
		if err = strict(c.Input, &input); err == nil {
			data.Profile, err = w.createProfile(input, p)
		}
	case "profile.update":
		var input domain.ProfileInput
		if err = strict(c.Input, &input); err == nil {
			data.Profile, err = w.updateProfile(c.ProfileID, input, c.Input, p)
		}
	case "profile.keep":
		data.Profile, err = w.keepProfile(c, p)
	case "profile.duplicate":
		data.Profile, err = w.duplicateProfile(c.ProfileID, p)
	case "profile.delete":
		err = w.deleteProfile(c.ProfileID, false)
	case "session.start":
		data, err = w.startScoped(ctx, c.ProfileID, p, commandDisplay(c, p), c.InputMode, nil, "")
	case "session.quick":
		name, start := "Quick session", "about:blank"
		if c.URL != "" {
			start = c.URL
		}
		input := domain.ProfileInput{Name: &name, StartURL: &start}
		if c.Engine != "" {
			input.Engine = &c.Engine
		}
		var profile *domain.Profile
		profile, err = w.createProfileWithLifetime(input, p, true)
		if err == nil {
			data, err = w.startScoped(ctx, profile.ID, p, commandDisplay(c, p), c.InputMode, nil, "")
			if err != nil {
				_ = w.deleteProfile(profile.ID, true)
			}
		}
	case "session.stop":
		data.Session, err = w.stopAuthorized(ctx, c.SessionID, &p, c.Lease, nil)
	case "session.reopen":
		data, err = w.reopen(ctx, c, p)
	case "session.show":
		data.Session, err = w.show(ctx, c.SessionID, p)
	case "session.acquire":
		data.Lease, err = w.acquire(c.SessionID, c.Owner, p, c.InputMode)
		if err == nil {
			data.Session, err = w.sessionPointer(c.SessionID)
		}
	case "session.pacing":
		data.Session, err = w.setInputMode(ctx, c, p)
	case "session.takeover", "session.resume", "session.release", "session.attention":
		var changed bool
		data.Session, changed, err = w.changeControl(c, p)
		if h := w.authorityScheduling; err == nil && h != nil && h.control != nil {
			h.control(c)
		}
		// Every control change, release included, revokes a running Run's lease.
		if err == nil && changed {
			err = w.pauseRunForSession(c.SessionID)
		}
		if err == nil {
			m := w.lock(c.SessionID)
			m.Lock()
			m.Unlock()
			data.Session, err = w.sessionPointer(c.SessionID)
		}
	case "session.observe":
		_, err = w.running(c.SessionID)
		if err == nil {
			var o domain.Observation
			o, err = w.runtime.Observe(ctx, c.SessionID, c.PageID)
			if err != nil {
				err = asError(err)
			}
			if err == nil {
				data.Observation = &o
				w.touch(c.SessionID)
			}
		}
	case "session.act":
		data, err = w.actCommand(ctx, c, p)
	case "session.extract":
		var input domain.ExtractInput
		if err = strict(c.Input, &input); err == nil {
			data, err = w.extract(ctx, c.SessionID, input, p, c.Lease)
		}
	case "session.screenshot":
		var s domain.Session
		s, err = w.running(c.SessionID)
		if err == nil {
			var bytes []byte
			bytes, err = w.runtime.Screenshot(ctx, s.ID)
			if err != nil {
				err = asError(err)
			}
			if err == nil {
				data.Artifact, err = w.saveArtifact("screenshot.png", "screenshot", new(s.ProfileID), "image/png", bytes)
			}
		}
	case "session.record":
		data, err = w.record(ctx, c, p)
	case "proposal.create":
		data, err = w.propose(ctx, c, p)
	case "proposal.approve":
		err = human(p)
		if err == nil {
			data.Proposal, err = w.dispatchProposal(ctx, c.ProposalID, p, nil)
		}
	case "proposal.reject":
		err = human(p)
		if err == nil {
			data.Proposal, err = w.rejectProposal(c.ProposalID)
		}
	case "proposal.verify":
		data.Proposal, err = w.verifyProposal(ctx, c.ProposalID)
	case "collection.records":
		data, err = w.readCollectionRecords(c)
	case "operation.list":
		data, err = w.listOperations(c)
	case "collection.export":
		data.Artifact, err = w.exportCollection(c.CollectionID, c.Format)
	case "collection.delete":
		w.collectionMu.Lock()
		_, err = w.collection(c.CollectionID)
		if err == nil {
			err = w.store.Remove("collection", c.CollectionID)
		}
		w.collectionMu.Unlock()
	case "checkpoint.create":
		data.Checkpoint, err = w.checkpoint(ctx, c.ProfileID)
	case "checkpoint.restore":
		data.Profile, err = w.restore(c.CheckpointID, c.Name, c.NameProvided || c.Name != "")
	case "settings.update":
		err = human(p)
		if err == nil {
			var input map[string]json.RawMessage
			err = strict(c.Input, &input)
			if err == nil {
				err = w.updateSettings(input)
			}
		}
	default:
		err = fail("unsupported_command", "This command is not implemented.", 400)
	}
	return data, err
}

func (w *Workspace) sessionPointer(id string) (*domain.Session, error) {
	s, e := w.session(id)
	if e != nil {
		return nil, e
	}
	return &s, nil
}
func (w *Workspace) updateSettings(input map[string]json.RawMessage) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	s, _ := w.settings()
	if raw, ok := input["expectedInputRules"]; ok {
		var expected []domain.InputRule
		if err := strict(raw, &expected); err != nil || expected == nil {
			return fail("validation_error", "Provide the website input rules used for this edit.", 400)
		}
		expected, err := domain.NormalizeInputRules(expected)
		if err != nil {
			return fail("validation_error", err.Error(), 400)
		}
		current, err := domain.NormalizeInputRules(s.InputRules)
		if err != nil {
			return fail("validation_error", err.Error(), 400)
		}
		if !slices.Equal(current, expected) {
			return fail("settings_conflict", "Website rules changed elsewhere; review and save again.", 409)
		}
	}
	for key, raw := range input {
		switch key {
		case "expectedInputRules":
			continue
		case "maxSessions":
			var n int
			if json.Unmarshal(raw, &n) != nil || n < 1 || n > 10 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.MaxSessions = n
		case "defaultEngine":
			var e domain.EngineKind
			if json.Unmarshal(raw, &e) != nil || !e.Valid() {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultEngine = e
		case "defaultInteraction":
			var v domain.InteractionMode
			if json.Unmarshal(raw, &v) != nil || (v != "instant" && v != "natural") {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultInteraction = v
		case "inputRules":
			var rules []domain.InputRule
			if err := strict(raw, &rules); err != nil || rules == nil {
				return fail("validation_error", "Provide a list of website input rules.", 400)
			}
			var err error
			s.InputRules, err = domain.NormalizeInputRules(rules)
			if err != nil {
				return fail("validation_error", err.Error(), 400)
			}
		case "idleTimeoutMinutes":
			var n int
			if json.Unmarshal(raw, &n) != nil || n < 0 || n > 1440 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.IdleTimeoutMinutes = n
		default:
			return fail("validation_error", "Workspace settings are invalid.", 400)
		}
	}
	return w.store.Set("settings", "default", s, nil)
}
