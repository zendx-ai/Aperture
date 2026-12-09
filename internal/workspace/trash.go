package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func (w *Workspace) trashProfile(ctx context.Context, id string) (*domain.Profile, error) {
	return w.trashProfileWithReceipt(ctx, id, "", "", domain.ItemOutcome{})
}

func (w *Workspace) trashProfileWithReceipt(ctx context.Context, id, receiptKey, receiptHash string, receiptOutcome domain.ItemOutcome) (*domain.Profile, error) {
	w.runMu.Lock()
	pending, err := w.store.ActiveRuns()
	if err != nil {
		w.runMu.Unlock()
		return nil, err
	}
	for _, r := range pending {
		if r.Config.ProfileID == id && !r.Status.Terminal() {
			w.runMu.Unlock()
			return nil, fail("profile_in_use", "Cancel or finish runs using this profile before moving it to Trash.", 409)
		}
	}
	w.lifecycleMu.Lock()
	p, err := w.profile(id)
	if err != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return nil, err
	}
	if p.Purging {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if p.TrashedAt != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return &p, nil
	}
	if err := w.inactive(id); err != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return nil, err
	}
	release := w.reserveProfile(id)
	w.lifecycleMu.Unlock()
	w.runMu.Unlock()
	defer release()

	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	if err := w.stopCrashedSessions(ctx, sessions, id); err != nil {
		return nil, err
	}
	if inspector, ok := w.runtime.(domain.ProfileInspectionRuntime); ok {
		profileDir := filepath.Join(w.dataDir, "profiles", id)
		if err := inspector.ConfirmProfileProcessesAbsent(ctx, profileDir); err != nil && !errors.Is(err, domain.ErrNotImplemented) {
			return nil, fail("cleanup_unconfirmed", err.Error(), 409)
		}
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	p, err = w.profile(id)
	if err != nil {
		return nil, err
	}
	if p.Purging {
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if p.TrashedAt != nil {
		return &p, nil
	}
	ts := now()
	p.TrashedAt = &ts
	p.UpdatedAt = ts
	if receiptKey != "" {
		if err := w.store.Transaction(func(tx *store.Tx) error {
			if e := tx.Set("profile", id, p, nil); e != nil {
				return e
			}
			return tx.SaveRequest(receiptKey, receiptHash, receiptOutcome)
		}); err != nil {
			return nil, err
		}
		return &p, nil
	}
	if err := w.store.Set("profile", id, p, nil); err != nil {
		return nil, err
	}
	return &p, nil
}

func (w *Workspace) restoreProfile(id string) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	p, err := w.profile(id)
	if err != nil {
		return nil, err
	}
	if p.Purging {
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if p.TrashedAt == nil {
		return nil, fail("validation_error", "Only a trashed profile can be restored.", 400)
	}
	if err := w.inactive(id); err != nil {
		return nil, err
	}
	p.TrashedAt = nil
	p.AllowUnattendedWrites = false
	p.UpdatedAt = now()
	if err := w.store.Set("profile", id, p, nil); err != nil {
		return nil, err
	}
	return &p, nil
}

func (w *Workspace) purgeProfile(ctx context.Context, c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	w.runMu.Lock()
	w.lifecycleMu.Lock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, e
	} else if retry != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return w.taskRequestResult(*retry)
	}

	p, err := w.profile(c.ProfileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, err
	}
	if p.TrashedAt == nil && !p.Purging {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, fail("validation_error", "Move this profile to Trash before purging it.", 400)
	}
	if err := w.inactive(c.ProfileID); err != nil {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, err
	}
	release := w.reserveProfile(c.ProfileID)
	w.lifecycleMu.Unlock()
	w.runMu.Unlock()
	defer release()

	sessions, err := w.sessions()
	if err != nil {
		return domain.CommandData{}, err
	}
	if err := w.stopCrashedSessions(ctx, sessions, c.ProfileID); err != nil {
		return domain.CommandData{}, err
	}

	var blockers []domain.Blocker
	sessionProfile := map[string]bool{}
	for _, s := range sessions {
		if s.ProfileID == c.ProfileID {
			sessionProfile[s.ID] = true
			if reserved(s) || s.CleanupPending {
				blockers = append(blockers, domain.Blocker{
					Kind:   "session",
					ID:     s.ID,
					Label:  s.ID,
					Reason: s.Status,
				})
			}
		}
	}

	attention, err := w.attentionItems(domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		return domain.CommandData{}, err
	}
	var allProps []domain.Proposal
	_ = w.store.List("proposal", &allProps)
	propByID := make(map[string]domain.Proposal, len(allProps))
	for _, pr := range allProps {
		propByID[pr.ID] = pr
	}
	var allRuns []domain.Run
	_ = w.store.List("run", &allRuns)
	runByID := make(map[string]domain.Run, len(allRuns))
	for _, r := range allRuns {
		runByID[r.ID] = r
		if r.Config.ProfileID == c.ProfileID {
			if !r.Status.Terminal() || r.CleanupPending {
				reason := string(r.Status)
				if r.CleanupPending {
					reason = "cleanup_pending"
				}
				blockers = append(blockers, domain.Blocker{
					Kind:   "run",
					ID:     r.ID,
					Label:  r.Name,
					Reason: reason,
				})
			}
		}
	}
	for _, item := range attention {
		switch {
		case item.RunID != "":
			if r, ok := runByID[item.RunID]; ok && r.Config.ProfileID == c.ProfileID {
				blockers = append(blockers, domain.Blocker{
					Kind:   "run",
					ID:     r.ID,
					Label:  item.Title,
					Reason: "uncertain_or_unresolved",
				})
			}
		case item.ProposalID != "":
			if pr, ok := propByID[item.ProposalID]; ok && pr.ProfileID == c.ProfileID {
				blockers = append(blockers, domain.Blocker{
					Kind:   "proposal",
					ID:     pr.ID,
					Label:  item.Title,
					Reason: pr.Status,
				})
			}
		case item.OperationID != "":
			if sessionProfile[item.SessionID] {
				blockers = append(blockers, domain.Blocker{
					Kind:   "operation",
					ID:     item.OperationID,
					Label:  item.Title,
					Reason: "uncertain",
				})
			}
		case item.Kind == "evaluations" && sessionProfile[item.SessionID]:
			blockers = append(blockers, domain.Blocker{
				Kind:   "operation",
				ID:     item.ID,
				Label:  item.Title,
				Reason: "uncertain_evaluation",
			})
		}
	}

	var tasks []domain.Task
	if err := w.store.List("task", &tasks); err != nil {
		return domain.CommandData{}, err
	}
	for _, t := range tasks {
		if t.AcceptedRunID != "" {
			if r, ok := runByID[t.AcceptedRunID]; ok && r.Config.ProfileID == c.ProfileID {
				blockers = append(blockers, domain.Blocker{
					Kind:   "accepted_baseline",
					ID:     t.AcceptedRunID,
					Label:  t.Name,
					Reason: "accepted_run_baseline",
				})
			}
		}
		if t.Config.ProfileID == c.ProfileID {
			blockers = append(blockers, domain.Blocker{
				Kind:   "task",
				ID:     t.ID,
				Label:  t.Name,
				Reason: "task",
			})
		}
	}

	var cols []domain.Collection
	if err := w.store.List("collection", &cols); err != nil {
		return domain.CommandData{}, err
	}
	for _, col := range cols {
		if col.ProfileID == c.ProfileID {
			blockers = append(blockers, domain.Blocker{
				Kind:   "collection",
				ID:     col.ID,
				Label:  col.Name,
				Reason: "collection",
			})
		}
	}

	var cps []domain.Checkpoint
	if err := w.store.List("checkpoint", &cps); err != nil {
		return domain.CommandData{}, err
	}
	for _, cp := range cps {
		if cp.ProfileID == c.ProfileID {
			blockers = append(blockers, domain.Blocker{
				Kind:   "checkpoint",
				ID:     cp.ID,
				Label:  cp.ProfileName,
				Reason: "checkpoint",
			})
		}
	}

	var arts []domain.Artifact
	if err := w.store.List("artifact", &arts); err != nil {
		return domain.CommandData{}, err
	}
	for _, a := range arts {
		ownedStandalone := (a.Owner != nil && ((a.Owner.Kind == "profile" && a.Owner.ID == c.ProfileID) || (a.Owner.Kind == "session" && sessionProfile[a.Owner.ID]))) ||
			(a.Owner == nil && a.ProfileID != nil && *a.ProfileID == c.ProfileID && a.Kind != "run-result")
		if ownedStandalone {
			blockers = append(blockers, domain.Blocker{
				Kind:   "artifact",
				ID:     a.ID,
				Label:  a.Name,
				Reason: a.Kind,
			})
		}
	}

	if len(blockers) > 0 {
		seen := make(map[string]bool, len(blockers))
		deduped := make([]domain.Blocker, 0, len(blockers))
		for _, b := range blockers {
			k := b.Kind + ":" + b.ID
			if !seen[k] {
				seen[k] = true
				deduped = append(deduped, b)
			}
		}
		return domain.CommandData{}, &Error{
			Code:       "purge_blocked",
			Message:    "Resolve unsettled items and delete dependent resources before purging this profile.",
			StatusCode: 409,
			Details:    &domain.ValidationDetails{Blockers: deduped},
		}
	}

	if inspector, ok := w.runtime.(domain.ProfileInspectionRuntime); ok {
		profileDir := filepath.Join(w.dataDir, "profiles", c.ProfileID)
		if err := inspector.ConfirmProfileProcessesAbsent(ctx, profileDir); err != nil && !errors.Is(err, domain.ErrNotImplemented) {
			return domain.CommandData{}, fail("cleanup_unconfirmed", err.Error(), 409)
		}
	}

	w.lifecycleMu.Lock()
	cur, err := w.profile(c.ProfileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, err
	}
	if cur.TrashedAt == nil && !cur.Purging {
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, fail("validation_error", "Move this profile to Trash before purging it.", 400)
	}
	cur.Purging = true
	cur.UpdatedAt = now()
	err = w.store.Set("profile", c.ProfileID, cur, nil)
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}

	if err := w.finishProfilePurge(ctx, c.ProfileID, &c, &principal); err != nil {
		return domain.CommandData{}, err
	}
	return domain.CommandData{}, nil
}

func (w *Workspace) finishProfilePurge(ctx context.Context, profileID string, c *domain.Command, principal *domain.Principal) error {
	if inspector, ok := w.runtime.(domain.ProfileInspectionRuntime); ok {
		profileDir := filepath.Join(w.dataDir, "profiles", profileID)
		if err := inspector.ConfirmProfileProcessesAbsent(ctx, profileDir); err != nil && !errors.Is(err, domain.ErrNotImplemented) {
			return fail("cleanup_unconfirmed", err.Error(), 409)
		}
	}
	if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", profileID)); err != nil {
		return err
	}
	sessions, _ := w.sessions()
	for _, s := range sessions {
		if s.ProfileID == profileID {
			_ = os.RemoveAll(filepath.Join(w.dataDir, "sessions", s.ID))
		}
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.RemoveSessionsForProfile(profileID); e != nil {
			return e
		}
		if e := tx.Remove("profile", profileID); e != nil {
			return e
		}
		if c != nil && principal != nil {
			return w.saveTaskRequestLocked(tx, *c, *principal, taskRequest{ProfileID: profileID, ProfilePurged: true})
		}
		return nil
	})
}

func (w *Workspace) resumePendingPurges(ctx context.Context) error {
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return err
	}
	for _, p := range profiles {
		if p.Purging {
			if err := w.finishProfilePurge(ctx, p.ID, nil, nil); err != nil {
				// Leave Purging=true so the profile stays quarantined without blocking startup.
				log.Printf("pending purge deferred for %s: %s", p.ID, domain.RedactText(err.Error()))
			}
		}
	}
	return nil
}

type pendingFileDelete struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir,omitempty"`
}

func queuePendingDeletesInTx(tx *store.Tx, entries []pendingFileDelete) error {
	for _, entry := range entries {
		if strings.TrimSpace(entry.Path) == "" {
			continue
		}
		if err := tx.Set("pending-delete", entry.ID, entry, nil); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) flushPendingDeletes(entries []pendingFileDelete) error {
	var firstErr error
	for _, entry := range entries {
		if strings.TrimSpace(entry.Path) == "" {
			continue
		}
		var rmErr error
		if entry.IsDir {
			rmErr = os.RemoveAll(entry.Path)
		} else {
			rmErr = os.Remove(entry.Path)
			if os.IsNotExist(rmErr) {
				rmErr = nil
			}
		}
		if rmErr != nil {
			if firstErr == nil {
				firstErr = rmErr
			}
			continue
		}
		_ = w.store.Remove("pending-delete", entry.ID)
	}
	if firstErr != nil {
		return fail("cleanup_pending", "Deleted workspace records, but local files could not be removed yet; close open file handles and restart or retry cleanup.", 500)
	}
	return nil
}

func (w *Workspace) sweepPendingDeletes() {
	var entries []pendingFileDelete
	if err := w.store.List("pending-delete", &entries); err != nil {
		return
	}
	if err := w.flushPendingDeletes(entries); err != nil {
		log.Printf("pending delete sweep: %s", domain.RedactText(err.Error()))
	}
}

func removeMatchingArtifactsInTx(w *Workspace, tx *store.Tx, match func(domain.Artifact) bool) ([]string, error) {
	var all []domain.Artifact
	if err := w.store.List("artifact", &all); err != nil {
		return nil, err
	}
	var paths []string
	for _, a := range all {
		if !match(a) {
			continue
		}
		var path string
		if found, err := w.store.Get("artifact-path", a.ID, &path); err == nil && found && path != "" {
			paths = append(paths, path)
		}
		if err := tx.Remove("artifact", a.ID); err != nil {
			return nil, err
		}
		if err := tx.Remove("artifact-path", a.ID); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func removeFilesBestEffort(paths []string) {
	for _, path := range paths {
		if path != "" {
			_ = os.Remove(path)
		}
	}
}

func (w *Workspace) deleteTask(taskID string) error {
	w.runMu.Lock()
	defer w.runMu.Unlock()

	t, err := w.task(taskID)
	if err != nil {
		return err
	}
	if !t.Archived {
		return fail("task_not_archived", "Archive this Task before deleting it.", 409)
	}
	var allRuns []domain.Run
	if err := w.store.List("run", &allRuns); err != nil {
		return err
	}
	taskRuns := map[string]bool{}
	var taskRunIDs []string
	for _, r := range allRuns {
		if r.TaskID != taskID {
			continue
		}
		if !r.Status.Terminal() {
			return fail("run_active", "Cancel or finish all Runs for this Task before deleting it.", 409)
		}
		if r.CleanupPending {
			return fail("cleanup_pending", "Confirm browser cleanup for this Task's Runs before deleting it.", 409)
		}
		if t.AcceptedRunID != "" && t.AcceptedRunID == r.ID {
			return fail("accepted_baseline_protected", "Unaccept the baseline Run before deleting this Task.", 409)
		}
		taskRuns[r.ID] = true
		taskRunIDs = append(taskRunIDs, r.ID)
	}
	attention, err := w.attentionItems(domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		return err
	}
	for _, item := range attention {
		if item.RunID != "" && taskRuns[item.RunID] {
			return fail("unresolved_outcome", "Reconcile uncertain Runs for this Task before deleting it.", 409)
		}
	}

	var revisions []json.RawMessage
	if err := w.store.List("task-revision", &revisions); err != nil {
		return err
	}

	var pathsToDelete []string
	err = w.withUploadReferences(func() error {
		return w.store.Transaction(func(tx *store.Tx) error {
			paths, e := removeMatchingArtifactsInTx(w, tx, func(a domain.Artifact) bool {
				return a.Owner != nil && a.Owner.Kind == "run" && taskRuns[a.Owner.ID]
			})
			if e != nil {
				return e
			}
			pathsToDelete = paths
			for _, runID := range taskRunIDs {
				if e := tx.RemoveRunData(runID); e != nil {
					return e
				}
				if e := tx.Remove("run", runID); e != nil {
					return e
				}
			}
			for _, rawRev := range revisions {
				var meta struct {
					ID       string `json:"id"`
					Revision int    `json:"revision"`
				}
				if json.Unmarshal(rawRev, &meta) == nil && meta.ID == taskID {
					_ = tx.Remove("task-revision", taskID+":"+fmtInt(meta.Revision))
				}
			}
			return tx.Remove("task", taskID)
		})
	})
	if err == nil {
		removeFilesBestEffort(pathsToDelete)
	}
	return err
}

func (w *Workspace) deleteRun(runID string) error {
	w.runMu.Lock()
	defer w.runMu.Unlock()

	r, err := w.getRun(runID)
	if err != nil {
		return err
	}
	if !r.Status.Terminal() {
		return fail("run_active", "Cancel or finish this Run before deleting it.", 409)
	}
	if r.CleanupPending {
		return fail("cleanup_pending", "Confirm browser cleanup before deleting this Run.", 409)
	}
	if r.TaskID != "" {
		if t, tErr := w.task(r.TaskID); tErr == nil && t.AcceptedRunID != "" && t.AcceptedRunID == runID {
			return fail("accepted_baseline_protected", "Unaccept this accepted baseline Run before deleting it.", 409)
		}
	}
	attention, err := w.attentionItems(domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		return err
	}
	for _, item := range attention {
		if item.RunID == runID {
			return fail("unresolved_outcome", "Reconcile this uncertain Run before deleting it.", 409)
		}
	}

	var pathsToDelete []string
	err = w.store.Transaction(func(tx *store.Tx) error {
		paths, e := removeMatchingArtifactsInTx(w, tx, func(a domain.Artifact) bool {
			return a.Owner != nil && a.Owner.Kind == "run" && a.Owner.ID == runID
		})
		if e != nil {
			return e
		}
		pathsToDelete = paths
		if e := tx.RemoveRunData(runID); e != nil {
			return e
		}
		return tx.Remove("run", runID)
	})
	if err == nil {
		removeFilesBestEffort(pathsToDelete)
	}
	return err
}

func (w *Workspace) unacceptRun(runID string) (*domain.Run, error) {
	w.runMu.Lock()
	defer w.runMu.Unlock()

	r, err := w.getRun(runID)
	if err != nil {
		return nil, err
	}
	t, err := w.task(r.TaskID)
	if err != nil {
		return nil, err
	}
	if t.AcceptedRunID == "" || t.AcceptedRunID != runID {
		return nil, fail("validation_error", "This Run is not the Task's accepted baseline.", 400)
	}
	t.AcceptedRunID = ""
	t.UpdatedAt = now()
	r.Result.AcceptedAt = ""
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("task", t.ID, t, nil); e != nil {
			return e
		}
		if e := tx.AddRunEvent(runEvent(r, "unaccepted", "A person removed this Run as the comparison baseline.")); e != nil {
			return e
		}
		return tx.Set("run", r.ID, r, nil)
	}); err != nil {
		return nil, err
	}
	proj := w.projectRunLocked(r)
	return &proj, nil
}

func (w *Workspace) deleteCheckpoint(checkpointID string) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	if _, err := get[domain.Checkpoint](w.store, "checkpoint", checkpointID, "Checkpoint not found."); err != nil {
		return err
	}
	var pending []pendingFileDelete
	err := w.store.Transaction(func(tx *store.Tx) error {
		paths, e := removeMatchingArtifactsInTx(w, tx, func(a domain.Artifact) bool {
			return a.Owner != nil && a.Owner.Kind == "checkpoint" && a.Owner.ID == checkpointID
		})
		if e != nil {
			return e
		}
		for _, p := range paths {
			pending = append(pending, pendingFileDelete{ID: newID(), Path: p})
		}
		pending = append(pending, pendingFileDelete{ID: newID(), Path: filepath.Join(w.dataDir, "checkpoints", checkpointID), IsDir: true})
		if e := queuePendingDeletesInTx(tx, pending); e != nil {
			return e
		}
		return tx.Remove("checkpoint", checkpointID)
	})
	if err != nil {
		return err
	}
	return w.flushPendingDeletes(pending)
}

func (w *Workspace) deleteArtifact(artifactID string) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	a, err := get[domain.Artifact](w.store, "artifact", artifactID, "Artifact not found.")
	if err != nil {
		return err
	}
	if a.Owner != nil && a.Owner.Kind != "session" && a.Owner.Kind != "profile" {
		return fail("artifact_owned", "Delete the owning "+a.Owner.Kind+" instead of this artifact directly.", 409)
	}
	if a.Owner == nil && a.Kind == "run-result" {
		return fail("artifact_owned", "Delete the owning run instead of this artifact directly.", 409)
	}
	var path string
	if found, e := w.store.Get("artifact-path", artifactID, &path); e != nil || !found {
		path = ""
	}
	var pending []pendingFileDelete
	err = w.store.Transaction(func(tx *store.Tx) error {
		if strings.TrimSpace(path) != "" {
			pending = append(pending, pendingFileDelete{ID: newID(), Path: path})
			if e := queuePendingDeletesInTx(tx, pending); e != nil {
				return e
			}
		}
		if e := tx.Remove("artifact", artifactID); e != nil {
			return e
		}
		return tx.Remove("artifact-path", artifactID)
	})
	if err != nil {
		return err
	}
	return w.flushPendingDeletes(pending)
}

func (w *Workspace) deleteCollection(collectionID string) error {
	w.collectionMu.Lock()
	defer w.collectionMu.Unlock()

	if _, err := w.collection(collectionID); err != nil {
		return err
	}
	var pending []pendingFileDelete
	err := w.store.Transaction(func(tx *store.Tx) error {
		paths, e := removeMatchingArtifactsInTx(w, tx, func(a domain.Artifact) bool {
			return a.Owner != nil && a.Owner.Kind == "collection" && a.Owner.ID == collectionID
		})
		if e != nil {
			return e
		}
		for _, p := range paths {
			pending = append(pending, pendingFileDelete{ID: newID(), Path: p})
		}
		if e := queuePendingDeletesInTx(tx, pending); e != nil {
			return e
		}
		return tx.Remove("collection", collectionID)
	})
	if err != nil {
		return err
	}
	return w.flushPendingDeletes(pending)
}
