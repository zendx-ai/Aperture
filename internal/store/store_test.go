package store_test

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRejectsNewerSchemaBeforeMutating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE future_state(value TEXT); INSERT INTO future_state VALUES('retained'); PRAGMA user_version=3;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := store.Open(path)
	if opened != nil {
		opened.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "workspace schema 3 is newer than supported version 2") {
		t.Errorf("newer workspace opened: %v", err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var tables int
	if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 1 {
		t.Errorf("newer schema gained tables: %d, want 1", tables)
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 3 {
		t.Errorf("newer version changed to %d", version)
	}
	var journal string
	if err = db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if journal != "delete" {
		t.Errorf("newer journal changed to %q", journal)
	}
}

func TestOpenInitializesRunStorage(t *testing.T) {
	saved, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	err = saved.Transaction(func(tx *store.Tx) error {
		if e := tx.AddRunRecord("run", domain.CapturedRecord{ID: "record", SourceKey: "key", ContentDigest: "digest"}); e != nil {
			return e
		}
		if e := tx.AddRunPage("run", 1, map[string]any{"rows": 1}); e != nil {
			return e
		}
		return tx.AddRunEvent(domain.RunEvent{RunID: "run", Kind: "page-committed"})
	})
	if err != nil {
		t.Fatalf("Open left Run schema unavailable: %v", err)
	}
	rows, _, _, total, err := saved.RunRecords("run", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != "record" {
		t.Fatalf("Run storage lost rows: %+v, total %d", rows, total)
	}
}

func TestActiveRunsRetainsTerminalCleanupAndCountsQueuedRuns(t *testing.T) {
	saved, err := store.Open(filepath.Join(t.TempDir(), "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	for _, r := range []domain.Run{
		{ID: "queued", Status: domain.RunQueued},
		{ID: "cleanup", Status: domain.RunCompleted, CleanupPending: true},
		{ID: "completed", Status: domain.RunCompleted},
		{ID: "cancelled", Status: domain.RunCancelled},
		{ID: "failed", Status: domain.RunFailed},
		{ID: "uncertain", Status: domain.RunUncertain},
	} {
		if err = saved.Set("run", r.ID, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	active, err := saved.ActiveRuns()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 || active[0].ID != "queued" || active[1].ID != "cleanup" {
		t.Fatalf("active Runs: %+v", active)
	}
	queued, err := saved.CountRuns(domain.RunQueued)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("queued count = %d, want 1", queued)
	}
}
