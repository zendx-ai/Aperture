package workspace

import (
	"aperture/internal/domain"
	"context"
	"os"
	"path/filepath"
)

func (w *Workspace) recover(ctx context.Context) error {
	settings, err := w.settings()
	if err != nil {
		return err
	}
	if settings.MaxSessions == 0 {
		if err := w.store.Set("settings", "default", defaults(), nil); err != nil {
			return err
		}
	}
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if !reserved(s) && s.Status != "crashed" {
			continue
		}
		w.retainCleanupGrant(s)
		var err error
		if !confirmedClean(s) {
			_, err = w.runtime.Stop(ctx, s.ID)
		}
		cleaned := err == nil
		if cleaned {
			if p, e := w.profile(s.ProfileID); e == nil && p.Mode == "quick" {
				if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", p.ID)); err != nil {
					cleaned = false
				} else if err := w.store.Remove("profile", p.ID); err != nil {
					return err
				}
			}
		}
		s.Status = "crashed"
		s.Control = "attention"
		s.Owner = nil
		s.Generation++
		s.Recording = false
		s.CleanupPending = !cleaned
		if cleaned {
			s.StoppedAt = new(now())
			s.AttentionReason = new("Workspace restarted. Inspect saved state before continuing.")
		} else {
			s.AttentionReason = new("Cleanup is incomplete after restart. Retry Stop before reopening this profile.")
		}
		if err := w.saveSession(s, new("")); err != nil {
			return err
		}
	}
	var props []domain.Proposal
	if err := w.store.List("proposal", &props); err != nil {
		return err
	}
	paired := make(map[string]bool, len(props))
	for _, p := range props {
		paired[p.ID] = true
		var op domain.Operation
		ok, err := w.store.Get("operation", p.ID, &op)
		if err != nil {
			return err
		}
		if !ok {
			return fail("operation_missing", "A proposal receipt is missing. Inspect workspace state before retrying.", 500)
		}
		status := ""
		detail := ""
		changed := false
		if p.Status == "executing" || (p.Status == "pending" && op.Status != "waiting") {
			p.Status = "uncertain"
			p.Error = new("The workspace stopped before this proposal's outcome was recorded. Inspect before retrying.")
			p.UpdatedAt = now()
			status = "uncertain"
			detail = *p.Error
			changed = true
		} else {
			switch p.Status {
			case "confirmed":
				status, detail = "succeeded", "The requested postcondition was observed."
			case "uncertain":
				status, detail = "uncertain", "The outcome requires inspection before retrying."
			case "failed", "rejected":
				status, detail = "failed", "The proposal did not dispatch successfully."
			}
		}
		if status != "" && (changed || op.Status != status || op.CompletedAt == nil) {
			if err := w.transitionProposal(p, status, detail, true); err != nil {
				return err
			}
		}
	}
	var ops []domain.Operation
	if err := w.store.List("operation", &ops); err != nil {
		return err
	}
	for _, o := range ops {
		if paired[o.ID] || o.Status != "running" {
			continue
		}
		o.Status = "uncertain"
		o.Detail = new("The workspace stopped before the outcome was recorded. Inspect before retrying.")
		o.CompletedAt = new(now())
		if err := w.store.Set("operation", o.ID, o, nil); err != nil {
			return err
		}
	}
	return nil
}
