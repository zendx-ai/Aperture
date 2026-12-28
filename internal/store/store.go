package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/privatefs"

	_ "modernc.org/sqlite"
)

var ErrInUse = errors.New("workspace already open")

type Store struct {
	db    *sql.DB
	reads *sql.DB
	lock  *sql.DB
}

func sqliteFileURL(path string) url.URL {
	slashPath := filepath.ToSlash(path)
	if runtime.GOOS == "windows" && len(filepath.VolumeName(path)) == 2 && filepath.IsAbs(path) {
		slashPath = "/" + slashPath
	}
	return url.URL{Scheme: "file", Path: slashPath}
}

func sqliteDatabaseName(path string) string {
	if runtime.GOOS == "windows" && filepath.IsAbs(path) {
		fileURL := sqliteFileURL(path)
		return fileURL.String()
	}
	return path
}

// Allow up to 8 MiB of page cache on each of the four read connections.
// This keeps the operation indexes warm without changing writer durability.
func sqliteReadDSN(path string) string {
	fileURL := sqliteFileURL(path)
	fileURL.RawQuery = "_pragma=busy_timeout(5000)&_pragma=query_only(1)&_pragma=cache_size(-8192)"
	return fileURL.String()
}

func Open(path string) (*Store, error) {
	if runtime.GOOS == "windows" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		path = abs
		if err := privatefs.EnsureDir(filepath.Dir(path)); err != nil {
			return nil, err
		}
		for _, suffix := range []string{"", "-journal", "-wal", "-shm", ".lock", ".lock-journal"} {
			if err := privatefs.CheckFile(path+suffix, false); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	_, statErr := os.Stat(path)
	fresh := os.IsNotExist(statErr)
	if statErr != nil && !fresh {
		return nil, statErr
	}
	lock, err := sql.Open("sqlite", sqliteDatabaseName(path+".lock"))
	if err != nil {
		return nil, err
	}
	lock.SetMaxOpenConns(1)
	if _, err = lock.Exec("PRAGMA busy_timeout=0; BEGIN EXCLUSIVE;"); err != nil {
		lock.Close()
		return nil, ErrInUse
	}
	db, err := sql.Open("sqlite", sqliteDatabaseName(path))
	if err != nil {
		lock.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	st := &Store{db: db, lock: lock}
	failed := true
	defer func() {
		if failed {
			st.Close()
		}
	}()
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	if version > schemaVersion {
		return nil, fmt.Errorf("workspace schema %d is newer than supported version %d", version, schemaVersion)
	}
	if runtime.GOOS != "windows" {
		for _, file := range []string{path, path + ".lock"} {
			if err = os.Chmod(file, 0600); err != nil {
				return nil, err
			}
		}
	}
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;"); err != nil {
		return nil, err
	}
	if fresh {
		err = st.Transaction(func(tx *Tx) error {
			_, e := tx.tx.Exec(schema + operationSchema + wave3Schema + proxyIndexSchema + fmt.Sprintf(" PRAGMA user_version=%d;", schemaVersion))
			return e
		})
	} else {
		err = st.migrate(path, version)
	}
	if err != nil {
		return nil, err
	}
	if strings.Contains(path, ":memory:") {
		st.reads = db
	} else {
		reads, err := sql.Open("sqlite", sqliteReadDSN(path))
		if err != nil {
			return nil, err
		}
		reads.SetMaxOpenConns(4)
		st.reads = reads
	}
	if runtime.GOOS != "windows" {
		for _, file := range []string{path + "-wal", path + "-shm", path + ".lock-journal"} {
			if err = os.Chmod(file, 0600); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
	}
	failed = false
	return st, nil
}
func (s *Store) Close() error {
	var readErr error
	if s.reads != nil && s.reads != s.db {
		readErr = s.reads.Close()
	}
	err := s.db.Close()
	s.lock.Exec("ROLLBACK")
	s.lock.Close()
	return errors.Join(readErr, err)
}
func (s *Store) Get(kind, id string, out any) (bool, error) {
	var raw string
	query, args := "SELECT data FROM documents WHERE kind=? AND id=?", []any{kind, id}
	if kind == "operation" {
		query, args = "SELECT data FROM operations WHERE id=?", []any{id}
	}
	err := s.reads.QueryRow(query, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), out)
}
func (s *Store) List(kind string, out any) error {
	query, args := "SELECT data FROM documents WHERE kind=? ORDER BY rowid DESC", []any{kind}
	if kind == "operation" {
		query, args = "SELECT data FROM operations ORDER BY created_at DESC,id DESC", nil
	}
	rows, err := s.reads.Query(query, args...)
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
	if kind == "operation" {
		_, err = exec(`INSERT INTO operations(id,created_at,status,session_id,data)
		 VALUES(?,COALESCE(json_extract(?,'$.createdAt'),''),COALESCE(json_extract(?,'$.status'),''),json_extract(?,'$.sessionId'),?)
		 ON CONFLICT(id) DO UPDATE SET created_at=excluded.created_at,status=excluded.status,session_id=excluded.session_id,data=excluded.data`, id, string(data), string(data), string(data), string(data))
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
	value, _, err := s.LookupSecret(kind, id)
	return value, err
}

// LookupSecret distinguishes a missing document from a document missing its sealed value.
func (s *Store) LookupSecret(kind, id string) (string, bool, error) {
	var value sql.NullString
	err := s.reads.QueryRow("SELECT secret FROM documents WHERE kind=? AND id=?", kind, id).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value.String, true, nil
}
func (s *Store) Remove(kind, id string) error {
	if kind == "operation" {
		_, err := s.db.Exec("DELETE FROM operations WHERE id=?", id)
		return err
	}
	_, err := s.db.Exec("DELETE FROM documents WHERE kind=? AND id=?", kind, id)
	return err
}
func (s *Store) Session(id string, out any) (bool, string, error) {
	var raw string
	var lease sql.NullString
	err := s.reads.QueryRow("SELECT data,lease_hash FROM sessions WHERE id=?", id).Scan(&raw, &lease)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, lease.String, json.Unmarshal([]byte(raw), out)
}
func (s *Store) Sessions(out any) error { return readSessions(s.reads, out) }

func readSessions(q rowsQueryer, out any) error {
	rows, err := q.Query("SELECT data FROM sessions ORDER BY rowid DESC")
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}

func (s *Store) SaveSession(id, profileID, status string, value any, leaseHash *string) error {
	return saveSession(s.db.Exec, id, profileID, status, value, leaseHash)
}

func (t *Tx) SaveSession(id, profileID, status string, value any, leaseHash *string) error {
	return saveSession(t.tx.Exec, id, profileID, status, value, leaseHash)
}

func saveSession(exec func(string, ...any) (sql.Result, error), id, profileID, status string, value any, leaseHash *string) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if leaseHash == nil {
		res, e := exec("UPDATE sessions SET profile_id=?,status=?,data=? WHERE id=?", profileID, status, string(data), id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("session %s missing", id)
		}
		return nil
	}
	_, err = exec("INSERT INTO sessions(id,profile_id,status,data,lease_hash) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET profile_id=excluded.profile_id,status=excluded.status,data=excluded.data,lease_hash=excluded.lease_hash", id, profileID, status, string(data), *leaseHash)
	return err
}
func (s *Store) Request(id string) (hash string, result json.RawMessage, found bool, err error) {
	var raw string
	err = s.reads.QueryRow("SELECT hash,result FROM requests WHERE id=?", id).Scan(&hash, &raw)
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

func (t *Tx) Operation(id string, out *domain.Operation) (bool, error) {
	var raw string
	err := t.tx.QueryRow("SELECT data FROM operations WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), out)
}

func (t *Tx) Set(kind, id string, value any, secret *string) error {
	return set(t.tx.Exec, kind, id, value, secret)
}
func (t *Tx) Remove(kind, id string) error {
	if kind == "operation" {
		_, err := t.tx.Exec("DELETE FROM operations WHERE id=?", id)
		return err
	}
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

// CompleteRequest replaces only the caller's outstanding reservation. A
// duplicate completion cannot overwrite a final result or a replay tombstone.
func (t *Tx) CompleteRequest(id, hash string, reservation, result any) error {
	pending, err := json.Marshal(reservation)
	if err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	updated, err := t.tx.Exec("UPDATE requests SET result=? WHERE id=? AND hash=? AND result=?", string(data), id, hash, string(pending))
	if err != nil {
		return err
	}
	if n, err := updated.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return errors.New("request reservation changed before completion")
	}
	return nil
}

// RemoveRequest deletes only the caller's outstanding reservation.
func (t *Tx) RemoveRequest(id, hash string, reservation any) error {
	pending, err := json.Marshal(reservation)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec("DELETE FROM requests WHERE id=? AND hash=? AND result=?", id, hash, string(pending))
	return err
}

// RecoverRequestsByOutcome transitions abandoned in-progress request reservations
// to a terminal uncertain outcome during workspace startup recovery.
func (s *Store) RecoverRequestsByOutcome(fromOutcome, toOutcome string) error {
	return s.Transaction(func(tx *Tx) error {
		rows, err := tx.tx.Query("SELECT id, result FROM requests")
		if err != nil {
			return err
		}
		type pendingUpdate struct {
			id   string
			data string
		}
		var updates []pendingUpdate
		for rows.Next() {
			var id, raw string
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return err
			}
			var rec map[string]any
			if json.Unmarshal([]byte(raw), &rec) != nil {
				continue
			}
			if rec["outcomeCode"] != fromOutcome {
				continue
			}
			rec["outcomeCode"] = toOutcome
			encoded, err := json.Marshal(rec)
			if err != nil {
				rows.Close()
				return err
			}
			updates = append(updates, pendingUpdate{id: id, data: string(encoded)})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, u := range updates {
			if _, err := tx.tx.Exec("UPDATE requests SET result=? WHERE id=?", u.data, u.id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) EncryptedSecrets() ([]string, error) {
	rows, e := s.reads.Query("SELECT secret FROM documents WHERE secret IS NOT NULL AND secret<>''")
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

func (t *Tx) RemoveSessionsForProfile(profileID string) error {
	_, err := t.tx.Exec("DELETE FROM sessions WHERE profile_id=?", profileID)
	return err
}

func (t *Tx) RemoveSession(id string) error {
	_, err := t.tx.Exec("DELETE FROM sessions WHERE id=?", id)
	return err
}
