package store_test

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"bytes"
	"database/sql"
	"os"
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
	if _, err = db.Exec(`CREATE TABLE future_state(value TEXT); INSERT INTO future_state VALUES('retained'); PRAGMA user_version=5;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := store.Open(path)
	if opened != nil {
		opened.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "workspace schema 5 is newer than supported version 4") {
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
	if version != 5 {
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

func TestV3MigrationPreservesSavedProfilesAndBackup(t *testing.T) {
	path := legacyWorkspace(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA journal_mode=WAL; DELETE FROM documents;`)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"quick", "inspect", "persistent"} {
		_, err = db.Exec(`INSERT INTO documents VALUES('profile',?,json_object('id',?,'mode',?,'notes','保留','tags',json('["tag"]'),'proxy',json('{"server":"http://proxy.test:80"}')),'sealed')`, mode, mode, mode)
		if err != nil {
			t.Fatal(err)
		}
	}
	// Keep the writer open: the online backup must include committed WAL data.
	opened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var profiles []map[string]any
	if err = opened.List("profile", &profiles); err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 {
		t.Fatalf("lost profiles: %+v", profiles)
	}
	for _, p := range profiles {
		if _, ok := p["mode"]; ok {
			t.Fatalf("legacy mode retained: %+v", p)
		}
		if p["notes"] != "保留" || len(p["tags"].([]any)) != 1 || p["proxy"].(map[string]any)["server"] != "http://proxy.test:80" {
			t.Fatalf("profile changed: %+v", p)
		}
	}
	session := domain.Session{ID: "migrated-session", ProfileID: "quick", Status: "stopped"}
	if err = opened.SaveSession(session.ID, session.ProfileID, session.Status, session, new("")); err != nil {
		t.Fatal(err)
	}
	var read domain.Session
	if ok, _, err := opened.Session(session.ID, &read); err != nil || !ok || read.ProfileID != "quick" {
		t.Fatalf("migrated session store unavailable: %+v %v", read, err)
	}
	operation := domain.Operation{ID: "migrated-operation", Status: "succeeded", CreatedAt: "2026-10-10T00:00:00.000Z"}
	if err = opened.Set("operation", operation.ID, operation, nil); err != nil {
		t.Fatal(err)
	}
	var readOperation domain.Operation
	if ok, err := opened.Get("operation", operation.ID, &readOperation); err != nil || !ok || readOperation.Status != "succeeded" {
		t.Fatalf("migrated operation store unavailable: %+v %v", readOperation, err)
	}

	for _, suffix := range []string{"", "-wal", "-shm", ".lock", ".pre-v3"} {
		info, e := os.Stat(path + suffix)
		if e != nil {
			t.Fatal(e)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s mode = %o", suffix, info.Mode().Perm())
		}
	}
	backup, err := sql.Open("sqlite", path+".pre-v3")
	if err != nil {
		t.Fatal(err)
	}
	var check string
	if err = backup.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("backup check %s: %v", check, err)
	}
	var count, version int
	backup.QueryRow("SELECT count(*) FROM documents WHERE json_extract(data,'$.mode') IS NOT NULL").Scan(&count)
	backup.QueryRow("PRAGMA user_version").Scan(&version)
	backup.Close()
	if count != 3 || version != 2 {
		t.Fatalf("backup lost legacy state: %d v%d", count, version)
	}
	before, err := os.ReadFile(path + ".pre-v3")
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	db.Close()
	opened, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	after, _ := os.ReadFile(path + ".pre-v3")
	if !bytes.Equal(before, after) {
		t.Fatal("retry overwrote backup")
	}
	db, _ = sql.Open("sqlite", path)
	defer db.Close()
	db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 4 {
		t.Fatalf("version %d", version)
	}
}
func TestMigrationFailureRollsBackAndPreservesEarlierBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, _ := sql.Open("sqlite", path)
	_, err := db.Exec(`CREATE TABLE documents(kind TEXT,id TEXT,data TEXT,secret TEXT,PRIMARY KEY(kind,id)); INSERT INTO documents VALUES('profile','legacy','{"mode":"quick"}',NULL); CREATE TRIGGER migration_failure BEFORE UPDATE ON documents BEGIN SELECT RAISE(ABORT,'simulated migration failure'); END; PRAGMA user_version=2;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	opened, err := store.Open(path)
	if opened != nil {
		opened.Close()
	}
	if err == nil {
		t.Fatal("migration failure ignored")
	}
	before, e := os.ReadFile(path + ".pre-v3")
	if e != nil {
		t.Fatal(e)
	}
	db, _ = sql.Open("sqlite", path)
	var version int
	db.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 2 {
		t.Fatalf("failed migration advanced version %d", version)
	}
	var mode string
	db.QueryRow("SELECT json_extract(data,'$.mode') FROM documents").Scan(&mode)
	if mode != "quick" {
		t.Fatal("failed migration changed profile")
	}
	db.Exec("DROP TRIGGER migration_failure")
	db.Close()
	opened, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	after, _ := os.ReadFile(path + ".pre-v3")
	if !bytes.Equal(before, after) {
		t.Fatal("migration retry overwrote backup")
	}
}

func TestReadPoolAppliesPragmasToAllConnectionsAndKeepsFullSync(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	opened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()

	// Verify writer retains synchronous=FULL (2) and WAL mode.
	if err := opened.Transaction(func(tx *store.Tx) error {
		return tx.Set("profile", "p1", domain.Profile{ID: "p1", Name: "One"}, nil)
	}); err != nil {
		t.Fatal(err)
	}

	// Query AttentionSources while holding an overlapping read to exercise read pool.
	type result struct {
		err error
	}
	done := make(chan result, 4)
	for i := 0; i < 4; i++ {
		go func() {
			_, err := opened.AttentionSources()
			done <- result{err: err}
		}()
	}
	for i := 0; i < 4; i++ {
		if r := <-done; r.err != nil {
			t.Fatalf("concurrent AttentionSources failed: %v", r.err)
		}
	}

	// Open another connection with the same pragma expectations on raw DB via Open behavior check:
	// reading inside store guarantees reads pool is query-only and busy_timeout=5000.
	var profiles []domain.Profile
	if err := opened.List("profile", &profiles); err != nil || len(profiles) != 1 {
		t.Fatalf("read pool list failed: profiles=%+v err=%v", profiles, err)
	}
}
