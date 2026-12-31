package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
)

func TestCommandSkipsLiveWindowRefresh(t *testing.T) {
	skip := []string{
		"cache.stats", "profile.identity", "session.health", "session.waitForChallenge",
		"profile.cleanupPlan", "account.list", "account.find",
		"session.capture.stats", "session.capture.export", "capture.replay", "capture.lookup",
	}
	for _, kind := range skip {
		if !domain.CommandSkipsLiveWindowRefresh(kind) {
			t.Errorf("expected SkipLiveWindowRefresh=true for %s", kind)
		}
	}
	for _, kind := range []string{"session.start", "session.act", "session.reopen", "session.stop"} {
		if domain.CommandSkipsLiveWindowRefresh(kind) {
			t.Errorf("expected SkipLiveWindowRefresh=false for %s", kind)
		}
	}
}

func TestWave4ReplayIdempotencyAndConflict(t *testing.T) {
	ctx := context.Background()
	humanPrincipal := domain.Principal{Kind: "human", ID: "local-user"}
	rt := &deviceStubRuntime{
		devices: []domain.Device{
			{ID: "adb-R1", Serial: "R1", Status: "device", Transport: "usb"},
		},
	}
	w, err := New(t.TempDir(), rt)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// 1. extension.import
	extDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(extDir, "manifest.json"), []byte(`{"manifest_version":3,"name":"Replay Ext","version":"1.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	impCmd := domain.Command{
		Type:      "extension.import",
		RequestID: "req-ext-import",
		Input:     mustJSON(map[string]any{"path": extDir, "id": "replay-ext"}),
	}
	imp1, err := w.Execute(ctx, impCmd, humanPrincipal)
	if err != nil {
		t.Fatalf("extension.import failed: %v", err)
	}
	imp2, err := w.Execute(ctx, impCmd, humanPrincipal)
	if err != nil || imp2.Data.ManagedExtension == nil || imp2.Data.ManagedExtension.SHA256 != imp1.Data.ManagedExtension.SHA256 {
		t.Fatalf("extension.import replay mismatch: %+v err=%v", imp2.Data.ManagedExtension, err)
	}
	impConflict := impCmd
	impConflict.Input = mustJSON(map[string]any{"path": extDir, "id": "other-ext"})
	if _, err := w.Execute(ctx, impConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("extension.import conflict expected idempotency_conflict, got %v", err)
	}

	// Setup profiles & sessions.
	p1 := mustExec(t, w, domain.Command{Type: "profile.create", Input: mustJSON(map[string]any{"name": "P1", "engine": "android-device"})}, humanPrincipal).Data.Profile
	p2 := mustExec(t, w, domain.Command{Type: "profile.create", Input: mustJSON(map[string]any{"name": "P2", "engine": "chromium"})}, humanPrincipal).Data.Profile
	p3 := mustExec(t, w, domain.Command{Type: "profile.create", Input: mustJSON(map[string]any{"name": "P3", "engine": "chromium"})}, humanPrincipal).Data.Profile

	// 2. extension.pin
	pinCmd := domain.Command{
		Type:      "extension.pin",
		ProfileID: p2.ID,
		RequestID: "req-ext-pin",
		Input: mustJSON(map[string]any{
			"pins": []domain.ExtensionPin{{
				ID:      imp1.Data.ManagedExtension.ID,
				Version: imp1.Data.ManagedExtension.Version,
				SHA256:  imp1.Data.ManagedExtension.SHA256,
				Enabled: true,
			}},
		}),
	}
	pin1 := mustExec(t, w, pinCmd, humanPrincipal)
	pin2 := mustExec(t, w, pinCmd, humanPrincipal)
	if pin2.Data.Profile.ID != pin1.Data.Profile.ID || len(pin2.Data.Profile.ExtensionPins) != 1 {
		t.Fatalf("extension.pin replay failed: %+v", pin2.Data.Profile)
	}
	pinConflict := pinCmd
	pinConflict.Input = mustJSON(map[string]any{"pins": []domain.ExtensionPin{}})
	if _, err := w.Execute(ctx, pinConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("extension.pin conflict expected idempotency_conflict, got %v", err)
	}

	// 3. device.bind & 4. device.unbind
	if _, err := w.Execute(ctx, domain.Command{Type: "device.discover"}, humanPrincipal); err != nil {
		t.Fatal(err)
	}
	bindCmd := domain.Command{
		Type:      "device.bind",
		RequestID: "req-dev-bind",
		Input:     mustJSON(map[string]string{"deviceId": "adb-R1", "profileId": p1.ID}),
	}
	bind1 := mustExec(t, w, bindCmd, humanPrincipal)
	bind2 := mustExec(t, w, bindCmd, humanPrincipal)
	if bind2.Data.Device.ID != bind1.Data.Device.ID || bind2.Data.Device.BoundProfileID != p1.ID {
		t.Fatalf("device.bind replay mismatch: %+v", bind2.Data.Device)
	}
	bindConflict := bindCmd
	bindConflict.Input = mustJSON(map[string]string{"deviceId": "adb-R1", "profileId": p2.ID})
	if _, err := w.Execute(ctx, bindConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("device.bind conflict expected idempotency_conflict, got %v", err)
	}

	unbindCmd := domain.Command{
		Type:      "device.unbind",
		RequestID: "req-dev-unbind",
		Input:     mustJSON(map[string]string{"deviceId": "adb-R1"}),
	}
	unbind1 := mustExec(t, w, unbindCmd, humanPrincipal)
	unbind2 := mustExec(t, w, unbindCmd, humanPrincipal)
	if unbind2.Data.Device.ID != unbind1.Data.Device.ID || unbind2.Data.Device.BoundProfileID != "" {
		t.Fatalf("device.unbind replay mismatch: %+v", unbind2.Data.Device)
	}
	unbindConflict := unbindCmd
	unbindConflict.Input = mustJSON(map[string]string{"deviceId": "adb-OTHER"})
	if _, err := w.Execute(ctx, unbindConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("device.unbind conflict expected idempotency_conflict, got %v", err)
	}

	// 5. sync.create
	s1 := mustExec(t, w, domain.Command{Type: "session.start", ProfileID: p2.ID, Display: domain.DisplayWindow}, humanPrincipal).Data.Session
	s2 := mustExec(t, w, domain.Command{Type: "session.start", ProfileID: p3.ID, Display: domain.DisplayWindow}, humanPrincipal).Data.Session
	syncCmd := domain.Command{
		Type:      "sync.create",
		RequestID: "req-sync-create",
		Input: mustJSON(map[string]any{
			"name":               "Pair",
			"leaderSessionId":    s1.ID,
			"followerSessionIds": []string{s2.ID},
		}),
	}
	sync1 := mustExec(t, w, syncCmd, humanPrincipal)
	sync2 := mustExec(t, w, syncCmd, humanPrincipal)
	if sync2.Data.SyncGroup.ID != sync1.Data.SyncGroup.ID {
		t.Fatalf("sync.create replay created duplicate: %s vs %s", sync1.Data.SyncGroup.ID, sync2.Data.SyncGroup.ID)
	}
	syncConflict := syncCmd
	syncConflict.Input = mustJSON(map[string]any{
		"name":               "Different Pair",
		"leaderSessionId":    s1.ID,
		"followerSessionIds": []string{s2.ID},
	})
	if _, err := w.Execute(ctx, syncConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("sync.create conflict expected idempotency_conflict, got %v", err)
	}

	// 6. schedule.save & 7. schedule.setEnabled
	task := mustExec(t, w, domain.Command{
		Type:      "task.save",
		RequestID: "req-task-replay",
		Input: mustJSON(map[string]any{
			"name": "Replay task",
			"config": domain.TaskConfig{
				Recipe:         domain.RecipeRef{Kind: "portal-collect", Version: 1},
				ProfileID:      p2.ID,
				Parameters:     map[string]string{},
				Source:         domain.SourceSpec{URL: "https://example.test/"},
				AllowedOrigins: []string{"https://example.test"},
				Limits:         domain.DefaultRunLimits(),
				InputMode:      "rules",
				Formats:        []string{"json"},
				Collection: domain.CollectionSpec{
					Rows:     "tr",
					Identity: []string{"id"},
					Fields: []domain.FieldSpec{{
						Name:      "id",
						Type:      "string",
						Required:  true,
						Normalize: "trim",
						Source:    domain.FieldSource{Selector: "td", Read: "text"},
					}},
					Next: domain.PaginationSpec{Kind: "none"},
				},
			},
		}),
	}, humanPrincipal).Data.Task

	schedSaveCmd := domain.Command{
		Type:      "schedule.save",
		RequestID: "req-sched-save",
		Input: mustJSON(map[string]any{
			"name":     "Replay Sched",
			"taskId":   task.ID,
			"rrule":    "FREQ=DAILY",
			"timezone": "UTC",
		}),
	}
	sc1 := mustExec(t, w, schedSaveCmd, humanPrincipal)
	sc2 := mustExec(t, w, schedSaveCmd, humanPrincipal)
	if sc2.Data.Schedule.ID != sc1.Data.Schedule.ID {
		t.Fatalf("schedule.save replay created duplicate: %s vs %s", sc1.Data.Schedule.ID, sc2.Data.Schedule.ID)
	}
	schedSaveConflict := schedSaveCmd
	schedSaveConflict.Input = mustJSON(map[string]any{
		"name":     "Other Sched",
		"taskId":   task.ID,
		"rrule":    "FREQ=DAILY",
		"timezone": "UTC",
	})
	if _, err := w.Execute(ctx, schedSaveConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("schedule.save conflict expected idempotency_conflict, got %v", err)
	}

	disabled := false
	enabled := true
	schedToggleCmd := domain.Command{
		Type:      "schedule.setEnabled",
		ID:        sc1.Data.Schedule.ID,
		Enabled:   &disabled,
		RequestID: "req-sched-toggle",
	}
	tog1 := mustExec(t, w, schedToggleCmd, humanPrincipal)
	tog2 := mustExec(t, w, schedToggleCmd, humanPrincipal)
	if tog1.Data.Schedule.Enabled || tog2.Data.Schedule.Enabled || tog2.Data.Schedule.ID != sc1.Data.Schedule.ID {
		t.Fatalf("schedule.setEnabled replay mismatch: %+v", tog2.Data.Schedule)
	}
	schedToggleConflict := schedToggleCmd
	schedToggleConflict.Enabled = &enabled
	if _, err := w.Execute(ctx, schedToggleConflict, humanPrincipal); !hasErrorCode(err, "idempotency_conflict") {
		t.Fatalf("schedule.setEnabled conflict expected idempotency_conflict, got %v", err)
	}
}

func mustExec(t *testing.T, w *Workspace, c domain.Command, p domain.Principal) domain.CommandResult {
	t.Helper()
	res, err := w.Execute(context.Background(), c, p)
	if err != nil {
		raw, _ := json.Marshal(c)
		t.Fatalf("command %s failed: %v", string(raw), err)
	}
	return res
}
