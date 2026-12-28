package workspace

import (
	"cmp"
	"context"
	"slices"

	"aperture/internal/domain"
)

func (w *Workspace) profileCleanupPlan(ctx context.Context, id string) (*domain.ProfileCleanupPlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	p, err := w.profile(id)
	if err != nil {
		return nil, err
	}
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}

	plan := &domain.ProfileCleanupPlan{
		ProfileID:           id,
		ProfileState:        "stopped",
		BrowserProcessCheck: "not_checked",
		Trash:               cleanupStage("requires_process_check"),
		Restore:             cleanupStage("unavailable"),
		Purge:               cleanupStage("requires_process_check"),
	}

	var inactiveBlockers, crashedChecks []domain.ProfileCleanupBlocker
	w.mu.Lock()
	profileReserved := w.profileLocks[id]
	w.mu.Unlock()
	if profileReserved {
		inactiveBlockers = append(inactiveBlockers, cleanupBlocker("profile", id, "profile_reserved", "wait_for_profile_operation"))
	}
	for _, s := range sessions {
		if s.ProfileID != id {
			continue
		}
		if reserved(s) {
			inactiveBlockers = append(inactiveBlockers, sessionCleanupBlocker(s))
		} else if s.Status == "crashed" && !confirmedClean(s) {
			crashedChecks = append(crashedChecks, cleanupBlocker("session", s.ID, "crashed_cleanup_unconfirmed", "confirm_browser_cleanup"))
		}
	}
	if len(inactiveBlockers) > 0 {
		plan.ProfileState = "active"
	}
	if p.Disposable {
		plan.ProfileState = "disposable"
		// A Quick profile normally disappears on Stop. Never suggest Trash
		// or Purge as a way to release its reservation.
		blockers := append(inactiveBlockers, crashedChecks...)
		if len(blockers) == 0 {
			blockers = append(blockers, cleanupBlocker("profile", id, "quick_profile", "review_workspace_recovery"))
		}
		for _, stage := range []*domain.ProfileCleanupStage{&plan.Trash, &plan.Restore, &plan.Purge} {
			stage.Status = "unavailable"
			stage.Blockers = slices.Clone(blockers)
		}
		return plan, nil
	}

	purgeBlockers, err := w.profilePurgeBlockers(id, sessions)
	if err != nil {
		return nil, err
	}
	plan.Purge.Blockers = append(plan.Purge.Blockers, inactiveBlockers...)
	for _, b := range purgeBlockers {
		// Reservation details are shared by all commands that require inactivity.
		if b.Kind != "session" {
			plan.Purge.Blockers = append(plan.Purge.Blockers, b.planBlockers()...)
		}
		// Trash also rejects all nonterminal Runs, even on an idempotent call.
		if b.activeRun {
			plan.Trash.Blockers = append(plan.Trash.Blockers, cleanupBlocker("run", b.ID, b.planReason, "finish_or_cancel_run"))
		}
	}
	if p.TrashedAt == nil {
		plan.Trash.Blockers = append(plan.Trash.Blockers, inactiveBlockers...)
	}
	if p.Purging {
		plan.ProfileState = "purging"
		plan.Trash.Status = "unavailable"
		plan.Purge.Status = "purge_pending"
		for _, stage := range []*domain.ProfileCleanupStage{&plan.Trash, &plan.Restore, &plan.Purge} {
			stage.Blockers = append(stage.Blockers, cleanupBlocker("profile", id, "profile_purging", "wait_or_retry_purge"))
		}
	} else if p.TrashedAt != nil {
		plan.ProfileState = "trashed"
		plan.Trash.Status = "already_trashed"
		plan.Restore.Status = "available"
		plan.Restore.Blockers = append(plan.Restore.Blockers, inactiveBlockers...)
	} else {
		plan.Restore.Blockers = append(plan.Restore.Blockers, cleanupBlocker("profile", id, "profile_not_trashed", "restore_requires_trash"))
		plan.Purge.Status = "unavailable"
		plan.Purge.Blockers = append(plan.Purge.Blockers, cleanupBlocker("profile", id, "profile_not_trashed", "move_to_trash"))
	}
	for _, stage := range []*domain.ProfileCleanupStage{&plan.Trash, &plan.Restore, &plan.Purge} {
		switch stage.Status {
		case "available", "already_trashed", "requires_process_check":
			if len(stage.Blockers) > 0 {
				stage.Status = "blocked"
			}
		}
	}
	if p.TrashedAt == nil && !p.Purging {
		plan.Trash.Blockers = append(plan.Trash.Blockers, crashedChecks...)
	}
	plan.Purge.Blockers = append(plan.Purge.Blockers, crashedChecks...)
	for _, stage := range []*domain.ProfileCleanupStage{&plan.Trash, &plan.Restore, &plan.Purge} {
		slices.SortFunc(stage.Blockers, func(a, b domain.ProfileCleanupBlocker) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Reason, b.Reason))
		})
		stage.Blockers = slices.Compact(stage.Blockers)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return plan, nil
}

func cleanupStage(status string) domain.ProfileCleanupStage {
	return domain.ProfileCleanupStage{Status: status, Blockers: []domain.ProfileCleanupBlocker{}}
}

func cleanupBlocker(kind, id, reason, action string) domain.ProfileCleanupBlocker {
	return domain.ProfileCleanupBlocker{Kind: kind, ID: id, Reason: reason, Action: action}
}

func sessionCleanupBlocker(s domain.Session) domain.ProfileCleanupBlocker {
	switch {
	case s.Purpose == domain.LaunchMaintenance:
		if s.CleanupPending {
			return cleanupBlocker("session", s.ID, "maintenance_cleanup_pending", "resolve_maintenance_cleanup")
		}
		return cleanupBlocker("session", s.ID, "maintenance", "wait_for_profile_operation")
	case s.CleanupPending && s.LaunchFailed:
		return cleanupBlocker("session", s.ID, "cleanup_pending", "ask_human_to_retry_stop")
	case s.CleanupPending:
		return cleanupBlocker("session", s.ID, "cleanup_pending", "retry_authorized_stop")
	case s.External != nil || s.Control == "external":
		return cleanupBlocker("session", s.ID, "externally_controlled", "coordinate_external_control_release")
	case s.Status == "starting":
		return cleanupBlocker("session", s.ID, "starting", "wait_for_session_start")
	case s.Control == "human":
		return cleanupBlocker("session", s.ID, "human_controlled", "ask_human_controller")
	case s.Control == "attention" || s.Dialog != nil:
		return cleanupBlocker("session", s.ID, "needs_attention", "ask_human_controller")
	default:
		return cleanupBlocker("session", s.ID, "running", "stop_with_current_control")
	}
}

// profilePurgeBlocker keeps the existing purge error details alongside the
// fixed reason and next action used by the private cleanup plan.
type profilePurgeBlocker struct {
	domain.Blocker
	planReason    string
	action        string
	activeRun     bool
	evaluationIDs []string
}

// profilePurgeBlockers reads the same dependencies for planning and execution.
// The supplied sessions also link standalone artifacts and unsettled operations.
func (w *Workspace) profilePurgeBlockers(id string, sessions []domain.Session) ([]profilePurgeBlocker, error) {
	var blockers []profilePurgeBlocker
	add := func(kind, id, label, reason, planReason, action string) {
		blockers = append(blockers, profilePurgeBlocker{
			Blocker:    domain.Blocker{Kind: kind, ID: id, Label: label, Reason: reason},
			planReason: planReason,
			action:     action,
		})
	}
	sessionProfile := map[string]bool{}
	for _, s := range sessions {
		if s.ProfileID == id {
			sessionProfile[s.ID] = true
			if reserved(s) {
				add("session", s.ID, s.ID, s.Status, "", "")
			}
		}
	}

	sources, err := w.store.AttentionSources()
	if err != nil {
		return nil, err
	}
	attention := projectAttention(sources, domain.Principal{Kind: "human", ID: "local-user"})
	propByID := make(map[string]domain.Proposal, len(sources.Proposals))
	for _, pr := range sources.Proposals {
		propByID[pr.ID] = pr
	}
	var allRuns []domain.Run
	if err := w.store.List("run", &allRuns); err != nil {
		return nil, err
	}
	runProfile := make(map[string]bool, len(allRuns))
	for _, r := range allRuns {
		if r.Config.ProfileID != id {
			continue
		}
		runProfile[r.ID] = true
		// Purge error details use the first reason by kind and ID, with
		// cleanup taking priority for Runs that are also still active.
		if r.CleanupPending {
			add("run", r.ID, r.Name, "cleanup_pending", "cleanup_pending", "confirm_run_cleanup")
		}
		if !r.Status.Terminal() {
			reason := "active"
			switch r.Status {
			case domain.RunQueued, domain.RunRunning, domain.RunPausing, domain.RunCancelling, domain.RunPaused, domain.RunWaitingHuman:
				reason = string(r.Status)
			}
			add("run", r.ID, r.Name, string(r.Status), reason, "finish_or_cancel_run")
			blockers[len(blockers)-1].activeRun = true
		}
	}
	for _, item := range attention {
		switch {
		case item.RunID != "":
			if runProfile[item.RunID] {
				add("run", item.RunID, item.Title, "uncertain_or_unresolved", "uncertain_or_unresolved", "resolve_run_attention")
			}
		case item.ProposalID != "":
			if pr, ok := propByID[item.ProposalID]; ok && pr.ProfileID == id {
				action := "review_proposal"
				if pr.Status == "uncertain" {
					action = "reconcile_outcome"
				}
				add("proposal", pr.ID, item.Title, pr.Status, pr.Status, action)
			}
		case item.OperationID != "":
			if sessionProfile[item.SessionID] {
				add("operation", item.OperationID, item.Title, "uncertain", "uncertain", "reconcile_outcome")
			}
		case item.Kind == "evaluations" && sessionProfile[item.SessionID]:
			add("operation", item.ID, item.Title, "uncertain_evaluation", "uncertain_evaluation", "reconcile_outcome")
			b := &blockers[len(blockers)-1]
			for _, member := range item.Members {
				b.evaluationIDs = append(b.evaluationIDs, member.ID)
			}
		}
	}

	var tasks []domain.Task
	if err := w.store.List("task", &tasks); err != nil {
		return nil, err
	}
	for _, t := range tasks {
		if t.AcceptedRunID != "" && runProfile[t.AcceptedRunID] {
			add("accepted_baseline", t.AcceptedRunID, t.Name, "accepted_run_baseline", "accepted_run_baseline", "unaccept_run")
		}
		if t.Config.ProfileID == id {
			action := "archive_task"
			if t.Archived {
				action = "delete_task"
			}
			add("task", t.ID, t.Name, "task", "task", action)
		}
	}

	var cols []domain.Collection
	if err := w.store.List("collection", &cols); err != nil {
		return nil, err
	}
	for _, col := range cols {
		if col.ProfileID == id {
			add("collection", col.ID, col.Name, "collection", "collection", "delete_collection")
		}
	}

	var cps []domain.Checkpoint
	if err := w.store.List("checkpoint", &cps); err != nil {
		return nil, err
	}
	for _, cp := range cps {
		if cp.ProfileID == id {
			add("checkpoint", cp.ID, cp.ProfileName, "checkpoint", "checkpoint", "delete_checkpoint")
		}
	}

	var arts []domain.Artifact
	if err := w.store.List("artifact", &arts); err != nil {
		return nil, err
	}
	for _, a := range arts {
		ownedStandalone := (a.Owner != nil && ((a.Owner.Kind == "profile" && a.Owner.ID == id) || (a.Owner.Kind == "session" && sessionProfile[a.Owner.ID]))) ||
			(a.Owner == nil && a.ProfileID != nil && *a.ProfileID == id && a.Kind != "run-result")
		if ownedStandalone {
			add("artifact", a.ID, a.Name, a.Kind, "artifact", "delete_artifact")
		}
	}
	return blockers, nil
}

func (b profilePurgeBlocker) planBlockers() []domain.ProfileCleanupBlocker {
	if len(b.evaluationIDs) == 0 {
		return []domain.ProfileCleanupBlocker{cleanupBlocker(b.Kind, b.ID, b.planReason, b.action)}
	}
	blockers := make([]domain.ProfileCleanupBlocker, 0, len(b.evaluationIDs))
	for _, id := range b.evaluationIDs {
		blockers = append(blockers, cleanupBlocker("operation", id, b.planReason, b.action))
	}
	return blockers
}

func purgeBlockerDetails(blockers []profilePurgeBlocker) []domain.Blocker {
	type key struct{ kind, id string }
	seen := make(map[key]bool, len(blockers))
	deduped := make([]domain.Blocker, 0, len(blockers))
	for _, b := range blockers {
		k := key{b.Kind, b.ID}
		if !seen[k] {
			seen[k] = true
			deduped = append(deduped, b.Blocker)
		}
	}
	return deduped
}
