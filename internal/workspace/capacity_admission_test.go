package workspace

import (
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
