package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestProxyIndexMigrationPreservesV5Workspace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(schema + operationSchema + wave3Schema + `
 INSERT INTO documents(kind,id,data,secret) VALUES
 ('proxy','gw','{"id":"gw","name":"Existing","createdAt":"2026-09-01T09:00:00.000Z"}','opaque-fixture'),
 ('profile','office','{"id":"office","proxyId":"gw"}',NULL);
 PRAGMA user_version=5;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := s.ReadState(t.Context())
		if err != nil || snapshot.Data.ProxyCount != 1 || len(snapshot.Data.Proxies) != 1 || snapshot.Data.Proxies[0].ID != "gw" || len(snapshot.Data.Profiles) != 1 || snapshot.Data.Profiles[0].ExpectedProxyIP != "" {
			s.Close()
			t.Fatalf("lost inventory data or added a requirement: %v", err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	matches, err := filepath.Glob(path + ".pre-v6*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("want one preserved v5 backup, got %d", len(matches))
	}
	stat, err := os.Stat(matches[0])
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("missing private backup")
	}
	for _, entry := range []struct {
		file             string
		version, indexes int
	}{{path, 6, 1}, {matches[0], 5, 0}} {
		db, err := sql.Open("sqlite", entry.file)
		if err != nil {
			t.Fatal(err)
		}
		var version, count int
		var integrity, secret, reference string
		if err = db.QueryRow("PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
			t.Fatal("invalid database")
		}
		if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != entry.version {
			t.Fatalf("unexpected database version %d", version)
		}
		if err = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='proxy_created'`).Scan(&count); err != nil || count != entry.indexes {
			t.Fatal("incorrect inventory index")
		}
		if err = db.QueryRow(`SELECT secret FROM documents WHERE kind='proxy' AND id='gw'`).Scan(&secret); err != nil || secret != "opaque-fixture" {
			t.Fatal("changed proxy credential storage")
		}
		if err = db.QueryRow(`SELECT json_extract(data,'$.proxyId') FROM documents WHERE kind='profile' AND id='office'`).Scan(&reference); err != nil || reference != "gw" {
			t.Fatal("changed profile connection")
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
