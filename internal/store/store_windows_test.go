package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/privatefs"
)

func TestWindowsSQLiteReadWriteReopenAndMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Aperture 雪 #%2f & data", "workspace.sqlite")
	dsn := sqliteReadDSN(path)
	for _, want := range []string{"file:///", "%20", "%E9%9B%AA", "%23", "%252f", "?_pragma="} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("SQLite read URI %q does not contain %q", dsn, want)
		}
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Set("test", "record", "original", nil); err != nil {
		t.Fatal(err)
	}
	var value string
	if ok, err := st.Get("test", "record", &value); err != nil || !ok || value != "original" {
		t.Fatalf("read pool could not open the writer's SQLite file: %t %q %v", ok, value, err)
	}
	if second, err := Open(path); !errors.Is(err, ErrInUse) {
		if second != nil {
			second.Close()
		}
		t.Fatalf("simultaneous open gave %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", sqliteDatabaseName(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DROP INDEX proxy_created; PRAGMA user_version=5")
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if ok, err := st.Get("test", "record", &value); err != nil || !ok || value != "original" {
		t.Fatalf("migration lost a saved row: %t %q %v", ok, value, err)
	}
	backup := path + ".pre-v6"
	if err := privatefs.CheckFile(backup, true); err != nil {
		t.Fatalf("migration backup was not published privately: %v", err)
	}
	if err := verifyBackup(backup, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".pre-v6.1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected second migration backup: %v", err)
	}
}
