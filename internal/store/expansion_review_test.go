package store_test

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/store"
)

func legacyWorkspace(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`DROP TABLE operations; DROP INDEX collection_summaries; PRAGMA user_version=2; INSERT INTO documents VALUES('profile','legacy','{"id":"legacy","mode":"quick","notes":"original"}',NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInterruptedMigrationBackupDoesNotBlockStartup(t *testing.T) {
	path := legacyWorkspace(t)
	partial := []byte("interrupted backup")
	for _, suffix := range []string{".pre-v3", ".pre-v3.tmp"} {
		if err := os.WriteFile(path+suffix, partial, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.Open(path)
	if err != nil {
		t.Fatalf("interrupted backup blocked startup: %v", err)
	}
	defer s.Close()
	got, err := os.ReadFile(path + ".pre-v3")
	if err != nil || !bytes.Equal(got, partial) {
		t.Fatalf("existing backup changed: %q %v", got, err)
	}
	assertBackupNote(t, path+".pre-v3.1", "original")
}

func assertBackupNote(t *testing.T, path, want string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var note, check string
	var version int
	if err = db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("backup check: %q %v", check, err)
	}
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 2 {
		t.Fatalf("backup version: %d %v", version, err)
	}
	if err = db.QueryRow(`SELECT json_extract(data,'$.notes') FROM documents WHERE id='legacy'`).Scan(&note); err != nil || note != want {
		t.Fatalf("backup note = %q, want %q: %v", note, want, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("backup mode: %v %v", info, err)
	}
}

func TestMigrationRetryBacksUpCurrentDataWithoutReplacingOlderBackup(t *testing.T) {
	path := legacyWorkspace(t)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TRIGGER migration_failure BEFORE UPDATE ON documents BEGIN SELECT RAISE(ABORT,'simulated failure'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := store.Open(path)
	if s != nil {
		s.Close()
	}
	if err == nil {
		t.Fatal("expected migration failure")
	}
	before, err := os.ReadFile(path + ".pre-v3")
	if err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`DROP TRIGGER migration_failure; UPDATE documents SET data=json_set(data,'$.notes','after rollback');`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	after, err := os.ReadFile(path + ".pre-v3")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("older backup changed")
	}
	assertBackupNote(t, path+".pre-v3.1", "after rollback")
}
