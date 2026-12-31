package workspace

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// Required methods stay nil one level down, so the runtime defaults win.
type nilRuntime struct{ domain.BrowserRuntime }

type wave3StubRuntime struct {
	domain.UnimplementedWave3Runtime
	nilRuntime
}

// A due schedule can start its Run before the test closes the workspace.
func (wave3StubRuntime) ReserveLaunch(string) error { return nil }
func (wave3StubRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{}, nil
}
func (wave3StubRuntime) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{Version: "Chrome/150.0.0.0"}, nil
}
func (wave3StubRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (wave3StubRuntime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{Version: "Chrome/150.0.0.0"}, nil
}
func (wave3StubRuntime) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, nil
}
func (wave3StubRuntime) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return "", nil
}
func (wave3StubRuntime) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return nil
}
func (wave3StubRuntime) ActBatch(_ context.Context, _ string, actions []domain.BrowserAction, _ ...domain.InputPolicy) (int, error) {
	return len(actions), nil
}
func (wave3StubRuntime) Extract(context.Context, string, domain.ExtractInput) (domain.Extraction, error) {
	return domain.Extraction{}, nil
}
func (wave3StubRuntime) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{}, nil
}
func (wave3StubRuntime) Screenshot(context.Context, string) ([]byte, error) { return nil, nil }
func (wave3StubRuntime) Pick(context.Context, string, domain.PickInput) (domain.PickResult, error) {
	return domain.PickResult{}, nil
}
func (wave3StubRuntime) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, nil
}
func (wave3StubRuntime) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{}, nil
}
func (wave3StubRuntime) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{}, nil
}
func (wave3StubRuntime) SetRunScope(context.Context, string, []string) error { return nil }
func (wave3StubRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (wave3StubRuntime) ConfigureProfileEngine(context.Context, string, domain.ProfileEnginePolicy) error {
	return nil
}
func (wave3StubRuntime) ControlChanged(string, string, int)          {}
func (wave3StubRuntime) RememberDiagnosticSecrets(string, ...string) {}
func (wave3StubRuntime) Close() error                                { return nil }

func makeExtZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWave3CommercialManagedExtensionsSyncStorageAndSchedules(t *testing.T) {
	ctx := context.Background()
	humanPrincipal := domain.Principal{Kind: "human", ID: "local-user"}
	agentPrincipal := domain.Principal{Kind: "agent", ID: "agent-1", CredentialID: "cred-1"}

	rt := wave3StubRuntime{}
	w, err := New(t.TempDir(), rt)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Create two persistent profiles.
	p1Res, err := w.Execute(ctx, domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"Ext & Sched Profile","engine":"chromium"}`),
	}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	p1 := p1Res.Data.Profile
	p2Res, err := w.Execute(ctx, domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"Follower Profile","engine":"chromium"}`),
	}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	p2 := p2Res.Data.Profile

	// 1. Managed extensions: dir import, zip import, CRX import, zip-slip reject, WAR warning, pin, tamper, delete guard, digest v3.
	extDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(`{
		"manifest_version": 3,
		"name": "WAR Helper",
		"version": "1.2.3",
		"web_accessible_resources": [{"resources": ["probe.png"], "matches": ["<all_urls>"]}]
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extDir, "probe.png"), []byte("pngdata"), 0600); err != nil {
		t.Fatal(err)
	}
	impRes, err := w.Execute(ctx, domain.Command{
		Type:      "extension.import",
		RequestID: "ext-1",
		Input:     mustJSON(map[string]any{"path": extDir, "id": "war-helper"}),
	}, humanPrincipal)
	if err != nil {
		t.Fatalf("extension.import dir failed: %v", err)
	}
	ext := impRes.Data.ManagedExtension
	if ext == nil || !ext.WARWarning || ext.ManifestVersion != 3 {
		t.Fatalf("expected MV3 WAR warning extension, got %+v", ext)
	}

	// CRX import (Cr24 header + embedded zip).
	crxPath := filepath.Join(t.TempDir(), "sample.crx")
	zipBytes := makeExtZipBytes(t, map[string]string{
		"manifest.json": `{"manifest_version":3,"name":"CRX Tool","version":"0.1.0"}`,
	})
	if err := os.WriteFile(crxPath, append([]byte("Cr24\x03\x00\x00\x00\x00\x00\x00\x00"), zipBytes...), 0600); err != nil {
		t.Fatal(err)
	}
	if crxRes, err := w.Execute(ctx, domain.Command{
		Type:      "extension.import",
		RequestID: "ext-crx",
		Input:     mustJSON(map[string]any{"path": crxPath, "id": "crx-tool"}),
	}, humanPrincipal); err != nil || crxRes.Data.ManagedExtension.Source != "crx" {
		t.Fatalf("CRX import failed: res=%+v err=%v", crxRes.Data.ManagedExtension, err)
	}

	// Zip-slip archive must be rejected.
	slipPath := filepath.Join(t.TempDir(), "evil.zip")
	if err := os.WriteFile(slipPath, makeExtZipBytes(t, map[string]string{
		"../escape.txt": "nope",
		"manifest.json": `{"manifest_version":3,"name":"Evil","version":"1.0.0"}`,
	}), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "extension.import",
		RequestID: "ext-evil",
		Input:     mustJSON(map[string]any{"path": slipPath, "id": "evil-ext"}),
	}, humanPrincipal); err == nil {
		t.Fatal("zip-slip extension archive must be rejected")
	}

	// Pin extension and verify Run digest v3 changes.
	dBefore, err := w.profileExecutionDigestVersion(*p1, 3)
	if err != nil {
		t.Fatal(err)
	}
	pinRes, err := w.Execute(ctx, domain.Command{
		Type:      "extension.pin",
		ProfileID: p1.ID,
		RequestID: "ext-pin-1",
		Input: mustJSON(map[string]any{
			"pins": []domain.ExtensionPin{{ID: ext.ID, Version: ext.Version, SHA256: ext.SHA256, Enabled: true}},
		}),
	}, humanPrincipal)
	if err != nil {
		t.Fatalf("extension.pin failed: %v", err)
	}
	dAfter, err := w.profileExecutionDigestVersion(*pinRes.Data.Profile, 3)
	if err != nil || dBefore == dAfter {
		t.Fatalf("Run digest v3 must change when extension pin changes: before=%s after=%s err=%v", dBefore, dAfter, err)
	}

	// Delete-while-pinned must fail with extension_in_use.
	if _, err := w.Execute(ctx, domain.Command{
		Type:  "extension.delete",
		ID:    ext.ID,
		Input: mustJSON(map[string]any{"version": ext.Version}),
	}, humanPrincipal); !hasErrorCode(err, "extension_in_use") {
		t.Fatalf("expected extension_in_use, got %v", err)
	}

	// Tampered extension file must fail resolveVerifiedExtensionDirs.
	probeFile := filepath.Join(managedExtensionDir(w.dataDir, ext.ID, ext.Version), "probe.png")
	if err := os.WriteFile(probeFile, []byte("tampered!"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveVerifiedExtensionDirs(w.dataDir, pinRes.Data.Profile.ExtensionPins); !hasErrorCode(err, "extension_tampered") {
		t.Fatalf("expected extension_tampered, got %v", err)
	}
	// Restore file so subsequent tests stay clean.
	_ = os.WriteFile(probeFile, []byte("pngdata"), 0600)

	// 2. Semantic Staggered Multi-Window Synchronizer.
	var delays []time.Duration
	w.syncSleep = func(_ context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	s1 := domain.Session{ID: "sess-lead", ProfileID: p1.ID, Status: "running", Control: "human", ActivePageID: new("pg1"), Pages: []domain.PageInfo{{ID: "pg1", URL: "https://example.test/a"}}}
	s2 := domain.Session{ID: "sess-foll", ProfileID: p2.ID, Status: "running", Control: "human", ActivePageID: new("pg2"), Pages: []domain.PageInfo{{ID: "pg2", URL: "https://example.test/b"}}}
	if err := w.store.SaveSession(s1.ID, s1.ProfileID, s1.Status, s1, new("")); err != nil {
		t.Fatal(err)
	}
	if err := w.store.SaveSession(s2.ID, s2.ProfileID, s2.Status, s2, new("")); err != nil {
		t.Fatal(err)
	}
	sgRes, err := w.Execute(ctx, domain.Command{
		Type:      "sync.create",
		RequestID: "sync-1",
		Input: mustJSON(map[string]any{
			"name":               "Desk Pair",
			"leaderSessionId":    s1.ID,
			"followerSessionIds": []string{s2.ID},
			"minDelayMs":         800,
			"maxDelayMs":         6000,
		}),
	}, humanPrincipal)
	if err != nil {
		t.Fatalf("sync.create failed: %v", err)
	}
	sg := sgRes.Data.SyncGroup

	// Agent principal with write action on non-unattended follower pauses for Proposal approval.
	s1.Control, s2.Control = "agent", "agent"
	_ = w.store.SaveSession(s1.ID, s1.ProfileID, s1.Status, s1, nil)
	_ = w.store.SaveSession(s2.ID, s2.ProfileID, s2.Status, s2, nil)
	l1, err := w.acquire(s1.ID, agentPrincipal.ID, agentPrincipal, "natural")
	if err != nil {
		t.Fatal(err)
	}
	l2, err := w.acquire(s2.ID, agentPrincipal.ID, agentPrincipal, "natural")
	if err != nil {
		t.Fatal(err)
	}
	propRes, err := w.Execute(ctx, domain.Command{
		Type:      "sync.dispatch",
		ID:        sg.ID,
		RequestID: "sync-prop",
		Input: mustJSON(map[string]any{
			"actions":        []domain.BrowserAction{{Type: "click", Selector: "button"}},
			"leaderLease":    l1,
			"followerLeases": map[string]domain.Lease{s2.ID: *l2},
			"seed":           "det-1",
		}),
	}, agentPrincipal)
	if err != nil || propRes.Data.SyncDispatch == nil || propRes.Data.SyncDispatch.PauseReason != "proposal_required" {
		t.Fatalf("expected proposal_required pause for agent write, got %+v err=%v", propRes.Data.SyncDispatch, err)
	}

	// Resume and test origin divergence pause (using active agent leases; scroll is read/navigation, not a write).
	_, _ = w.Execute(ctx, domain.Command{Type: "sync.resume", ID: sg.ID}, humanPrincipal)
	s2, _ = w.session(s2.ID)
	s2.Pages = []domain.PageInfo{{ID: "pg2", URL: "https://other.invalid/login"}}
	_ = w.store.SaveSession(s2.ID, s2.ProfileID, s2.Status, s2, nil)
	divRes, err := w.Execute(ctx, domain.Command{
		Type:      "sync.dispatch",
		ID:        sg.ID,
		RequestID: "sync-div",
		Input: mustJSON(map[string]any{
			"actions":        []domain.BrowserAction{{Type: "scroll", Y: new(float64(200))}},
			"leaderLease":    l1,
			"followerLeases": map[string]domain.Lease{s2.ID: *l2},
		}),
	}, agentPrincipal)
	if err != nil || divRes.Data.SyncDispatch.PauseReason != "origin_divergence" {
		t.Fatalf("expected origin_divergence pause, got %+v err=%v", divRes.Data.SyncDispatch, err)
	}

	// Same origin succeeds with log-normal stagger inside [800, 6000] ms.
	_, _ = w.Execute(ctx, domain.Command{Type: "sync.resume", ID: sg.ID}, humanPrincipal)
	s2, _ = w.session(s2.ID)
	s2.Pages = []domain.PageInfo{{ID: "pg2", URL: "https://example.test/c"}}
	_ = w.store.SaveSession(s2.ID, s2.ProfileID, s2.Status, s2, nil)
	okRes, err := w.Execute(ctx, domain.Command{
		Type:      "sync.dispatch",
		ID:        sg.ID,
		RequestID: "sync-ok",
		Input: mustJSON(map[string]any{
			"actions":        []domain.BrowserAction{{Type: "scroll", Y: new(float64(250))}},
			"leaderLease":    l1,
			"followerLeases": map[string]domain.Lease{s2.ID: *l2},
			"seed":           "det-2",
		}),
	}, agentPrincipal)
	if err != nil || okRes.Data.SyncDispatch.Status != "succeeded" {
		t.Fatalf("expected sync dispatch success, got %+v err=%v", okRes.Data.SyncDispatch, err)
	}
	if len(delays) != 1 || delays[0] < 800*time.Millisecond || delays[0] > 6000*time.Millisecond {
		t.Fatalf("expected stagger delay in [800ms, 6000ms], got %v", delays)
	}

	// 3. storageState strict parsing + CHIPS + Playwright expires=-1 + warm-up recipe.
	rawState := []byte(`{
		"cookies": [{
			"name": "sid",
			"value": "abc",
			"domain": ".example.test",
			"path": "/",
			"expires": -1,
			"httpOnly": true,
			"secure": true,
			"sameSite": "None",
			"priority": "High",
			"sourceScheme": "Secure",
			"sourcePort": 443,
			"partitionKey": {"topLevelSite": "https://example.test", "hasCrossSiteAncestor": false}
		}],
		"origins": [{
			"origin": "https://example.test",
			"localStorage": [{"name": "theme", "value": "dark"}]
		}]
	}`)
	doc, bad, err := parseStorageStatePayload(rawState)
	if err != nil || len(bad) != 0 || len(doc.Cookies) != 1 || len(doc.Origins) != 1 {
		t.Fatalf("storageState parse failed: doc=%+v bad=%+v err=%v", doc, bad, err)
	}
	if doc.Cookies[0].Expires != nil || doc.Cookies[0].PartitionKey == nil || doc.Cookies[0].PartitionKey.TopLevelSite != "https://example.test" {
		t.Fatalf("CHIPS or Playwright session expiry normalization failed: %+v", doc.Cookies[0])
	}
	warmupRes, err := w.Execute(ctx, domain.Command{
		Type:  "warmup.recipe",
		Input: mustJSON(map[string]any{"profileId": p1.ID, "urls": []string{"https://example.test/", "https://example.test/about"}, "dwellSeconds": 10, "scrollSteps": 2}),
	}, humanPrincipal)
	if err != nil || warmupRes.Data.WarmupRecipe == nil || !strings.Contains(strings.Join(warmupRes.Data.WarmupRecipe.Warnings, " "), "trust scores") {
		t.Fatalf("warmup.recipe failed: %+v err=%v", warmupRes.Data.WarmupRecipe, err)
	}

	// 4. RRULE DST-safe evaluation, deterministic jitter, sleep handling, concurrency key, ExpectedProfile drift.
	rule, err := parseRRule("FREQ=DAILY;BYHOUR=9;BYMINUTE=0")
	if err != nil {
		t.Fatal(err)
	}
	nyLoc, _ := time.LoadLocation("America/New_York")
	// Day before US DST spring-forward (2026-03-07 15:00 UTC = 10:00 EST -> next 9:00 EDT is 2026-03-08 13:00 UTC).
	nextDST, ok := nextRRuleOccurrence(rule, nyLoc, time.Date(2026, 3, 7, 15, 0, 0, 0, time.UTC))
	if !ok || nextDST.In(nyLoc).Hour() != 9 || nextDST.UTC().Hour() != 13 {
		t.Fatalf("DST-safe nextRRuleOccurrence failed: ok=%v next=%s local=%s", ok, nextDST.UTC(), nextDST.In(nyLoc))
	}
	j1 := applyScheduleJitter("sched-a", nextDST, 300)
	j2 := applyScheduleJitter("sched-a", nextDST, 300)
	if !j1.Equal(j2) || j1.Before(nextDST) || j1.After(nextDST.Add(300*time.Second)) {
		t.Fatalf("jitter must be deterministic and bounded: %s vs %s", j1, j2)
	}

	taskRes, err := w.Execute(ctx, domain.Command{
		Type:      "task.save",
		RequestID: "task-warmup-1",
		Input:     mustJSON(map[string]any{"name": "Warmup Task", "config": warmupRes.Data.WarmupRecipe.Config}),
	}, humanPrincipal)
	if err != nil {
		t.Fatalf("task.save with warmup recipe failed: %v", err)
	}
	task := taskRes.Data.Task
	schedRes, err := w.Execute(ctx, domain.Command{
		Type:      "schedule.save",
		RequestID: "sched-save-1",
		Input: mustJSON(map[string]any{
			"name":            "Catchup Test",
			"taskId":          task.ID,
			"taskRevision":    task.Revision,
			"expectedProfile": map[string]any{"id": p1.ID, "updatedAt": pinRes.Data.Profile.UpdatedAt},
			"rrule":           "FREQ=HOURLY;INTERVAL=1",
			"timezone":        "UTC",
			"missedRunPolicy": "catch-up-latest",
		}),
	}, humanPrincipal)
	if err != nil {
		t.Fatalf("schedule.save failed: %v", err)
	}
	sched := schedRes.Data.Schedule
	// Simulate 5 hours of sleep -> must fire AT MOST ONE catch-up run.
	pastDue := time.Now().UTC().Add(-5 * time.Hour).Format(time.RFC3339Nano)
	sched.NextRunAt = &pastDue
	if err := w.store.Set("schedule", sched.ID, *sched, nil); err != nil {
		t.Fatal(err)
	}
	// Stop the interactive sessions from section 2 so the guarded scheduled Run can launch on an idle profile.
	for _, sid := range []string{s1.ID, s2.ID} {
		sess, _ := w.session(sid)
		sess.Status = "stopped"
		sess.Owner = nil
		_ = w.store.SaveSession(sess.ID, sess.ProfileID, sess.Status, sess, nil)
	}
	fired, err := w.TickSchedules(ctx, time.Now().UTC())
	if err != nil || fired != 1 {
		after, _ := get[domain.Schedule](w.store, "schedule", sched.ID, "missing")
		t.Fatalf("catch-up-latest must fire at most 1 run after sleep, got fired=%d err=%v status=%q reason=%q", fired, err, after.LastStatus, after.LastSkipReason)
	}
	// Second tick with active run queued must not overlap (per-profile concurrency key).
	schedAfter, _ := get[domain.Schedule](w.store, "schedule", sched.ID, "missing")
	schedAfter.NextRunAt = &pastDue
	_ = w.store.Set("schedule", sched.ID, schedAfter, nil)
	fired2, err := w.TickSchedules(ctx, time.Now().UTC())
	if err != nil || fired2 != 0 {
		t.Fatalf("per-profile concurrency key must block overlapping run, got fired=%d err=%v", fired2, err)
	}
}
