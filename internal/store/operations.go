package store

import (
	"aperture/internal/domain"
	"database/sql"
)

// The state fast path must include every status retained beyond the last 50.
const unsettledStatuses = "('running','waiting','uncertain')"

func (s *Store) UnsettledOperations() ([]domain.Operation, error) {
	rows, err := s.reads.Query("SELECT data FROM operations WHERE status IN " + unsettledStatuses + " ORDER BY created_at DESC,id DESC")
	if err != nil {
		return nil, err
	}
	items := []domain.Operation{}
	err = decodeRows(rows, &items)
	return items, err
}

func stateOperations(tx *sql.Tx, unsettled bool) ([]domain.Operation, int, error) {
	var total int
	if err := tx.QueryRow("SELECT count(*) FROM operations").Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT data FROM operations ORDER BY created_at DESC,id DESC LIMIT 50`
	if unsettled {
		query = `SELECT data FROM (
	 SELECT data,created_at,id FROM operations WHERE status IN ` + unsettledStatuses + `
	 UNION ALL SELECT data,created_at,id FROM (
	 SELECT data,created_at,id FROM operations WHERE status NOT IN ` + unsettledStatuses + ` ORDER BY created_at DESC,id DESC LIMIT 50
	 )) ORDER BY created_at DESC,id DESC`
	}
	rows, err := tx.Query(query)
	if err != nil {
		return nil, 0, err
	}
	items := []domain.Operation{}
	err = decodeRows(rows, &items)
	return items, total, err
}

func (s *Store) Operations(createdAt, id, status, sessionID string, limit int) ([]domain.Operation, error) {
	query := "SELECT data FROM operations WHERE 1=1"
	args := []any{}
	if id != "" {
		query += " AND (created_at,id)<(?,?)"
		args = append(args, createdAt, id)
	}
	if status != "" {
		query += " AND status=?"
		args = append(args, status)
	}
	if sessionID != "" {
		query += " AND session_id=?"
		args = append(args, sessionID)
	}
	query += " ORDER BY created_at DESC,id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.reads.Query(query, args...)
	if err != nil {
		return nil, err
	}
	items := []domain.Operation{}
	err = decodeRows(rows, &items)
	return items, err
}
