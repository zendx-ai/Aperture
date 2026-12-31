package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func openRetentionWorkspace(t *testing.T, baseNow time.Time) (*Workspace, string) {
	t.Helper()
	dir := t.TempDir()
	ws, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	nowVal := baseNow.UTC()
	ws.clock = func() time.Time { return nowVal }
	t.Cleanup(func() { _ = ws.Close() })
	return ws, dir
}

type retentionFakeBrowser struct {
	domain.UnimplementedWave3Runtime
	actCalls int
}

func (f *retentionFakeBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	v := "test"
	return []domain.EngineStatus{{ID: "chromium", Name: "Chromium", Available: true, Version: &v}}, nil
}
func (f *retentionFakeBrowser) Launch(_ context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	v := "test"
	pid := "p1"
	return domain.RuntimeSessionInfo{Version: v, Pages: []domain.PageInfo{{ID: pid, Title: "Test", URL: "https://example.test", Revision: 1}}, ActivePageID: &pid, Metrics: domain.SessionMetrics{MemorySource: "unavailable"}}, nil
}
func (f *retentionFakeBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (f *retentionFakeBrowser) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	v := "test"
	pid := "p1"
	return domain.RuntimeSessionInfo{Version: v, Pages: []domain.PageInfo{{ID: pid, Title: "Test", URL: "https://example.test", Revision: 1}}, ActivePageID: &pid, Metrics: domain.SessionMetrics{MemorySource: "unavailable"}}, nil
}
func (f *retentionFakeBrowser) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, nil
}
func (f *retentionFakeBrowser) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "p1", Title: "Test", URL: "https://example.test", Revision: 1}, nil
}
func (f *retentionFakeBrowser) Evaluate(context.Context, string, domain.EvaluateInput) (domain.EvaluationResult, error) {
	return domain.EvaluationResult{Type: "number", Value: json.RawMessage(`1`)}, nil
}
func (f *retentionFakeBrowser) Console(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Items: []domain.DiagnosticEntry{}}, nil
}
func (f *retentionFakeBrowser) Network(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Items: []domain.DiagnosticEntry{}}, nil
}
func (f *retentionFakeBrowser) Downloads(context.Context, string) ([]domain.Download, error) {
	return nil, nil
}
func (f *retentionFakeBrowser) RespondDialog(context.Context, string, domain.DialogResponse) error {
	return nil
}
func (f *retentionFakeBrowser) CDPEndpoint(context.Context, string) (string, error) {
	return "", domain.ErrNotImplemented
}
func (f *retentionFakeBrowser) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return "digest", nil
}
func (f *retentionFakeBrowser) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	f.actCalls++
	return nil
}
func (f *retentionFakeBrowser) Extract(context.Context, string, domain.ExtractInput) (domain.Extraction, error) {
	return domain.Extraction{}, nil
}
func (f *retentionFakeBrowser) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{}, nil
}
func (f *retentionFakeBrowser) Screenshot(context.Context, string) ([]byte, error) {
	return []byte("png"), nil
}
func (f *retentionFakeBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, nil
}
func (f *retentionFakeBrowser) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{}, nil
}
func (f *retentionFakeBrowser) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{}, nil
}
func (f *retentionFakeBrowser) SetRunScope(context.Context, string, []string) error { return nil }
func (f *retentionFakeBrowser) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (f *retentionFakeBrowser) ConfigureProfileEngine(context.Context, string, domain.ProfileEnginePolicy) error {
	return nil
}
func (f *retentionFakeBrowser) Close() error { return nil }

func TestRetentionDefaultsValidationAndSettingsIsolation(t *testing.T) {
	nowTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ws, _ := openRetentionWorkspace(t, nowTime)
	human := domain.Principal{Kind: "human", ID: "local-user"}
	admin := domain.Principal{Kind: "agent", ID: "admin-cli", CredentialID: "tok_admin"}

	state, err := ws.StateFor(context.Background(), human)
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.Retention.Enabled || state.Settings.Retention.OperationsDays != 90 || state.Settings.Retention.RunsDays != 180 || state.Settings.Retention.ArtifactsDays != 90 {
		t.Fatalf("unexpected default retention settings: %+v", state.Settings.Retention)
	}

	// settings.update rejects retention payloads; retention.update owns them exclusively.
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:  "settings.update",
		Input: json.RawMessage(`{"retention":{"enabled":true,"operationsDays":30,"runsDays":60,"artifactsDays":30}}`),
	}, human); err == nil || asError(err).Code != "validation_error" {
		t.Fatalf("expected validation_error on settings.update retention, got %v", err)
	}

	// Reject out-of-range days.
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:  "retention.update",
		Input: json.RawMessage(`{"enabled":true,"operationsDays":0,"runsDays":10,"artifactsDays":10}`),
	}, admin); err == nil {
		t.Fatal("expected error for zero retention days")
	}

	res, err := ws.Execute(context.Background(), domain.Command{
		Type:  "retention.update",
		Input: json.RawMessage(`{"enabled":true,"operationsDays":30,"runsDays":60,"artifactsDays":45}`),
	}, admin)
	if err != nil {
		t.Fatalf("retention.update failed: %v", err)
	}
	if res.Data.Retention == nil || !res.Data.Retention.Enabled || res.Data.Retention.OperationsDays != 30 {
		t.Fatalf("unexpected retention.update result: %+v", res.Data.Retention)
	}
}

func TestRetentionPreviewPrunePrecedenceReplayAndProtections(t *testing.T) {
	baseNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ws, dataDir := openRetentionWorkspace(t, baseNow)
	human := domain.Principal{Kind: "human", ID: "local-user"}
	admin := domain.Principal{Kind: "agent", ID: "admin-cli", CredentialID: "tok_admin"}

	ts := func(daysAgo int) string {
		return baseNow.Add(-time.Duration(daysAgo)*24*time.Hour - time.Hour).Format("2006-01-02T15:04:05.000Z")
	}

	// Populate profile, stopped session, tasks, runs (uncertain, accepted, precedence, transitive binding), operations & artifacts.
	pRes, err := ws.Execute(context.Background(), domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"Retention Profile","engine":"chromium","startUrl":"https://example.test"}`),
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	profileID := pRes.Data.Profile.ID
	stoppedSessID := "ses_stopped"
	if err := ws.store.SaveSession(stoppedSessID, profileID, "stopped", domain.Session{
		ID: stoppedSessID, ProfileID: profileID, Engine: "chromium", Status: "stopped", Control: "human",
		StartedAt: ts(200), StoppedAt: new(ts(199)), Generation: 1, Metrics: defaultMetrics(),
	}, new("")); err != nil {
		t.Fatal(err)
	}

	// Replayable act operation aged 100 days (>90d) so pruning must keep request tombstone!
	_, err = ws.Execute(context.Background(), domain.Command{
		Type:      "session.act",
		SessionID: stoppedSessID,
		RequestID: "req-aged-act",
		Action:    &domain.BrowserAction{Type: "click", Selector: "#btn"},
	}, human)
	if err == nil {
		t.Fatal("expected session_not_running pre-dispatch rejection")
	}
	agedOpID := asError(err).OperationID
	if agedOpID == "" {
		t.Fatal("expected operationId from failed act")
	}

	// Create Run A (250d, source for retained Run B -> transitively protected!),
	// Run B (5d, kept within 180d, binds Run A),
	// Run C (200d, terminal uncertain unresolved -> protected!),
	// Run D (200d, accepted baseline -> protected!),
	// Run E (200d, owns recent 5d artifact -> protected by artifact precedence!),
	// Run F (200d, owns 120d artifact -> BOTH Run F and artifact F pruned!),
	// Standalone Artifact S_old (120d -> pruned), Standalone Artifact S_young (10d -> kept).
	makeRun := func(id, taskID string, status domain.RunStatus, daysOld int, bindRunID string) domain.Run {
		cfg := domain.TaskConfig{
			ProfileID:      profileID,
			Source:         domain.SourceSpec{URL: "https://example.test"},
			AllowedOrigins: []string{"https://example.test"},
		}
		if bindRunID != "" {
			cfg.Source.Bindings = []domain.FieldBinding{{Selector: "#q", Value: domain.ValueRef{Kind: "record", RunID: bindRunID, RecordID: "r1", Field: "f", Digest: "d"}}}
		}
		return domain.Run{
			ID: id, TaskID: taskID, Name: id, Status: status, Epoch: 1, SessionID: stoppedSessID,
			Config: cfg, CreatedAt: ts(daysOld + 1), StartedAt: ts(daysOld + 1), FinishedAt: ts(daysOld),
		}
	}

	artDir := filepath.Join(dataDir, "artifacts")
	if err := os.MkdirAll(artDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeArt := func(id, kind string, owner *domain.ArtifactOwner, daysOld int) {
		filePath := filepath.Join(artDir, id+".txt")
		if err := os.WriteFile(filePath, []byte(id), 0o600); err != nil {
			t.Fatal(err)
		}
		art := domain.Artifact{ID: id, Kind: kind, Name: id + ".txt", ProfileID: &profileID, Owner: owner, MIMEType: "text/plain", Bytes: int64(len(id)), CreatedAt: ts(daysOld)}
		if err := ws.store.Set("artifact", id, art, nil); err != nil {
			t.Fatal(err)
		}
		if err := ws.store.Set("artifact-path", id, filePath, nil); err != nil {
			t.Fatal(err)
		}
	}

	err = ws.store.Transaction(func(tx *store.Tx) error {
		// Age the settled failed act op back 100 days.
		var agedOp domain.Operation
		found, err := tx.Get("operation", agedOpID, &agedOp)
		if err != nil || !found {
			return err
		}
		agedOp.CreatedAt = ts(100)
		agedOp.CompletedAt = new(ts(100))
		if err := tx.Set("operation", agedOpID, agedOp, nil); err != nil {
			return err
		}
		// Add one unresolved uncertain op aged 150 days (must be kept).
		if err := tx.Set("operation", "op_uncertain_old", domain.Operation{
			ID: "op_uncertain_old", SessionID: &stoppedSessID, Actor: "cli", Type: "session.act", Summary: "uncertain", Status: "uncertain", CreatedAt: ts(150), CompletedAt: new(ts(150)),
		}, nil); err != nil {
			return err
		}
		// Add one fresh op aged 10 days (must be kept).
		if err := tx.Set("operation", "op_recent", domain.Operation{
			ID: "op_recent", SessionID: &stoppedSessID, Actor: "cli", Type: "session.act", Summary: "recent", Status: "succeeded", CreatedAt: ts(10), CompletedAt: new(ts(10)),
		}, nil); err != nil {
			return err
		}

		// Task referencing Run D as accepted baseline.
		task := domain.Task{
			ID: "task_1", Name: "Task 1", Revision: 1, AcceptedRunID: "run_accepted",
			Config:    domain.TaskConfig{ProfileID: profileID, Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
			CreatedAt: ts(300), UpdatedAt: ts(300),
		}
		if err := tx.Set("task", task.ID, task, nil); err != nil {
			return err
		}
		for _, r := range []domain.Run{
			makeRun("run_a_bound", "task_1", domain.RunCompleted, 250, ""),
			makeRun("run_b_recent", "task_1", domain.RunCompleted, 5, "run_a_bound"),
			makeRun("run_c_uncertain", "task_1", domain.RunUncertain, 200, ""),
			makeRun("run_accepted", "task_1", domain.RunCompleted, 200, ""),
			makeRun("run_e_prec", "task_1", domain.RunCompleted, 200, ""),
			makeRun("run_f_eligible", "task_1", domain.RunCompleted, 200, ""),
		} {
			if err := tx.Set("run", r.ID, r, nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	writeArt("art_e_young", "run-result", &domain.ArtifactOwner{Kind: "run", ID: "run_e_prec"}, 5)
	writeArt("art_a_bound", "run-result", &domain.ArtifactOwner{Kind: "run", ID: "run_a_bound"}, 250)
	writeArt("art_f_eligible", "run-result", &domain.ArtifactOwner{Kind: "run", ID: "run_f_eligible"}, 120)
	writeArt("art_standalone_old", "screenshot", &domain.ArtifactOwner{Kind: "session", ID: stoppedSessID}, 120)
	writeArt("art_standalone_young", "screenshot", &domain.ArtifactOwner{Kind: "session", ID: stoppedSessID}, 10)

	writeArt("art_public_evidence", domain.CaptureArtifactKind, &domain.ArtifactOwner{Kind: "session", ID: stoppedSessID}, 250)

	// Scheduled retention is OFF by default: runScheduledRetention must do nothing.
	if err := ws.runScheduledRetention(context.Background(), baseNow); err != nil {
		t.Fatal(err)
	}
	if ok, _ := ws.store.Get("run", "run_f_eligible", &domain.Run{}); !ok {
		t.Fatal("scheduled retention ran while disabled by default")
	}

	// Confirmed "Prune now" is allowed even while retention.enabled == false.
	prevRes, err := ws.Execute(context.Background(), domain.Command{Type: "retention.preview"}, admin)
	if err != nil {
		t.Fatalf("retention.preview failed: %v", err)
	}
	preview := prevRes.Data.RetentionPreview
	if preview == nil || preview.PreviewID == "" {
		t.Fatal("missing preview result")
	}
	if preview.Operations.EligibleCount != 1 || preview.Runs.EligibleCount != 1 || preview.Artifacts.EligibleCount != 2 {
		t.Fatalf("unexpected preview counts: ops=%+v runs=%+v arts=%+v protected=%+v", preview.Operations, preview.Runs, preview.Artifacts, preview.Protected)
	}

	pruneRes, err := ws.Execute(context.Background(), domain.Command{
		Type:      "retention.prune",
		PreviewID: preview.PreviewID,
		RequestID: "req-prune-1",
	}, admin)
	if err != nil {
		t.Fatalf("retention.prune failed: %v", err)
	}
	pruned := pruneRes.Data.RetentionPrune
	if pruned == nil || pruned.Deleted.Operations != 1 || pruned.Deleted.Runs != 1 || pruned.Deleted.Artifacts != 2 || pruned.TombstonesKept != 1 {
		t.Fatalf("unexpected prune result: %+v", pruned)
	}

	// Preview counts matched pruned deletes; verify protected survivors and deleted removals.
	for _, keptRun := range []string{"run_a_bound", "run_b_recent", "run_c_uncertain", "run_accepted", "run_e_prec"} {
		if ok, _ := ws.store.Get("run", keptRun, &domain.Run{}); !ok {
			t.Fatalf("protected run %s was pruned", keptRun)
		}
	}
	if ok, _ := ws.store.Get("run", "run_f_eligible", &domain.Run{}); ok {
		t.Fatal("eligible run_f_eligible survived prune")
	}
	for _, keptArt := range []string{"art_e_young", "art_a_bound", "art_standalone_young", "art_public_evidence"} {
		if ok, _ := ws.store.Get("artifact", keptArt, &domain.Artifact{}); !ok {
			t.Fatalf("protected artifact %s was pruned", keptArt)
		}
	}
	for _, goneArt := range []string{"art_f_eligible", "art_standalone_old"} {
		if ok, _ := ws.store.Get("artifact", goneArt, &domain.Artifact{}); ok {
			t.Fatalf("eligible artifact %s survived prune", goneArt)
		}
		if _, statErr := os.Stat(filepath.Join(artDir, goneArt+".txt")); !os.IsNotExist(statErr) {
			t.Fatalf("artifact file %s still exists on disk: %v", goneArt, statErr)
		}
	}
	if ok, _ := ws.store.Get("operation", "op_uncertain_old", &domain.Operation{}); !ok {
		t.Fatal("uncertain operation was pruned")
	}

	// Replay after pruning: identical request returns replay_expired; changed payload returns request_conflict.
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.act",
		SessionID: stoppedSessID,
		RequestID: "req-aged-act",
		Action:    &domain.BrowserAction{Type: "click", Selector: "#btn"},
	}, human); err == nil || asError(err).Code != "replay_expired" {
		t.Fatalf("expected replay_expired after prune, got %v", err)
	}
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.act",
		SessionID: stoppedSessID,
		RequestID: "req-aged-act",
		Action:    &domain.BrowserAction{Type: "click", Selector: "#changed"},
	}, human); err == nil || asError(err).Code != "request_conflict" {
		t.Fatalf("expected request_conflict on changed payload after prune, got %v", err)
	}
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: stoppedSessID,
		RequestID: "req-aged-act",
		Input:     json.RawMessage(`{"actions":[{"type":"click","selector":"#btn"}]}`),
	}, human); err == nil || asError(err).Code != "request_conflict" {
		t.Fatalf("expected request_conflict on different command after prune, got %v", err)
	}

	// Replaying retention.prune itself is idempotent.
	replayPrune, err := ws.Execute(context.Background(), domain.Command{
		Type:      "retention.prune",
		PreviewID: preview.PreviewID,
		RequestID: "req-prune-1",
	}, admin)
	if err != nil || replayPrune.Data.RetentionPrune == nil || replayPrune.Data.RetentionPrune.Deleted.Runs != 1 {
		t.Fatalf("unexpected prune replay: %+v err=%v", replayPrune, err)
	}
}

func TestRetentionConcurrentProtectionAndMidPruneRestartRecovery(t *testing.T) {
	baseNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	ws, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	ws.clock = func() time.Time { return baseNow }
	human := domain.Principal{Kind: "human", ID: "local-user"}
	admin := domain.Principal{Kind: "agent", ID: "admin-cli", CredentialID: "tok_admin"}

	oldTS := baseNow.Add(-200 * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
	if err := ws.store.Set("task", "t_conc", domain.Task{
		ID: "t_conc", Name: "Concurrent", Revision: 1,
		Config:    domain.TaskConfig{ProfileID: "p_missing", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: oldTS, UpdatedAt: oldTS,
	}, nil); err != nil {
		t.Fatal(err)
	}
	runRace := domain.Run{
		ID: "run_raced", TaskID: "t_conc", Name: "Raced", Status: domain.RunCompleted, Epoch: 1,
		Config:    domain.TaskConfig{ProfileID: "p_missing", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: oldTS, StartedAt: oldTS, FinishedAt: oldTS,
		Result: domain.RunResult{Completeness: "complete-within-scope"},
	}
	runCrash := domain.Run{
		ID: "run_crash_resume", TaskID: "t_conc", Name: "CrashResume", Status: domain.RunCompleted, Epoch: 1,
		Config:    domain.TaskConfig{ProfileID: "p_missing", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: oldTS, StartedAt: oldTS, FinishedAt: oldTS,
	}
	_ = ws.store.Set("run", runRace.ID, runRace, nil)
	_ = ws.store.Set("run", runCrash.ID, runCrash, nil)

	prevRes, err := ws.Execute(context.Background(), domain.Command{Type: "retention.preview"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	preview := prevRes.Data.RetentionPreview
	if preview.Runs.EligibleCount != 2 {
		t.Fatalf("expected 2 eligible runs, got %+v", preview.Runs)
	}

	// Simulate concurrent run.accept between preview and prune!
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "run.accept",
		RunID:     "run_raced",
		RequestID: "accept-race",
		Input:     json.RawMessage(`{"expectedResultRevision":0}`),
	}, human); err != nil {
		t.Fatalf("run.accept failed: %v", err)
	}

	// Also verify preview_stale when retention settings change before prune.
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:  "retention.update",
		Input: json.RawMessage(`{"enabled":true,"operationsDays":90,"runsDays":180,"artifactsDays":90}`),
	}, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "retention.prune",
		PreviewID: preview.PreviewID,
		RequestID: "prune-stale",
	}, admin); err == nil || asError(err).Code != "preview_stale" {
		t.Fatalf("expected preview_stale, got %v", err)
	}

	// Re-preview after policy update & verify run_raced is protected now.
	prev2, err := ws.Execute(context.Background(), domain.Command{Type: "retention.preview"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if prev2.Data.RetentionPreview.Runs.EligibleCount != 1 {
		t.Fatalf("expected 1 eligible run after accept, got %+v", prev2.Data.RetentionPreview.Runs)
	}

	// Re-accept? No: simulate concurrency directly on prev2 using run_crash_resume left behind via persisted mid-prune plan!
	plan := retentionPlanDoc{
		ID:             "active",
		OperationID:    "op_mid_crash",
		PreviewID:      prev2.Data.RetentionPreview.PreviewID,
		Actor:          "admin-cli",
		CutoffAt:       baseNow.UTC().Format("2006-01-02T15:04:05.000Z"),
		PolicyRevision: 2,
		Policy:         domain.DefaultRetentionSettings(),
		RemainingRuns:  []string{"run_raced", "run_crash_resume"},
	}
	_ = ws.store.Set("operation", "op_mid_crash", domain.Operation{
		ID: "op_mid_crash", Actor: "admin-cli", Type: "retention.prune", Summary: "Resume test", Status: "running", CreatedAt: oldTS,
	}, nil)
	_ = ws.store.Set("retention-plan", "active", plan, nil)
	_ = ws.Close()

	// Reopen workspace: recovery must resume the mid-prune plan, skip run_raced, delete run_crash_resume, and settle op cleanly!
	ws2, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws2.Close()

	if ok, _ := ws2.store.Get("run", "run_raced", &domain.Run{}); !ok {
		t.Fatal("accepted run_raced was deleted during resumed prune")
	}
	if ok, _ := ws2.store.Get("run", "run_crash_resume", &domain.Run{}); ok {
		t.Fatal("run_crash_resume was not finished during recovery")
	}
	var op domain.Operation
	if ok, _ := ws2.store.Get("operation", "op_mid_crash", &op); !ok || op.Status != "succeeded" {
		t.Fatalf("expected resumed prune op to succeed, got found=%v op=%+v", ok, op)
	}

	// Scheduled daily retention runs once enabled and aged >24h.
	_ = ws2.store.Set("run", "run_scheduled_old", domain.Run{
		ID: "run_scheduled_old", TaskID: "t_conc", Name: "ScheduledOld", Status: domain.RunCompleted, Epoch: 1,
		Config:    domain.TaskConfig{ProfileID: "p_missing", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: oldTS, StartedAt: oldTS, FinishedAt: oldTS,
	}, nil)
	if err := ws2.runScheduledRetention(context.Background(), baseNow.Add(25*time.Hour)); err != nil {
		t.Fatalf("scheduled retention failed: %v", err)
	}
	if ok, _ := ws2.store.Get("run", "run_scheduled_old", &domain.Run{}); ok {
		t.Fatal("scheduled retention did not prune eligible run when enabled")
	}
}

func TestRetentionReviewFixesSettledProposalsUpgradedDefaultsAndLegacyArtifacts(t *testing.T) {
	baseNow := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ts := func(daysAgo int) string {
		return baseNow.Add(-time.Duration(daysAgo) * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
	}
	dir := t.TempDir()
	ws, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	ws.clock = func() time.Time { return baseNow }
	admin := domain.Principal{Kind: "human", ID: "local-user"}

	// 1. Upgraded legacy settings without retention fields must normalize to 90/180/90 days, not 0 days.
	if err := ws.store.Set("settings", "default", map[string]any{"maxSessions": 3}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("operation", "op_recent_1d", domain.Operation{
		ID: "op_recent_1d", Actor: "cli", Type: "session.act", Summary: "1d old", Status: "succeeded", CreatedAt: ts(1), CompletedAt: new(ts(1)),
	}, nil); err != nil {
		t.Fatal(err)
	}

	// 2. Old settled proposal + paired operation + unowned legacy Result.ArtifactIDs + RepeatOfRunID.
	if err := ws.store.Set("operation", "op_prop_settled", domain.Operation{
		ID: "op_prop_settled", Actor: "cli", Type: "proposal.create", Summary: "Settled proposal", Status: "succeeded", CreatedAt: ts(200), CompletedAt: new(ts(200)),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("proposal", "op_prop_settled", domain.Proposal{
		ID: "op_prop_settled", SessionID: "s_old", Title: "Submit", Status: "confirmed",
		Action: domain.BrowserAction{Type: "click", Selector: "#go"}, Verification: domain.Verification{Text: "done"},
		CreatedAt: ts(200), UpdatedAt: ts(200),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("task", "task_leg", domain.Task{
		ID: "task_leg", Name: "Legacy", Revision: 1, AcceptedRunID: "run_repeat_kept",
		Config:    domain.TaskConfig{ProfileID: "p_leg", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: ts(300), UpdatedAt: ts(300),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("run", "run_orig_source", domain.Run{
		ID: "run_orig_source", TaskID: "task_leg", Name: "Orig", Status: domain.RunCompleted, Epoch: 1,
		Config:    domain.TaskConfig{ProfileID: "p_leg", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		CreatedAt: ts(250), StartedAt: ts(250), FinishedAt: ts(250),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("run", "run_repeat_kept", domain.Run{
		ID: "run_repeat_kept", TaskID: "task_leg", RepeatOfRunID: "run_orig_source", Name: "Repeat", Status: domain.RunCompleted, Epoch: 2,
		Config:    domain.TaskConfig{ProfileID: "p_leg", Source: domain.SourceSpec{URL: "https://example.test"}, AllowedOrigins: []string{"https://example.test"}},
		Result:    domain.RunResult{ArtifactIDs: []string{"art_unowned_legacy"}},
		CreatedAt: ts(220), StartedAt: ts(220), FinishedAt: ts(220),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ws.store.Set("artifact", "art_unowned_legacy", domain.Artifact{
		ID: "art_unowned_legacy", Kind: "run-result", Name: "legacy.json", MIMEType: "application/json", Bytes: 12, CreatedAt: ts(220),
	}, nil); err != nil {
		t.Fatal(err)
	}

	prevRes, err := ws.Execute(context.Background(), domain.Command{Type: "retention.preview"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	preview := prevRes.Data.RetentionPreview
	if preview.Policy.OperationsDays != 90 || preview.Policy.RunsDays != 180 || preview.Policy.ArtifactsDays != 90 {
		t.Fatalf("upgraded defaults not applied: %+v", preview.Policy)
	}
	if preview.Operations.EligibleCount != 1 || preview.Runs.EligibleCount != 0 || preview.Artifacts.EligibleCount != 0 {
		t.Fatalf("expected only op_prop_settled eligible (repeat source + legacy result artifact protected), got ops=%d runs=%d arts=%d",
			preview.Operations.EligibleCount, preview.Runs.EligibleCount, preview.Artifacts.EligibleCount)
	}

	pruneRes, err := ws.Execute(context.Background(), domain.Command{Type: "retention.prune", PreviewID: preview.PreviewID, RequestID: "prune-review-fixes"}, admin)
	if err != nil {
		t.Fatal(err)
	}
	if pruneRes.Data.RetentionPrune.Deleted.Operations != 1 {
		t.Fatalf("expected 1 pruned op, got %+v", pruneRes.Data.RetentionPrune.Deleted)
	}
	if ok, _ := ws.store.Get("operation", "op_prop_settled", &domain.Operation{}); ok {
		t.Fatal("settled proposal operation should be pruned")
	}
	if ok, _ := ws.store.Get("run", "run_orig_source", &domain.Run{}); !ok {
		t.Fatal("RepeatOfRunID source run should remain protected")
	}
	if ok, _ := ws.store.Get("artifact", "art_unowned_legacy", &domain.Artifact{}); !ok {
		t.Fatal("legacy Result.ArtifactIDs artifact should remain protected")
	}
	_ = ws.Close()

	// Reopening after pruning a settled proposal operation must succeed without operation_missing.
	wsReopened, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatalf("reopen after settled proposal prune failed: %v", err)
	}
	_ = wsReopened.Close()
}

func TestRetentionReleasesStoppedSessionOperations(t *testing.T) {
	w, _ := openRetentionWorkspace(t, time.Now().UTC().Add(110*24*time.Hour))
	p := domain.Principal{Kind: "human", ID: "local-user"}
	run := func(c domain.Command) domain.CommandResult {
		d, err := w.Execute(context.Background(), c, p)
		if err != nil {
			t.Fatalf("%s: %v", c.Type, err)
		}
		return d
	}
	profile := run(domain.Command{Type: "profile.create", Input: json.RawMessage("{\"name\":\"Stopped\",\"engine\":\"chromium\"}")}).Data.Profile
	s := run(domain.Command{Type: "session.start", ProfileID: profile.ID}).Data.Session
	run(domain.Command{Type: "session.act", SessionID: s.ID, RequestID: "sample", Action: &domain.BrowserAction{Type: "reload"}})
	if preview := run(domain.Command{Type: "retention.preview"}).Data.RetentionPreview; preview.Operations.EligibleCount != 0 {
		t.Fatal("live session operation was eligible for deletion")
	}
	run(domain.Command{Type: "session.stop", SessionID: s.ID})
	prev := run(domain.Command{Type: "retention.preview"}).Data.RetentionPreview
	if prev.Operations.EligibleCount != 1 {
		t.Error("expected old settled action to be eligible")
	}
}

type summaryFailureBrowser struct {
	retentionFakeBrowser
	fail bool
}

func (b *summaryFailureBrowser) Engines(ctx context.Context) ([]domain.EngineStatus, error) {
	if b.fail {
		return nil, errors.New("state unavailable")
	}
	return b.retentionFakeBrowser.Engines(ctx)
}
func TestCommittedActionSurvivesStateRefreshFailure(t *testing.T) {
	b := &summaryFailureBrowser{}
	w, err := New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "human", ID: "local-user"}
	start, err := w.Execute(context.Background(), domain.Command{Type: "session.quick"}, p)
	if err != nil {
		t.Fatal(err)
	}
	c := domain.Command{Type: "session.act", RequestID: "sample", SessionID: start.Data.Session.ID, Action: &domain.BrowserAction{Type: "reload"}}
	b.fail = true
	first, err := w.Execute(context.Background(), c, p)
	if err != nil || first.State != nil || first.Data.OperationID == "" {
		t.Fatalf("lost committed result during failed state refresh: %+v, %v", first, err)
	}
	b.fail = false
	replay, err := w.Execute(context.Background(), c, p)
	if err != nil || replay.State == nil || replay.Data.OperationID != first.Data.OperationID || b.actCalls != 1 {
		t.Fatalf("replay changed outcome: calls %d, id %q, error %v", b.actCalls, replay.Data.OperationID, err)
	}
}

func TestPendingCleanupNeverRemovesAnotherWorkspaceFile(t *testing.T) {
	w, dir := openRetentionWorkspace(t, time.Now())
	other := t.TempDir()
	for _, root := range []string{dir, other} {
		parent := filepath.Join(root, "artifacts")
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "same-name"), []byte("owned"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	record := pendingFileDelete{ID: "copied", Path: filepath.Join(other, "artifacts", "same-name")}
	if err := w.store.Set("pending-delete", record.ID, record, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(dir, &retentionFakeBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, root := range []string{dir, other} {
		if got, err := os.ReadFile(filepath.Join(root, "artifacts", "same-name")); err != nil || string(got) != "owned" {
			t.Fatal("cleanup removed an unrelated file")
		}
	}
}
