package store_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func TestV4MigratesOperationsWithVerifiedBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
	 CREATE TABLE documents(kind TEXT,id TEXT,data TEXT,secret TEXT,PRIMARY KEY(kind,id));
	 PRAGMA user_version=3;
	 WITH RECURSIVE numbers(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM numbers WHERE n<100000)
	 INSERT INTO documents(kind,id,data) SELECT 'operation',printf('op-%06d',n),json_object('id',printf('op-%06d',n),'createdAt','2026-10-10T00:00:00.000Z','status','succeeded','sessionId','session-1','summary','preserved') FROM numbers;`)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { saved.Close() }()
	backup, err := os.ReadFile(path + ".pre-v4")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path + ".pre-v4")
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("backup mode: %v %v", info, err)
	}
	prior, err := sql.Open("sqlite", path+".pre-v4")
	if err != nil {
		t.Fatal(err)
	}
	var count, version int
	var check string
	if err = prior.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
		t.Fatalf("backup: %s %v", check, err)
	}
	if err = prior.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 3 {
		t.Fatalf("backup version %d: %v", version, err)
	}
	if err = prior.QueryRow("SELECT count(*) FROM documents WHERE kind='operation'").Scan(&count); err != nil || count != 100000 {
		t.Fatalf("backup count %d: %v", count, err)
	}
	prior.Close()
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatalf("version %d: %v", version, err)
	}
	if err = db.QueryRow("SELECT count(*) FROM documents WHERE kind='operation'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("legacy operations %d: %v", count, err)
	}
	var ops []domain.Operation
	if err = saved.List("operation", &ops); err != nil || len(ops) != 100000 {
		t.Fatalf("operations %d: %v", len(ops), err)
	}
	for i, op := range ops {
		if op.ID != fmt.Sprintf("op-%06d", 100000-i) || op.Summary != "preserved" {
			t.Fatalf("operation changed at %d: %+v", i, op)
		}
	}
	updated := ops[0]
	updated.Status = "uncertain"
	if err = saved.Transaction(func(tx *store.Tx) error { return tx.Set("operation", updated.ID, updated, nil) }); err != nil {
		t.Fatal(err)
	}
	var read domain.Operation
	if ok, err := saved.Get("operation", updated.ID, &read); err != nil || !ok || read.Status != "uncertain" {
		t.Fatalf("updated operation: %+v %v %t", read, err, ok)
	}
	if err = saved.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// The deferred Close follows the reopened store.
	after, err := os.ReadFile(path + ".pre-v4")
	if err != nil || !bytes.Equal(backup, after) {
		t.Fatal("reopen changed backup")
	}
}
