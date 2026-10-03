package workspace

import (
	"context"
	"encoding/json"
	"strings"

	"aperture/internal/domain"
)

func (w *Workspace) Execute(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandResult, error) {
	var out domain.CommandResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if w.closing {
		return out, fail("workspace_closed", "The workspace is not open.", 503)
	}
	if (p.Kind != "human" && p.Kind != "agent") || p.ID == "" {
		return out, fail("validation_error", "Authenticated principal is required.", 400)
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
	case "profile.duplicate":
		data.Profile, err = w.duplicateProfile(c.ProfileID, p)
	case "profile.delete":
		err = w.deleteProfile(c.ProfileID)
	case "session.start":
		data, err = w.start(ctx, c.ProfileID, p, c.Headless != nil && *c.Headless)
	case "session.quick":
		name, mode, start := "Quick session", "quick", "about:blank"
		if c.URL != "" {
			start = c.URL
		}
		input := domain.ProfileInput{Name: &name, Mode: &mode, StartURL: &start}
		if c.Engine != "" {
			input.Engine = &c.Engine
		}
		var profile *domain.Profile
		profile, err = w.createProfile(input, p)
		if err == nil {
			data, err = w.start(ctx, profile.ID, p, false)
			if err != nil {
				_ = w.deleteProfile(profile.ID)
			}
		}
	case "session.stop":
		var s domain.Session
		s, err = w.session(c.SessionID)
		if err == nil {
			err = w.stopGrant(s, p, c.Lease)
		}
		if err == nil {
			data.Session, err = w.stop(ctx, c.SessionID)
		}
	case "session.acquire":
		data.Lease, err = w.acquire(c.SessionID, c.Owner, p)
		if err == nil {
			data.Session, err = w.sessionPointer(c.SessionID)
		}
	case "session.takeover", "session.resume":
		err = human(p)
		if err == nil {
			_, err = w.running(c.SessionID)
		}
		if err == nil {
			data.Session, err = w.revoke(c.SessionID, "human", ptr(p.ID), "")
			if err == nil {
				w.lock(c.SessionID).Lock()
				w.lock(c.SessionID).Unlock()
				data.Session, err = w.sessionPointer(c.SessionID)
			}
		}
	case "session.release":
		var s domain.Session
		s, err = w.running(c.SessionID)
		if err == nil && p.Kind == "agent" && s.Owner != nil {
			_, err = w.grant(c.SessionID, p, c.Lease)
		}
		if err == nil {
			data.Session, err = w.revoke(c.SessionID, "agent", nil, "")
			if err == nil {
				w.lock(c.SessionID).Lock()
				w.lock(c.SessionID).Unlock()
				data.Session, err = w.sessionPointer(c.SessionID)
			}
		}
	case "session.attention":
		if strings.TrimSpace(c.Reason) == "" {
			err = fail("validation_error", "Attention reason is required.", 400)
		}
		if err == nil {
			_, err = w.running(c.SessionID)
		}
		if err == nil && p.Kind == "agent" {
			_, err = w.grant(c.SessionID, p, c.Lease)
		}
		if err == nil {
			reason := c.Reason
			if len(reason) > 500 {
				reason = reason[:500]
			}
			data.Session, err = w.revoke(c.SessionID, "attention", nil, reason)
			if err == nil {
				w.lock(c.SessionID).Lock()
				w.lock(c.SessionID).Unlock()
				data.Session, err = w.sessionPointer(c.SessionID)
			}
		}
	case "session.observe":
		_, err = w.running(c.SessionID)
		if err == nil {
			var o domain.Observation
			o, err = w.runtime.Observe(ctx, c.SessionID, c.PageID)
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
			data.Collection, err = w.extract(ctx, c.SessionID, input)
		}
	case "session.screenshot":
		var s domain.Session
		s, err = w.running(c.SessionID)
		if err == nil {
			var bytes []byte
			bytes, err = w.runtime.Screenshot(ctx, s.ID)
			if err == nil {
				data.Artifact, err = w.saveArtifact("screenshot.png", "screenshot", ptr(s.ProfileID), "image/png", bytes)
			}
		}
	case "session.record":
		err = human(p)
		if err == nil && c.Enabled == nil {
			err = fail("validation_error", "Recording state is required.", 400)
		}
		if err == nil {
			var s domain.Session
			s, err = w.running(c.SessionID)
			if err == nil {
				var generation int
				generation, err = w.grant(s.ID, p, nil)
				if err != nil {
					break
				}
				m := w.lock(s.ID)
				m.Lock()
				defer m.Unlock()
				err = w.checkGeneration(s.ID, p, generation, nil)
				if err != nil {
					break
				}
				var artifact *domain.RuntimeArtifact
				artifact, err = w.runtime.Record(ctx, s.ID, *c.Enabled)
				if err == nil {
					s.Recording = *c.Enabled
					_ = w.saveSession(s, nil)
					w.touch(s.ID)
				}
				if err == nil && artifact != nil {
					data.Artifact, err = w.runtimeArtifact(*artifact, s.ProfileID)
				} else if err == nil {
					data.Session, err = w.sessionPointer(s.ID)
				}
			}
		}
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
	case "collection.export":
		data.Artifact, err = w.exportCollection(c.CollectionID, c.Format)
	case "collection.delete":
		_, err = w.collection(c.CollectionID)
		if err == nil {
			err = w.store.Remove("collection", c.CollectionID)
		}
	case "checkpoint.create":
		data.Checkpoint, err = w.checkpoint(ctx, c.ProfileID)
	case "checkpoint.restore":
		data.Profile, err = w.restore(c.CheckpointID, c.Name)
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
	if err != nil {
		return out, err
	}
	out.Data = publicData(data)
	out.State, err = w.State(ctx)
	return out, err
}
func (w *Workspace) sessionPointer(id string) (*domain.Session, error) {
	s, e := w.session(id)
	if e != nil {
		return nil, e
	}
	return &s, nil
}
func (w *Workspace) updateSettings(input map[string]json.RawMessage) error {
	s, _ := w.settings()
	for key, raw := range input {
		switch key {
		case "maxSessions":
			var n int
			if json.Unmarshal(raw, &n) != nil || n < 1 || n > 10 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.MaxSessions = n
		case "defaultEngine":
			var e domain.EngineKind
			if json.Unmarshal(raw, &e) != nil || (e != "chromium" && e != "fingerprint") {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultEngine = e
		case "defaultInteraction":
			var v domain.InteractionMode
			if json.Unmarshal(raw, &v) != nil || (v != "instant" && v != "natural") {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultInteraction = v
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
