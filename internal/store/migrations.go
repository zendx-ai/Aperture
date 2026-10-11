package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

const schemaVersion = 4
const operationSchema = `
 CREATE TABLE operations(id TEXT PRIMARY KEY, created_at TEXT NOT NULL, status TEXT NOT NULL, session_id TEXT, data TEXT NOT NULL);
 CREATE INDEX operations_created ON operations(created_at,id);
 CREATE INDEX operations_status ON operations(status);
 CREATE INDEX collection_summaries ON documents(json_set(json_remove(data,'$.records'),'$.recordCount',COALESCE(json_array_length(data,'$.records'),0))) WHERE kind='collection';`
const schema = `
 CREATE TABLE IF NOT EXISTS documents (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, secret TEXT, PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, status TEXT NOT NULL, data TEXT NOT NULL, lease_hash TEXT);
 CREATE UNIQUE INDEX IF NOT EXISTS one_active_profile ON sessions(profile_id) WHERE status IN ('starting','running');
 CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, hash TEXT NOT NULL, result TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS run_records (sequence INTEGER PRIMARY KEY AUTOINCREMENT, run_id TEXT NOT NULL, record_id TEXT NOT NULL, source_key TEXT NOT NULL, digest TEXT NOT NULL, data TEXT NOT NULL, UNIQUE(run_id,record_id));
 CREATE INDEX IF NOT EXISTS run_records_page ON run_records(run_id,sequence);
 CREATE INDEX IF NOT EXISTS run_records_key ON run_records(run_id,source_key);
 CREATE TABLE IF NOT EXISTS run_events (sequence INTEGER PRIMARY KEY AUTOINCREMENT,run_id TEXT NOT NULL,data TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS run_events_page ON run_events(run_id,sequence);
 CREATE TABLE IF NOT EXISTS run_pages(run_id TEXT NOT NULL,page_sequence INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(run_id,page_sequence));`

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{2, schema},
	{3, `UPDATE documents SET data=json_remove(data,'$.mode','$.disposable') WHERE kind='profile';`},
	{4, operationSchema + `
	 INSERT INTO operations(id,created_at,status,session_id,data)
	 SELECT id,COALESCE(json_extract(data,'$.createdAt'),''),COALESCE(json_extract(data,'$.status'),''),json_extract(data,'$.sessionId'),data FROM documents WHERE kind='operation';
	 DELETE FROM documents WHERE kind='operation';`},
}

func (s *Store) migrate(path string, version int) error {
	for _, m := range migrations {
		if version >= m.version {
			continue
		}
		if err := s.backup(path, version, m.version); err != nil {
			return err
		}
		if err := s.Transaction(func(tx *Tx) error {
			if _, err := tx.tx.Exec(m.sql); err != nil {
				return err
			}
			_, err := tx.tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", m.version))
			return err
		}); err != nil {
			return err
		}
		version = m.version
	}
	return nil
}

func (s *Store) backup(path string, version, target int) error {
	base := fmt.Sprintf("%s.pre-v%d", path, target)
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(base)+".tmp-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err = file.Close(); err != nil {
		return err
	}
	if _, err = s.db.Exec("VACUUM INTO ?", temp); err != nil {
		return err
	}
	if err = verifyBackup(temp, version); err != nil {
		return err
	}
	file, err = os.OpenFile(temp, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = file.Sync()
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for k := 0; ; k++ {
		backup := base
		if k > 0 {
			backup = fmt.Sprintf("%s.%d", base, k)
		}
		// Link publishes only a verified, synced backup and never replaces one.
		if err = os.Link(temp, backup); os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		err = dir.Sync()
		closeErr = dir.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
}

func verifyBackup(path string, version int) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	var check string
	if err = db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("migration backup failed quick_check: %s", check)
	}
	var savedVersion int
	if err = db.QueryRow("PRAGMA user_version").Scan(&savedVersion); err != nil {
		return err
	}
	if savedVersion != version {
		return fmt.Errorf("migration backup version %d does not match workspace version %d", savedVersion, version)
	}
	return nil
}
