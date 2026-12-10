package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"aperture/internal/domain"
)

type RequestTombstone struct {
	Command      string
	Client       string
	CredentialID string
	OutcomeCode  string
	PrunedAt     string
}

func (t *Tx) Get(kind, id string, out any) (bool, error) {
	if kind == "operation" {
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
	var raw string
	err := t.tx.QueryRow("SELECT data FROM documents WHERE kind=? AND id=?", kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(raw), out)
}

func (t *Tx) List(kind string, out any) error {
	query, args := "SELECT data FROM documents WHERE kind=? ORDER BY rowid DESC", []any{kind}
	if kind == "operation" {
		query, args = "SELECT data FROM operations ORDER BY created_at DESC, id DESC", nil
	}
	rows, err := t.tx.Query(query, args...)
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}

func (t *Tx) ListAllOperations() ([]domain.Operation, error) {
	rows, err := t.tx.Query("SELECT data FROM operations ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	out := []domain.Operation{}
	err = decodeRows(rows, &out)
	return out, err
}

func (t *Tx) Sessions(out any) error {
	rows, err := t.tx.Query("SELECT data FROM sessions ORDER BY rowid DESC")
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}

func (t *Tx) MarkRequestsPrunedForOperation(opID string, info RequestTombstone) (int, error) {
	return t.markRequestsPruned(
		"json_extract(result,'$.operationId')=? OR json_extract(result,'$.binding.operationId')=? OR json_extract(result,'$.proposalId')=?",
		[]any{opID, opID, opID},
		info,
	)
}

func (t *Tx) MarkRequestsPrunedForRun(runID string, info RequestTombstone) (int, error) {
	return t.markRequestsPruned("json_extract(result,'$.runId')=?", []any{runID}, info)
}

func (t *Tx) MarkRequestsPrunedForArtifact(artifactID string, info RequestTombstone) (int, error) {
	return t.markRequestsPruned(
		"json_extract(result,'$.artifactId')=? OR json_extract(result,'$.cookieImport.backupArtifactId')=?",
		[]any{artifactID, artifactID},
		info,
	)
}

func (t *Tx) markRequestsPruned(where string, args []any, info RequestTombstone) (int, error) {
	rows, err := t.tx.Query("SELECT id, result FROM requests WHERE json_extract(result,'$.prunedAt') IS NULL AND ("+where+")", args...)
	if err != nil {
		return 0, err
	}
	type pendingUpdate struct {
		id  string
		raw string
	}
	var updates []pendingUpdate
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return 0, err
		}
		var prev struct {
			Command      string `json:"command"`
			Client       string `json:"client"`
			CredentialID string `json:"credentialId"`
			OutcomeCode  string `json:"outcomeCode"`
		}
		_ = json.Unmarshal([]byte(raw), &prev)
		tombstone := map[string]any{
			"prunedAt": info.PrunedAt,
		}
		if cmd := firstNonEmpty(info.Command, prev.Command); cmd != "" {
			tombstone["command"] = cmd
		}
		if cli := firstNonEmpty(info.Client, prev.Client); cli != "" {
			tombstone["client"] = cli
		}
		if cred := firstNonEmpty(info.CredentialID, prev.CredentialID); cred != "" {
			tombstone["credentialId"] = cred
		}
		if code := firstNonEmpty(info.OutcomeCode, prev.OutcomeCode); code != "" {
			tombstone["outcomeCode"] = code
		}
		encoded, err := json.Marshal(tombstone)
		if err != nil {
			rows.Close()
			return 0, err
		}
		updates = append(updates, pendingUpdate{id: id, raw: string(encoded)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	for _, u := range updates {
		if _, err := t.tx.Exec("UPDATE requests SET result=? WHERE id=?", u.raw, u.id); err != nil {
			return 0, err
		}
	}
	return len(updates), nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
