package workspace_test

import (
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestSettingsSnapshotPreservesReadOnlyLimitVersion(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	ctx := t.Context()
	before, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot map[string]any
	if err := json.Unmarshal(raw(before.Settings), &snapshot); err != nil {
		t.Fatal(err)
	}
	delete(snapshot, "retention")
	apply := func(v any) error {
		_, err := w.Execute(ctx, domain.Command{Type: "settings.update", Input: raw(v), OmitState: true}, human)
		return err
	}
	if err := apply(map[string]any{"defaultInteraction": "natural"}); err != nil {
		t.Fatal(err)
	}
	if err := apply(snapshot); err != nil {
		t.Fatalf("valid settings restore failed: %v", err)
	}
	for _, bad := range []any{nil, 0, 2, "1"} {
		if err := apply(map[string]any{"sessionLimitVersion": bad, "idleTimeoutMinutes": 123}); err == nil {
			t.Fatal("changed a server-owned version")
		}
	}
	after, err := w.State(ctx)
	if err != nil || after.Settings.SessionLimitVersion != before.Settings.SessionLimitVersion || after.Settings.MaxSessions != before.Settings.MaxSessions ||
		after.Settings.DefaultInteraction != before.Settings.DefaultInteraction || after.Settings.IdleTimeoutMinutes != before.Settings.IdleTimeoutMinutes {
		t.Fatalf("settings changed during restore: %v", err)
	}
}
