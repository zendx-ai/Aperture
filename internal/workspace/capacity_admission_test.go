package workspace

import (
	"encoding/json"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestCapacityReservesStartingAndMaintenanceSessions(t *testing.T) {
	sessions := []domain.Session{
		{ID: "starting", Status: "starting", Control: "agent"},
		{ID: "maintenance", Status: "running", Control: "maintenance", Purpose: domain.LaunchMaintenance},
		{ID: "maintenance-cleanup", Status: "crashed", Control: "attention", Purpose: domain.LaunchMaintenance, CleanupPending: true},
		{ID: "settled", Status: "stopped", Control: "attention"},
	}
	capacity := workspaceCapacity(2, sessions, domain.Principal{})
	if capacity.Max != 2 || capacity.Active != 1 || capacity.Reserved != 3 || capacity.Available != 0 || len(capacity.Holders) != 3 {
		t.Fatalf("incorrect over-limit capacity: %+v", capacity)
	}
	for i, reason := range []string{"browser launch", "maintenance operation", "Maintenance cleanup"} {
		holder := capacity.Holders[i]
		if holder.SessionID != sessions[i].ID || holder.Status != sessions[i].Status ||
			holder.Control != sessions[i].Control || !strings.Contains(holder.Reason, reason) {
			t.Fatalf("incorrect capacity holder: %+v", holder)
		}
	}
}

func TestCapacityAdmissionFailsClosedOnUnreadableSessions(t *testing.T) {
	w, err := New(t.TempDir(), whiteboxTestBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	err = w.store.SaveSession("unreadable", "synthetic", "stopped", map[string]any{"status": true}, new(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.sessionsForAdmission(defaults()); err == nil {
		t.Fatal("admission treated unreadable sessions as empty")
	}
	if _, err := w.Capacity(t.Context()); err == nil {
		t.Fatal("capacity reported a snapshot from unreadable sessions")
	}
}

func TestSettingsPatchPreservesUnreadableCapacity(t *testing.T) {
	for _, limit := range []string{"missing", `"unreadable"`, "null", "0", "-1", "11"} {
		t.Run(limit, func(t *testing.T) {
			w, err := New(t.TempDir(), whiteboxTestBrowser{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { w.Close() })
			before := json.RawMessage(`{"maxSessions":` + limit + `,"idleTimeoutMinutes":30}`)
			if limit == "missing" {
				before = json.RawMessage(`{"idleTimeoutMinutes":30}`)
			}
			if err := w.store.Set("settings", "default", before, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Capacity(t.Context()); err == nil {
				t.Error("invalid saved limit was reported as usable capacity")
			}
			for _, cmd := range []domain.Command{
				{Type: "settings.update", Input: []byte(`{"idleTimeoutMinutes":5}`), OmitState: true},
				{Type: "retention.update", Input: []byte(`{"enabled":false,"operationsDays":30,"runsDays":60,"artifactsDays":30}`), OmitState: true},
			} {
				_, err = w.Execute(t.Context(), cmd, domain.Principal{Kind: "human", ID: "operator"})
				if !hasErrorCode(err, "settings_unavailable") {
					t.Errorf("%s expected settings_unavailable, got %v", cmd.Type, err)
				}
				var stored json.RawMessage
				found, readErr := w.store.Get("settings", "default", &stored)
				if readErr != nil || !found || string(stored) != string(before) {
					t.Fatalf("%s overwrote unreadable settings", cmd.Type)
				}
			}
		})
	}
}

func TestCapacityRecoveryPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, whiteboxTestBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	saved := defaults()
	saved.MaxSessions = 0
	saved.IdleTimeoutMinutes = 37
	saved.Retention.RunsDays = 31
	if err := w.store.Set("settings", "default", saved, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(dir, whiteboxTestBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	state, err := reopened.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Capacity.Max != defaults().MaxSessions || state.Settings.IdleTimeoutMinutes != 37 || state.Settings.Retention.RunsDays != 31 {
		t.Fatalf("after capacity recovery, saved idle time and retention should be 37 and 31, got %d and %d", state.Settings.IdleTimeoutMinutes, state.Settings.Retention.RunsDays)
	}
}

func TestCapacityInvalidLimitCannotAuthorizeNewReservation(t *testing.T) {
	w, err := New(t.TempDir(), whiteboxTestBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	invalid := defaults()
	invalid.MaxSessions = 11
	if err := w.store.Set("settings", "default", invalid, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Capacity(t.Context()); err == nil {
		t.Fatal("capacity endpoint trusted invalid limit")
	}
	state, err := w.State(t.Context())
	if err != nil || !state.Capacity.Unavailable || state.Capacity.Available != 0 || state.Settings.MaxSessions != invalid.MaxSessions {
		t.Fatalf("cannot inspect invalid capacity for repair: %v", err)
	}
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.quick", OmitState: true}, domain.Principal{Kind: "human", ID: "operator"})
	if !hasErrorCode(err, "settings_unavailable") {
		t.Errorf("invalid limit did not block new reservation: %v", err)
	}

	if err := w.applyArchiveCookiesToDir(t.Context(), domain.Profile{ID: "fixture"}, t.TempDir(), nil); !hasErrorCode(err, "settings_unavailable") {
		t.Errorf("maintenance ignored invalid limit: %v", err)
	}
	// A person can correct the limit through the normal Settings form.
	_, err = w.Execute(t.Context(), domain.Command{Type: "settings.update", Input: []byte(`{"maxSessions":3}`), OmitState: true}, domain.Principal{Kind: "human", ID: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	current, err := w.State(t.Context())
	if err != nil || current.Capacity.Unavailable || current.Capacity.Max != 3 || current.Capacity.Reserved != 0 || len(current.Profiles) != 0 {
		t.Fatalf("failed admission created state or prevented a repair: %v", err)
	}
}
