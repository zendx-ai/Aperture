package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

const retentionScheduleInterval = 24 * time.Hour

type retentionRuntimeState struct {
	PolicyRevision   int64  `json:"policyRevision"`
	LastAutoPrunedAt string `json:"lastAutoPrunedAt,omitempty"`
}

type retentionPreviewDoc struct {
	Preview    domain.RetentionPreview `json:"preview"`
	Operations []string                `json:"operations"`
	Runs       []string                `json:"runs"`
	Artifacts  []string                `json:"artifacts"`
}

const (
	retentionBatchSize  = 50
	retentionMaxSkipped = 200
)

func appendRetentionSkipped(plan *retentionPlanDoc, item domain.RetentionSkippedItem) {
	if len(plan.Skipped) < retentionMaxSkipped {
		plan.Skipped = append(plan.Skipped, item)
	}
}

func runAttentionRevision(r domain.Run) int {
	return attentionRevision(domain.RunSummary{
		ID:        r.ID,
		TaskID:    r.TaskID,
		Name:      r.Name,
		Status:    r.Status,
		Epoch:     r.Epoch,
		SessionID: r.SessionID,
		Progress:  r.Progress,
		Result:    r.Result,
		CreatedAt: r.CreatedAt,
		Attention: r.Attention,
	})
}

type retentionPlanDoc struct {
	ID                 string                        `json:"id"`
	OperationID        string                        `json:"operationId"`
	PreviewID          string                        `json:"previewId,omitempty"`
	RequestKey         string                        `json:"requestKey,omitempty"`
	RequestHash        string                        `json:"requestHash,omitempty"`
	Actor              string                        `json:"actor"`
	CutoffAt           string                        `json:"cutoffAt"`
	PolicyRevision     int64                         `json:"policyRevision"`
	Policy             domain.RetentionSettings      `json:"policy"`
	RemainingOps       []string                      `json:"remainingOps"`
	RemainingRuns      []string                      `json:"remainingRuns"`
	RemainingArtifacts []string                      `json:"remainingArtifacts"`
	Deleted            domain.RetentionCounts        `json:"deleted"`
	Skipped            []domain.RetentionSkippedItem `json:"skipped,omitempty"`
	TombstonesKept     int                           `json:"tombstonesKept"`
	Scheduled          bool                          `json:"scheduled,omitempty"`
}

type retentionEval struct {
	Policy            domain.RetentionSettings
	PolicyRevision    int64
	CutoffAt          time.Time
	EligibleOps       []string
	EligibleRuns      []string
	EligibleArtifacts []string
	KeptOps           map[string]string
	KeptRuns          map[string]string
	KeptArtifacts     map[string]string
	RunArtifacts      map[string][]domain.Artifact
	ArtifactsByID     map[string]domain.Artifact
	ArtifactPaths     map[string]string
	Preview           domain.RetentionPreview
}

func (w *Workspace) nowTime() time.Time {
	if w.clock != nil {
		return w.clock()
	}
	return time.Now()
}

func parseRetentionTime(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func maxTimestampString(candidates ...string) (time.Time, bool) {
	var best time.Time
	var ok bool
	for _, c := range candidates {
		t, valid := parseRetentionTime(c)
		if !valid {
			continue
		}
		if !ok || t.After(best) {
			best = t
			ok = true
		}
	}
	return best, ok
}

func operationSettledTime(op domain.Operation, reconciledAt string) (time.Time, bool) {
	if op.Status != "succeeded" && op.Status != "failed" && op.Status != "uncertain" {
		return time.Time{}, false
	}
	completed := ""
	if op.CompletedAt != nil {
		completed = *op.CompletedAt
	}
	return maxTimestampString(completed, reconciledAt)
}

func (w *Workspace) retentionStateInTx(tx *store.Tx) (retentionRuntimeState, error) {
	var st retentionRuntimeState
	found, err := tx.Get("retention-state", "default", &st)
	if err != nil {
		return st, err
	}
	if !found || st.PolicyRevision < 1 {
		st.PolicyRevision = 1
	}
	return st, nil
}

func (w *Workspace) updateRetention(c domain.Command, _ domain.Principal) (*domain.RetentionSettings, error) {
	var next domain.RetentionSettings
	if err := strict(c.Input, &next); err != nil {
		return nil, fail("validation_error", "Retention settings are invalid.", 400)
	}
	if next.OperationsDays < 1 || next.OperationsDays > 3650 || next.RunsDays < 1 || next.RunsDays > 3650 || next.ArtifactsDays < 1 || next.ArtifactsDays > 3650 {
		return nil, fail("validation_error", "Retention days must be between 1 and 3650.", 400)
	}

	w.pruneMu.Lock()
	defer w.pruneMu.Unlock()
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	err := w.store.Transaction(func(tx *store.Tx) error {
		var settings domain.WorkspaceSettings
		found, err := tx.Get("settings", "default", &settings)
		if err != nil || (found && !validSessionLimit(settings.MaxSessions)) {
			return settingsUnavailable()
		}
		if !found {
			settings = defaults()
		} else {
			settings = normalizeWorkspaceSettings(settings)
		}
		settings.Retention = next
		if err := tx.Set("settings", "default", settings, nil); err != nil {
			return err
		}
		state, err := w.retentionStateInTx(tx)
		if err != nil {
			return err
		}
		state.PolicyRevision++
		return tx.Set("retention-state", "default", state, nil)
	})
	if err != nil {
		return nil, err
	}
	return &next, nil
}

func evaluateRetentionInTx(tx *store.Tx, cutoffNow time.Time, policy domain.RetentionSettings, policyRev int64) (*retentionEval, error) {
	policy = normalizeWorkspaceSettings(domain.WorkspaceSettings{Retention: policy}).Retention
	cutoffUTC := cutoffNow.UTC()
	opCutoff := cutoffUTC.Add(-time.Duration(policy.OperationsDays) * 24 * time.Hour)
	runCutoff := cutoffUTC.Add(-time.Duration(policy.RunsDays) * 24 * time.Hour)
	artCutoff := cutoffUTC.Add(-time.Duration(policy.ArtifactsDays) * 24 * time.Hour)

	var sessions []domain.Session
	if err := tx.Sessions(&sessions); err != nil {
		return nil, err
	}
	var tasks []domain.Task
	if err := tx.List("task", &tasks); err != nil {
		return nil, err
	}
	var rawTaskRevs []json.RawMessage
	if err := tx.List("task-revision", &rawTaskRevs); err != nil {
		return nil, err
	}
	var runs []domain.Run
	if err := tx.List("run", &runs); err != nil {
		return nil, err
	}
	var collections []domain.Collection
	if err := tx.List("collection", &collections); err != nil {
		return nil, err
	}
	var checkpoints []domain.Checkpoint
	if err := tx.List("checkpoint", &checkpoints); err != nil {
		return nil, err
	}
	var proposals []domain.Proposal
	if err := tx.List("proposal", &proposals); err != nil {
		return nil, err
	}
	var artifacts []domain.Artifact
	if err := tx.List("artifact", &artifacts); err != nil {
		return nil, err
	}
	var reconciliations []domain.Reconciliation
	if err := tx.List("reconciliation", &reconciliations); err != nil {
		return nil, err
	}
	operations, err := tx.ListAllOperations()
	if err != nil {
		return nil, err
	}

	resolvedAttention := map[string]map[int]bool{}
	reconciledTarget := map[string]string{}
	for _, rec := range reconciliations {
		if resolvedAttention[rec.ItemID] == nil {
			resolvedAttention[rec.ItemID] = map[int]bool{}
		}
		resolvedAttention[rec.ItemID][rec.Revision] = true
		key := rec.Kind + ":" + rec.TargetID
		if cur, ok := reconciledTarget[key]; !ok || rec.At > cur {
			reconciledTarget[key] = rec.At
		}
	}

	activeSessions := map[string]bool{}
	for _, s := range sessions {
		if reserved(s) || s.Recording {
			activeSessions[s.ID] = true
		}
	}

	keptOps := map[string]string{}
	keptRuns := map[string]string{}
	keptArtifacts := map[string]string{}

	unresolvedProposals := map[string]bool{}
	for _, pr := range proposals {
		if pr.Status == "pending" || pr.Status == "executing" || pr.Status == "uncertain" {
			unresolvedProposals[pr.ID] = true
			keptOps[pr.ID] = "unresolved_proposal"
			if pr.SessionID != "" {
				activeSessions[pr.SessionID] = true
			}
		}
		if pr.Status == "uncertain" && !resolvedAttention["proposal:"+pr.ID][attentionRevision(pr)] {
			unresolvedProposals[pr.ID] = true
			keptOps[pr.ID] = "attention"
			if pr.SessionID != "" {
				activeSessions[pr.SessionID] = true
			}
		}
	}

	colExists := make(map[string]bool, len(collections))
	for _, col := range collections {
		colExists[col.ID] = true
	}
	cpExists := make(map[string]bool, len(checkpoints))
	for _, cp := range checkpoints {
		cpExists[cp.ID] = true
	}
	existingTasks := make(map[string]bool, len(tasks))
	acceptedRuns := map[string]bool{}
	taskBindingRuns := map[string]bool{}
	for _, t := range tasks {
		existingTasks[t.ID] = true
		if t.AcceptedRunID != "" {
			acceptedRuns[t.AcceptedRunID] = true
		}
		for _, b := range t.Config.Source.Bindings {
			if b.Value.Kind == "record" && b.Value.RunID != "" {
				taskBindingRuns[b.Value.RunID] = true
			}
		}
	}
	for _, rawRev := range rawTaskRevs {
		var rev struct {
			ID     string `json:"id"`
			Config struct {
				Source struct {
					Bindings []domain.FieldBinding `json:"bindings"`
				} `json:"source"`
			} `json:"config"`
		}
		if json.Unmarshal(rawRev, &rev) == nil && existingTasks[rev.ID] {
			for _, b := range rev.Config.Source.Bindings {
				if b.Value.Kind == "record" && b.Value.RunID != "" {
					taskBindingRuns[b.Value.RunID] = true
				}
			}
		}
	}

	unresolvedRuns := map[string]bool{}
	runMap := make(map[string]domain.Run, len(runs))
	for _, r := range runs {
		runMap[r.ID] = r
		if r.Status == domain.RunWaitingHuman || r.Status == domain.RunUncertain || (r.Status == domain.RunPaused && r.Attention != nil && r.Attention.ResolvedAt == "") {
			if !resolvedAttention["run:"+r.ID][runAttentionRevision(r)] {
				unresolvedRuns[r.ID] = true
			}
		}
	}

	runArtifacts := map[string][]domain.Artifact{}
	artifactsByID := make(map[string]domain.Artifact, len(artifacts))
	artifactPaths := make(map[string]string, len(artifacts))
	for _, a := range artifacts {
		artifactsByID[a.ID] = a
		if a.Kind == domain.CaptureArtifactKind && (a.Owner == nil || a.Owner.Kind != "run") {
			keptArtifacts[a.ID] = "explicit_export"
		}
		var p string
		if found, err := tx.Get("artifact-path", a.ID, &p); err != nil {
			return nil, err
		} else if found && strings.TrimSpace(p) != "" {
			artifactPaths[a.ID] = p
		}
		if a.Owner != nil {
			switch a.Owner.Kind {
			case "run":
				runArtifacts[a.Owner.ID] = append(runArtifacts[a.Owner.ID], a)
			case "collection":
				if colExists[a.Owner.ID] {
					keptArtifacts[a.ID] = "referenced_by_collection"
				}
			case "checkpoint":
				if cpExists[a.Owner.ID] {
					keptArtifacts[a.ID] = "referenced_by_checkpoint"
				}
			case "session":
				if activeSessions[a.Owner.ID] {
					keptArtifacts[a.ID] = "active_session"
				}
			}
		}
		if keptArtifacts[a.ID] == "" {
			if createdAt, ok := parseRetentionTime(a.CreatedAt); !ok {
				keptArtifacts[a.ID] = "unsettled"
			} else if !createdAt.Before(artCutoff) {
				keptArtifacts[a.ID] = "within_retention"
			}
		}
	}

	for _, r := range runs {
		switch {
		case !r.Status.Terminal():
			keptRuns[r.ID] = "active_run"
		case r.CleanupPending:
			keptRuns[r.ID] = "cleanup_pending"
		case r.SessionID != "" && activeSessions[r.SessionID]:
			keptRuns[r.ID] = "active_session"
		case unresolvedRuns[r.ID]:
			keptRuns[r.ID] = "attention"
		case r.Status == domain.RunUncertain && reconciledTarget["run:"+r.ID] == "":
			keptRuns[r.ID] = "unresolved_uncertain"
		case acceptedRuns[r.ID]:
			keptRuns[r.ID] = "accepted_baseline"
		case taskBindingRuns[r.ID]:
			keptRuns[r.ID] = "referenced_by_binding"
		default:
			finishedAt, ok := parseRetentionTime(r.FinishedAt)
			if !ok {
				keptRuns[r.ID] = "unsettled"
			} else if !finishedAt.Before(runCutoff) {
				keptRuns[r.ID] = "within_retention"
			} else {
				checkArt := func(artID string) bool {
					if reason := keptArtifacts[artID]; reason != "" {
						if reason == "within_retention" {
							reason = "artifacts_retained"
						}
						keptRuns[r.ID] = reason
						return true
					}
					return false
				}
				protected := false
				for _, a := range runArtifacts[r.ID] {
					if checkArt(a.ID) {
						protected = true
						break
					}
				}
				if !protected {
					for _, artID := range r.Result.ArtifactIDs {
						if _, ok := artifactsByID[artID]; ok && checkArt(artID) {
							break
						}
					}
				}
			}
		}
	}

	// Transitively protect source Runs bound/repeated by any retained Run and protect all artifacts owned/referenced by retained Runs.
	changed := true
	for changed {
		changed = false
		for runID := range keptRuns {
			r, ok := runMap[runID]
			if !ok {
				continue
			}
			if r.RepeatOfRunID != "" && keptRuns[r.RepeatOfRunID] == "" {
				if _, exists := runMap[r.RepeatOfRunID]; exists {
					keptRuns[r.RepeatOfRunID] = "referenced_by_retained_run"
					changed = true
				}
			}
			for _, b := range r.Config.Source.Bindings {
				if b.Value.Kind == "record" && b.Value.RunID != "" && keptRuns[b.Value.RunID] == "" {
					if _, exists := runMap[b.Value.RunID]; exists {
						keptRuns[b.Value.RunID] = "referenced_by_retained_run"
						changed = true
					}
				}
			}
		}
	}
	for runID := range keptRuns {
		for _, a := range runArtifacts[runID] {
			if keptArtifacts[a.ID] == "" {
				keptArtifacts[a.ID] = "referenced_by_retained_run"
			}
		}
		if r, ok := runMap[runID]; ok {
			for _, artID := range r.Result.ArtifactIDs {
				if _, exists := artifactsByID[artID]; exists && keptArtifacts[artID] == "" {
					keptArtifacts[artID] = "referenced_by_retained_run"
				}
			}
		}
	}

	// Operations eligibility
	for _, op := range operations {
		if keptOps[op.ID] != "" {
			continue
		}
		if op.Status != "succeeded" && op.Status != "failed" {
			if op.Status == "uncertain" {
				if reconciledTarget["operation:"+op.ID] == "" || !resolvedAttention["operation:"+op.ID][attentionRevision(op)] {
					keptOps[op.ID] = "unresolved_uncertain"
					continue
				}
			} else {
				keptOps[op.ID] = "in_progress"
				continue
			}
		}
		if op.SessionID != nil && activeSessions[*op.SessionID] {
			keptOps[op.ID] = "active_session"
			continue
		}
		settledAt, ok := operationSettledTime(op, reconciledTarget["operation:"+op.ID])
		if !ok {
			keptOps[op.ID] = "unsettled"
			continue
		}
		if !settledAt.Before(opCutoff) {
			keptOps[op.ID] = "within_retention"
			continue
		}
	}

	eval := &retentionEval{
		Policy:         policy,
		PolicyRevision: policyRev,
		CutoffAt:       cutoffUTC,
		KeptOps:        keptOps,
		KeptRuns:       keptRuns,
		KeptArtifacts:  keptArtifacts,
		RunArtifacts:   runArtifacts,
		ArtifactsByID:  artifactsByID,
		ArtifactPaths:  artifactPaths,
	}

	var opTimes, runTimes, artTimes []string
	for _, op := range operations {
		if keptOps[op.ID] == "" {
			eval.EligibleOps = append(eval.EligibleOps, op.ID)
			if ts, ok := operationSettledTime(op, reconciledTarget["operation:"+op.ID]); ok {
				opTimes = append(opTimes, ts.Format("2006-01-02T15:04:05.000Z"))
			}
		}
	}
	for _, r := range runs {
		if keptRuns[r.ID] == "" {
			eval.EligibleRuns = append(eval.EligibleRuns, r.ID)
			runTimes = append(runTimes, r.FinishedAt)
		}
	}
	for _, a := range artifacts {
		if keptArtifacts[a.ID] == "" {
			eval.EligibleArtifacts = append(eval.EligibleArtifacts, a.ID)
			artTimes = append(artTimes, a.CreatedAt)
		}
	}

	buckets := map[string]int{}
	addProtected := func(kind, reason string) {
		buckets[kind+"\x00"+reason]++
	}
	for _, op := range operations {
		if r := keptOps[op.ID]; r != "" {
			addProtected("operation", r)
		}
	}
	for _, r := range runs {
		if reason := keptRuns[r.ID]; reason != "" {
			addProtected("run", reason)
		}
	}
	for _, a := range artifacts {
		if reason := keptArtifacts[a.ID]; reason != "" {
			addProtected("artifact", reason)
		}
	}

	protectedList := make([]domain.RetentionProtectedBucket, 0, len(buckets))
	for k, cnt := range buckets {
		kind, reason, _ := strings.Cut(k, "\x00")
		protectedList = append(protectedList, domain.RetentionProtectedBucket{Kind: kind, Reason: reason, Count: cnt})
	}
	sort.Slice(protectedList, func(i, j int) bool {
		if protectedList[i].Kind != protectedList[j].Kind {
			return protectedList[i].Kind < protectedList[j].Kind
		}
		return protectedList[i].Reason < protectedList[j].Reason
	})

	summarizeKind := func(times []string, cutoff time.Time) domain.RetentionKindPreview {
		kp := domain.RetentionKindPreview{
			EligibleCount: len(times),
			CutoffAt:      cutoff.UTC().Format("2006-01-02T15:04:05.000Z"),
		}
		if len(times) > 0 {
			sort.Strings(times)
			kp.OldestAt = times[0]
			kp.NewestAt = times[len(times)-1]
		}
		return kp
	}

	eval.Preview = domain.RetentionPreview{
		CutoffAt:       cutoffUTC.Format("2006-01-02T15:04:05.000Z"),
		PolicyRevision: policyRev,
		Policy:         policy,
		Operations:     summarizeKind(opTimes, opCutoff),
		Runs:           summarizeKind(runTimes, runCutoff),
		Artifacts:      summarizeKind(artTimes, artCutoff),
		Protected:      protectedList,
	}
	return eval, nil
}

func (w *Workspace) previewRetention(_ domain.Command, _ domain.Principal) (*domain.RetentionPreview, error) {
	w.pruneMu.Lock()
	defer w.pruneMu.Unlock()
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	w.collectionMu.Lock()
	defer w.collectionMu.Unlock()

	var preview domain.RetentionPreview
	err := w.store.Transaction(func(tx *store.Tx) error {
		var settings domain.WorkspaceSettings
		found, err := tx.Get("settings", "default", &settings)
		if err != nil {
			return err
		}
		if !found {
			settings = defaults()
		} else {
			settings = normalizeWorkspaceSettings(settings)
		}
		state, err := w.retentionStateInTx(tx)
		if err != nil {
			return err
		}
		eval, err := evaluateRetentionInTx(tx, w.nowTime(), settings.Retention, state.PolicyRevision)
		if err != nil {
			return err
		}
		eval.Preview.PreviewID = newID()
		preview = eval.Preview
		doc := retentionPreviewDoc{
			Preview:    preview,
			Operations: eval.EligibleOps,
			Runs:       eval.EligibleRuns,
			Artifacts:  eval.EligibleArtifacts,
		}
		if err := tx.Set("retention-preview", preview.PreviewID, doc, nil); err != nil {
			return err
		}
		// Keep preview storage bounded to the newest 64 previews.
		var allPreviews []retentionPreviewDoc
		if err := tx.List("retention-preview", &allPreviews); err == nil && len(allPreviews) > 64 {
			sort.Slice(allPreviews, func(i, j int) bool {
				return allPreviews[i].Preview.CutoffAt > allPreviews[j].Preview.CutoffAt
			})
			for _, old := range allPreviews[64:] {
				_ = tx.Remove("retention-preview", old.Preview.PreviewID)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &preview, nil
}

func pruneRequestKey(p domain.Principal, reqID string) string {
	return "retention:" + hash([]byte(p.CredentialID+"\x00"+p.Kind+"\x00"+p.ID)) + ":" + reqID
}

func pruneRequestFingerprint(previewID string) string {
	sum := sha256.Sum256(canonicalJSON(map[string]string{"type": "retention.prune", "previewId": previewID}))
	return "v1:" + hex.EncodeToString(sum[:])
}

func (w *Workspace) pruneRetention(ctx context.Context, c domain.Command, p domain.Principal) (*domain.RetentionPrune, error) {
	reqKey := pruneRequestKey(p, c.RequestID)
	reqHash := pruneRequestFingerprint(c.PreviewID)

	w.pruneMu.Lock()
	defer w.pruneMu.Unlock()

	if oldHash, raw, found, err := w.store.Request(reqKey); err != nil {
		return nil, err
	} else if found {
		if oldHash != reqHash {
			return nil, fail("request_conflict", "Use a new request ID for a different retention prune.", 409)
		}
		var meta struct {
			PrunedAt string `json:"prunedAt"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.PrunedAt != "" {
			return nil, fail("replay_expired", "This request receipt expired under workspace retention. Inspect current state before retrying.", 409)
		}
		var saved domain.RetentionPrune
		if err := json.Unmarshal(raw, &saved); err != nil {
			return nil, err
		}
		return &saved, nil
	}

	var activePlan retentionPlanDoc
	var previewDoc retentionPreviewDoc
	var settings domain.WorkspaceSettings
	var state retentionRuntimeState
	resumingActive := false

	w.runMu.Lock()
	w.lifecycleMu.Lock()
	w.collectionMu.Lock()
	err := w.store.Transaction(func(tx *store.Tx) error {
		if hasActive, e := tx.Get("retention-plan", "active", &activePlan); e != nil {
			return e
		} else if hasActive {
			if activePlan.RequestKey == reqKey && activePlan.RequestHash == reqHash {
				resumingActive = true
				return nil
			}
			return fail("prune_in_progress", "A workspace retention prune is already running or resuming.", 409)
		}
		found, e := tx.Get("retention-preview", c.PreviewID, &previewDoc)
		if e != nil {
			return e
		}
		if !found {
			return fail("preview_not_found", "Generate a fresh retention preview before pruning.", 404)
		}
		hasSettings, e := tx.Get("settings", "default", &settings)
		if e != nil {
			return e
		}
		if !hasSettings {
			settings = defaults()
		} else {
			settings = normalizeWorkspaceSettings(settings)
		}
		state, e = w.retentionStateInTx(tx)
		if e != nil {
			return e
		}
		if previewDoc.Preview.PolicyRevision != state.PolicyRevision {
			return fail("preview_stale", "Retention settings changed since this preview. Refresh the preview before pruning.", 409)
		}
		op := domain.Operation{
			ID:        newID(),
			Actor:     p.ID,
			Type:      "retention.prune",
			Summary:   "Workspace retention prune",
			Status:    "running",
			CreatedAt: now(),
		}
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		activePlan = retentionPlanDoc{
			ID:                 "active",
			OperationID:        op.ID,
			PreviewID:          c.PreviewID,
			RequestKey:         reqKey,
			RequestHash:        reqHash,
			Actor:              p.ID,
			CutoffAt:           previewDoc.Preview.CutoffAt,
			PolicyRevision:     previewDoc.Preview.PolicyRevision,
			Policy:             previewDoc.Preview.Policy,
			RemainingOps:       slices.Clone(previewDoc.Operations),
			RemainingRuns:      slices.Clone(previewDoc.Runs),
			RemainingArtifacts: slices.Clone(previewDoc.Artifacts),
		}
		if e := tx.Set("retention-plan", "active", activePlan, nil); e != nil {
			return e
		}
		return tx.Remove("retention-preview", c.PreviewID)
	})
	w.collectionMu.Unlock()
	w.lifecycleMu.Unlock()
	w.runMu.Unlock()
	if err != nil {
		return nil, err
	}

	if !resumingActive {
		w.publishOperation(domain.Operation{ID: activePlan.OperationID, Actor: p.ID, Type: "retention.prune", Summary: "Workspace retention prune", Status: "running", CreatedAt: now()})
	}
	return w.executePrunePlan(context.WithoutCancel(ctx), activePlan)
}

func (w *Workspace) executePrunePlan(ctx context.Context, plan retentionPlanDoc) (*domain.RetentionPrune, error) {
	cutoff, ok := parseRetentionTime(plan.CutoffAt)
	if !ok {
		cutoff = w.nowTime().UTC()
	}

	for len(plan.RemainingOps) > 0 || len(plan.RemainingRuns) > 0 || len(plan.RemainingArtifacts) > 0 {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var pendingDeletes []pendingFileDelete
		w.runMu.Lock()
		w.lifecycleMu.Lock()
		w.collectionMu.Lock()
		err := w.store.Transaction(func(tx *store.Tx) error {
			// Reload plan inside TX to ensure idempotent step transitions.
			var curPlan retentionPlanDoc
			found, e := tx.Get("retention-plan", "active", &curPlan)
			if e != nil {
				return e
			}
			if !found {
				plan.RemainingOps, plan.RemainingRuns, plan.RemainingArtifacts = nil, nil, nil
				return nil
			}
			plan = curPlan

			state, e := w.retentionStateInTx(tx)
			if e != nil {
				return e
			}
			eval, e := evaluateRetentionInTx(tx, cutoff, plan.Policy, state.PolicyRevision)
			if e != nil {
				return e
			}
			eligibleOpSet := make(map[string]bool, len(eval.EligibleOps))
			for _, id := range eval.EligibleOps {
				eligibleOpSet[id] = true
			}
			eligibleRunSet := make(map[string]bool, len(eval.EligibleRuns))
			for _, id := range eval.EligibleRuns {
				eligibleRunSet[id] = true
			}
			eligibleArtSet := make(map[string]bool, len(eval.EligibleArtifacts))
			for _, id := range eval.EligibleArtifacts {
				eligibleArtSet[id] = true
			}

			ts := now()
			switch {
			case len(plan.RemainingRuns) > 0:
				n := min(len(plan.RemainingRuns), retentionBatchSize)
				batch := plan.RemainingRuns[:n]
				plan.RemainingRuns = plan.RemainingRuns[n:]
				ownedRemoved := map[string]bool{}
				for _, runID := range batch {
					var r domain.Run
					exists, e := tx.Get("run", runID, &r)
					if e != nil {
						return e
					}
					if !exists {
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "run", ID: runID, Reason: "removed_concurrently"})
						continue
					}
					if !eligibleRunSet[runID] {
						reason := eval.KeptRuns[runID]
						if reason == "" {
							reason = "protected"
						}
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "run", ID: runID, Reason: reason})
						continue
					}
					kept, e := tx.MarkRequestsPrunedForRun(runID, store.RequestTombstone{
						Command:     "run.start",
						OutcomeCode: string(r.Status),
						PrunedAt:    ts,
					})
					if e != nil {
						return e
					}
					plan.TombstonesKept += kept
					for _, a := range eval.RunArtifacts[runID] {
						ak, e := tx.MarkRequestsPrunedForArtifact(a.ID, store.RequestTombstone{
							Command:     "run.export",
							OutcomeCode: "pruned",
							PrunedAt:    ts,
						})
						if e != nil {
							return e
						}
						plan.TombstonesKept += ak
						if p := eval.ArtifactPaths[a.ID]; p != "" {
							pendingDeletes = append(pendingDeletes, pendingFileDelete{ID: newID(), Path: p})
						}
						if e := tx.Remove("artifact", a.ID); e != nil {
							return e
						}
						if e := tx.Remove("artifact-path", a.ID); e != nil {
							return e
						}
						plan.Deleted.Artifacts++
						ownedRemoved[a.ID] = true
					}
					if e := tx.RemoveRunData(runID); e != nil {
						return e
					}
					if e := tx.Remove("run", runID); e != nil {
						return e
					}
					plan.Deleted.Runs++
				}
				if len(ownedRemoved) > 0 {
					plan.RemainingArtifacts = slices.DeleteFunc(plan.RemainingArtifacts, func(id string) bool { return ownedRemoved[id] })
				}

			case len(plan.RemainingArtifacts) > 0:
				n := min(len(plan.RemainingArtifacts), retentionBatchSize)
				batch := plan.RemainingArtifacts[:n]
				plan.RemainingArtifacts = plan.RemainingArtifacts[n:]
				for _, artID := range batch {
					a, exists := eval.ArtifactsByID[artID]
					if !exists {
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "artifact", ID: artID, Reason: "removed_concurrently"})
						continue
					}
					if !eligibleArtSet[artID] {
						reason := eval.KeptArtifacts[artID]
						if reason == "" {
							reason = "protected"
						}
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "artifact", ID: artID, Reason: reason})
						continue
					}
					if a.Owner != nil && a.Owner.Kind == "run" {
						// Run deletion should already have removed run-owned artifacts if eligible.
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "artifact", ID: artID, Reason: "referenced_by_retained_run"})
						continue
					}
					kept, e := tx.MarkRequestsPrunedForArtifact(artID, store.RequestTombstone{
						Command:     a.Kind,
						OutcomeCode: "pruned",
						PrunedAt:    ts,
					})
					if e != nil {
						return e
					}
					plan.TombstonesKept += kept
					if p := eval.ArtifactPaths[artID]; p != "" {
						pendingDeletes = append(pendingDeletes, pendingFileDelete{ID: newID(), Path: p})
					}
					if e := tx.Remove("artifact", artID); e != nil {
						return e
					}
					if e := tx.Remove("artifact-path", artID); e != nil {
						return e
					}
					plan.Deleted.Artifacts++
				}

			case len(plan.RemainingOps) > 0:
				// Bound each write transaction and recheck protection before the next batch.
				n := min(len(plan.RemainingOps), retentionBatchSize)
				batch := plan.RemainingOps[:n]
				plan.RemainingOps = plan.RemainingOps[n:]
				for _, opID := range batch {
					var op domain.Operation
					exists, e := tx.Get("operation", opID, &op)
					if e != nil {
						return e
					}
					if !exists {
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "operation", ID: opID, Reason: "removed_concurrently"})
						continue
					}
					if !eligibleOpSet[opID] {
						reason := eval.KeptOps[opID]
						if reason == "" {
							reason = "protected"
						}
						appendRetentionSkipped(&plan, domain.RetentionSkippedItem{Kind: "operation", ID: opID, Reason: reason})
						continue
					}
					var pr domain.Proposal
					if hasProp, e := tx.Get("proposal", opID, &pr); e != nil {
						return e
					} else if hasProp {
						if e := tx.Set("pruned-operation", opID, ts, nil); e != nil {
							return e
						}
					}
					kept, e := tx.MarkRequestsPrunedForOperation(opID, store.RequestTombstone{
						Command:     op.Type,
						Client:      op.Actor,
						OutcomeCode: op.Status,
						PrunedAt:    ts,
					})
					if e != nil {
						return e
					}
					plan.TombstonesKept += kept
					if e := tx.Remove("act-outcome", opID); e != nil {
						return e
					}
					if e := tx.Remove("operation", opID); e != nil {
						return e
					}
					plan.Deleted.Operations++
				}
			}

			if err := queuePendingDeletesInTx(tx, pendingDeletes...); err != nil {
				return err
			}
			return tx.Set("retention-plan", "active", plan, nil)
		})
		w.collectionMu.Unlock()
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		if err != nil {
			return nil, err
		}
		if len(pendingDeletes) > 0 {
			if err := w.flushPendingDeletes(pendingDeletes); err != nil {
				log.Printf("retention file delete deferred: %s", domain.RedactText(err.Error()))
			}
		}
	}

	result := domain.RetentionPrune{
		PreviewID:      plan.PreviewID,
		OperationID:    plan.OperationID,
		CutoffAt:       plan.CutoffAt,
		PolicyRevision: plan.PolicyRevision,
		Deleted:        plan.Deleted,
		Skipped:        plan.Skipped,
		TombstonesKept: plan.TombstonesKept,
	}

	var settledOp domain.Operation
	w.lifecycleMu.Lock()
	err := w.store.Transaction(func(tx *store.Tx) error {
		var op domain.Operation
		if found, e := tx.Get("operation", plan.OperationID, &op); e != nil {
			return e
		} else if !found {
			op = domain.Operation{
				ID:        plan.OperationID,
				Actor:     plan.Actor,
				Type:      "retention.prune",
				Summary:   "Workspace retention prune",
				CreatedAt: now(),
			}
		}
		op.Status = "succeeded"
		op.CompletedAt = new(now())
		op.Detail = new(fmt.Sprintf("Pruned %d operations, %d Runs, and %d artifacts (%d protected/skipped, %d replay tombstones preserved).",
			result.Deleted.Operations, result.Deleted.Runs, result.Deleted.Artifacts, len(result.Skipped), result.TombstonesKept))
		settledOp = op
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if plan.RequestKey != "" {
			if e := tx.SaveRequest(plan.RequestKey, plan.RequestHash, result); e != nil {
				return e
			}
		}
		if plan.Scheduled {
			st, e := w.retentionStateInTx(tx)
			if e != nil {
				return e
			}
			st.LastAutoPrunedAt = w.nowTime().UTC().Format("2006-01-02T15:04:05.000Z")
			if e := tx.Set("retention-state", "default", st, nil); e != nil {
				return e
			}
		}
		return tx.Remove("retention-plan", "active")
	})
	w.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}
	w.publishOperation(settledOp)
	if plan.Scheduled && (result.Deleted.Operations+result.Deleted.Runs+result.Deleted.Artifacts > 0) {
		w.publishCommandCommitted(domain.Command{Type: "retention.prune"}, domain.CommandData{RetentionPrune: &result})
	}
	return &result, nil
}

func (w *Workspace) resumePendingPrunes(ctx context.Context) error {
	w.pruneMu.Lock()
	defer w.pruneMu.Unlock()
	var plan retentionPlanDoc
	found, err := w.store.Get("retention-plan", "active", &plan)
	if err != nil || !found {
		return err
	}
	_, err = w.executePrunePlan(ctx, plan)
	return err
}

func (w *Workspace) runScheduledRetention(ctx context.Context, at time.Time) error {
	if !w.pruneMu.TryLock() {
		return nil
	}
	defer w.pruneMu.Unlock()

	var plan retentionPlanDoc
	shouldRun := false
	w.runMu.Lock()
	w.lifecycleMu.Lock()
	w.collectionMu.Lock()
	err := w.store.Transaction(func(tx *store.Tx) error {
		if hasActive, e := tx.Get("retention-plan", "active", &plan); e != nil {
			return e
		} else if hasActive {
			shouldRun = true
			return nil
		}
		var settings domain.WorkspaceSettings
		if ok, e := tx.Get("settings", "default", &settings); e != nil {
			return e
		} else if !ok {
			return nil
		} else {
			settings = normalizeWorkspaceSettings(settings)
			if !settings.Retention.Enabled {
				return nil
			}
		}
		st, e := w.retentionStateInTx(tx)
		if e != nil {
			return e
		}
		if last, ok := parseRetentionTime(st.LastAutoPrunedAt); ok && at.Sub(last) < retentionScheduleInterval {
			return nil
		}
		eval, e := evaluateRetentionInTx(tx, at, settings.Retention, st.PolicyRevision)
		if e != nil {
			return e
		}
		if len(eval.EligibleOps) == 0 && len(eval.EligibleRuns) == 0 && len(eval.EligibleArtifacts) == 0 {
			st.LastAutoPrunedAt = at.UTC().Format("2006-01-02T15:04:05.000Z")
			return tx.Set("retention-state", "default", st, nil)
		}
		op := domain.Operation{
			ID:        newID(),
			Actor:     "retention-scheduler",
			Type:      "retention.prune",
			Summary:   "Scheduled workspace retention prune",
			Status:    "running",
			CreatedAt: at.UTC().Format("2006-01-02T15:04:05.000Z"),
		}
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		plan = retentionPlanDoc{
			ID:                 "active",
			OperationID:        op.ID,
			Actor:              op.Actor,
			CutoffAt:           eval.Preview.CutoffAt,
			PolicyRevision:     st.PolicyRevision,
			Policy:             settings.Retention,
			RemainingOps:       eval.EligibleOps,
			RemainingRuns:      eval.EligibleRuns,
			RemainingArtifacts: eval.EligibleArtifacts,
			Scheduled:          true,
		}
		if e := tx.Set("retention-plan", "active", plan, nil); e != nil {
			return e
		}
		shouldRun = true
		return nil
	})
	w.collectionMu.Unlock()
	w.lifecycleMu.Unlock()
	w.runMu.Unlock()
	if err != nil || !shouldRun {
		return err
	}
	w.publishOperation(domain.Operation{ID: plan.OperationID, Actor: plan.Actor, Type: "retention.prune", Summary: "Scheduled workspace retention prune", Status: "running", CreatedAt: plan.CutoffAt})
	_, err = w.executePrunePlan(ctx, plan)
	return err
}
