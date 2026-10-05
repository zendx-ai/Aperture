package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

var ErrInUse = errors.New("workspace already open")

type Store struct {
	db   *sql.DB
	lock *sql.DB
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock, err := sql.Open("sqlite", path+".lock")
	if err != nil {
		return nil, err
	}
	lock.SetMaxOpenConns(1)
	if _, err = lock.Exec("PRAGMA busy_timeout=0; BEGIN EXCLUSIVE;"); err != nil {
		lock.Close()
		return nil, ErrInUse
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		lock.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	if version > 2 {
		db.Close()
		lock.Close()
		return nil, fmt.Errorf("workspace schema %d is newer than supported version 2", version)
	}
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;"); err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	schema := `
 CREATE TABLE IF NOT EXISTS documents (kind TEXT NOT NULL, id TEXT NOT NULL, data TEXT NOT NULL, secret TEXT, PRIMARY KEY(kind,id));
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY, profile_id TEXT NOT NULL, status TEXT NOT NULL, data TEXT NOT NULL, lease_hash TEXT);
 CREATE UNIQUE INDEX IF NOT EXISTS one_active_profile ON sessions(profile_id) WHERE status IN ('starting','running');
 CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, hash TEXT NOT NULL, result TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS run_records (sequence INTEGER PRIMARY KEY AUTOINCREMENT, run_id TEXT NOT NULL, record_id TEXT NOT NULL, source_key TEXT NOT NULL, digest TEXT NOT NULL, data TEXT NOT NULL, UNIQUE(run_id,record_id)); CREATE INDEX IF NOT EXISTS run_records_page ON run_records(run_id,sequence); CREATE INDEX IF NOT EXISTS run_records_key ON run_records(run_id,source_key); CREATE TABLE IF NOT EXISTS run_events (sequence INTEGER PRIMARY KEY AUTOINCREMENT,run_id TEXT NOT NULL,data TEXT NOT NULL); CREATE INDEX IF NOT EXISTS run_events_page ON run_events(run_id,sequence); CREATE TABLE IF NOT EXISTS run_pages(run_id TEXT NOT NULL,page_sequence INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(run_id,page_sequence)); PRAGMA user_version=2;`
	st := &Store{db: db, lock: lock}
	if err = st.Transaction(func(tx *Tx) error { _, e := tx.tx.Exec(schema); return e }); err != nil {
		db.Close()
		lock.Close()
		return nil, err
	}
	os.Chmod(path, 0600)
	return &Store{db: db, lock: lock}, nil
}
func (s *Store) Close() error {
	err := s.db.Close()
	s.lock.Exec("ROLLBACK")
	s.lock.Close()
	return err
}
func (s *Store) Get(kind, id string, out any) (bool, error) {
	var raw string
	err := s.db.QueryRow("SELECT data FROM documents WHERE kind=? AND id=?", kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), out)
}
func (s *Store) List(kind string, out any) error {
	rows, err := s.db.Query("SELECT data FROM documents WHERE kind=? ORDER BY rowid DESC", kind)
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}

func decodeRows(rows *sql.Rows, out any) error {
	defer rows.Close()
	var data bytes.Buffer
	data.WriteByte('[')
	first := true
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if !first {
			data.WriteByte(',')
		}
		first = false
		data.WriteString(raw)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	data.WriteByte(']')
	return json.Unmarshal(data.Bytes(), out)
}

func (s *Store) Set(kind, id string, value any, secret *string) error {
	return set(s.db.Exec, kind, id, value, secret)
}
func set(exec func(string, ...any) (sql.Result, error), kind, id string, value any, secret *string) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if secret == nil {
		_, err = exec("INSERT INTO documents(kind,id,data) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data", kind, id, string(data))
	} else {
		_, err = exec("INSERT INTO documents(kind,id,data,secret) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data,secret=excluded.secret", kind, id, string(data), *secret)
	}
	return err
}
func (s *Store) Secret(kind, id string) (string, error) {
	var value sql.NullString
	err := s.db.QueryRow("SELECT secret FROM documents WHERE kind=? AND id=?", kind, id).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return value.String, nil
}
func (s *Store) Remove(kind, id string) error {
	_, err := s.db.Exec("DELETE FROM documents WHERE kind=? AND id=?", kind, id)
	return err
}
func (s *Store) Session(id string, out any) (bool, string, error) {
	var raw string
	var lease sql.NullString
	err := s.db.QueryRow("SELECT data,lease_hash FROM sessions WHERE id=?", id).Scan(&raw, &lease)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, lease.String, json.Unmarshal([]byte(raw), out)
}
func (s *Store) Sessions(out any) error {
	rows, err := s.db.Query("SELECT data FROM sessions ORDER BY rowid DESC")
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}

func (s *Store) SaveSession(id, profileID, status string, value any, leaseHash *string) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if leaseHash == nil {
		res, e := s.db.Exec("UPDATE sessions SET profile_id=?,status=?,data=? WHERE id=?", profileID, status, string(data), id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("session %s missing", id)
		}
		return nil
	}
	_, err = s.db.Exec("INSERT INTO sessions(id,profile_id,status,data,lease_hash) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET profile_id=excluded.profile_id,status=excluded.status,data=excluded.data,lease_hash=excluded.lease_hash", id, profileID, status, string(data), *leaseHash)
	return err
}
func (s *Store) Request(id string) (hash string, result json.RawMessage, found bool, err error) {
	var raw string
	err = s.db.QueryRow("SELECT hash,result FROM requests WHERE id=?", id).Scan(&hash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	return hash, json.RawMessage(raw), true, nil
}

// Transaction makes a multi-document state transition durable as one SQLite commit.
func (s *Store) Transaction(run func(*Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	wrapped := &Tx{tx}
	if err = run(wrapped); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

type Tx struct{ tx *sql.Tx }

func (t *Tx) Set(kind, id string, value any, secret *string) error {
	return set(t.tx.Exec, kind, id, value, secret)
}
func (t *Tx) Remove(kind, id string) error {
	_, err := t.tx.Exec("DELETE FROM documents WHERE kind=? AND id=?", kind, id)
	return err
}
func (t *Tx) SaveRequest(id, hash string, result any) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec("INSERT INTO requests(id,hash,result) VALUES(?,?,?)", id, hash, string(data))
	return err
}

func (s *Store) EncryptedSecrets() ([]string, error) {
	rows, e := s.db.Query("SELECT secret FROM documents WHERE secret IS NOT NULL AND secret<>''")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var value string
		if e := rows.Scan(&value); e != nil {
			return nil, e
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
