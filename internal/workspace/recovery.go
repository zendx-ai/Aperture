package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"log"
	"os"
	"path/filepath"
)

func (w *Workspace) recover(ctx context.Context) error {
	// Older workspaces may lack a limit or carry the legacy default of 3.
	// Treat that unversioned 3 as the old default and migrate it to unlimited;
	// explicit limits saved by the current UI carry SessionLimitVersion 1.
	settings := defaults()
	settings.MaxSessions = -1
	settings.SessionLimitVersion = 0
	found, err := w.store.Get("settings", "default", &settings)
	if err != nil {
		return err
	}
	if !found {
		settings = defaults()
	} else if settings.SessionLimitVersion == 0 {
		if settings.MaxSessions == -1 || settings.MaxSessions == 3 {
			settings.MaxSessions = defaults().MaxSessions
		}
		settings.SessionLimitVersion = 1
		if err := w.store.Set("settings", "default", settings, nil); err != nil {
			return err
		}
	} else if settings.MaxSessions < 0 {
		settings.MaxSessions = defaults().MaxSessions
		if err := w.store.Set("settings", "default", settings, nil); err != nil {
			return err
		}
	}
	if err := w.recoverArchiveImports(ctx); err != nil {
		return err
	}
	if err := w.store.RecoverRequestsByOutcome("cookie_import_in_progress", "operation_uncertain"); err != nil {
		return err
	}
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Purpose == domain.LaunchMaintenance {
			var archiveCleanup archiveImportCleanup
			if pending, err := w.store.Get("archive-import", s.ProfileID, &archiveCleanup); err != nil {
				return err
			} else if pending && archiveCleanup.SessionID == s.ID {
				continue
			}
		}

		if s.Dialog != nil {
			s.Dialog = nil
			if err := w.saveSession(s, nil); err != nil {
				return err
			}
		}
		if !reserved(s) && s.Status != "crashed" {
			continue
		}
		if confirmedClean(s) {
			if err := w.saveSession(s, new("")); err != nil {
				return err
			}
			continue
		}
		w.retainCleanupGrant(s)
		_, err := w.runtime.Stop(ctx, s.ID)
		cleaned := err == nil
		if cleaned {
			if p, e := w.profile(s.ProfileID); e == nil && p.Disposable {
				if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", p.ID)); err != nil {
					cleaned = false
				} else if err := w.store.Remove("profile", p.ID); err != nil {
					return err
				}
			}
		}
		if s.FailureReason == nil {
			s.FailureReason = new("Workspace restarted before the browser session finished.")
		}
		if s.Control == "external" {
			var record externalRecord
			found, err := w.store.Get("external-control", s.ID, &record)
			if err != nil {
				return err
			}
			if found {
				if err := w.store.Transaction(func(tx *store.Tx) error {
					if err := finishExternalOperation(tx, record, "workspace_stopped"); err != nil {
						return err
					}
					if err := tx.Remove("external-reservation", record.ReservationID); err != nil {
						return err
					}
					return tx.Remove("external-control", s.ID)
				}); err != nil {
					return err
				}
			}
		}
		if s.Status == "starting" {
			s.LaunchFailed = true
		}
		s.Status = "crashed"
		s.Control = "attention"
		s.External = nil
		s.Owner = nil
		s.Generation++
		s.Recording = false
		s.CleanupPending = !cleaned
		if cleaned {
			if s.StoppedAt == nil {
				s.StoppedAt = new(now())
			}
			s.AttentionReason = nil
		} else {
			s.AttentionReason = new("Cleanup is incomplete after restart. Retry Stop before reopening this profile.")
		}
		if err := w.saveSession(s, new("")); err != nil {
			return err
		}
	}
	sessions, err = w.sessions()
	if err != nil {
		return err
	}
	reservedProfiles := map[string]bool{}
	for _, session := range sessions {
		if reserved(session) {
			reservedProfiles[session.ProfileID] = true
		}
	}
	var profiles []domain.Profile
	if err = w.store.List("profile", &profiles); err != nil {
		return err
	}
	for _, profile := range profiles {
		if profile.Disposable && !reservedProfiles[profile.ID] {
			if err = w.deleteProfile(profile.ID, true); err != nil {
				return err
			}
		}
	}

	var props []domain.Proposal
	if err = w.recoverDownloads(); err != nil {
		return err
	}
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
			if pruned, pErr := w.store.Get("pruned-operation", p.ID, new(string)); pErr == nil && pruned {
				continue
			}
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
	ops, err := w.store.UnsettledOperations()
	if err != nil {
		return err
	}
	for _, o := range ops {
		if paired[o.ID] || o.Status != "running" || o.Type == "retention.prune" {
			continue
		}
		o.Status = "uncertain"
		o.Detail = new("The workspace stopped before the outcome was recorded. Inspect before retrying.")
		o.CompletedAt = new(now())
		if err := w.store.Set("operation", o.ID, o, nil); err != nil {
			return err
		}
	}
	if err := w.resumePendingPurges(ctx); err != nil {
		return err
	}
	if err := w.resumePendingPrunes(ctx); err != nil {
		log.Printf("pending prune recovery failed: %s", domain.RedactText(err.Error()))
	}
	w.sweepPendingDeletes()
	w.sweepPendingArchiveStages()
	return w.recoverInterruptedBulkOps()
}
