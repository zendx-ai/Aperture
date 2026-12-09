package store

import "aperture/internal/domain"

func (s *Store) UnsettledOperations() ([]domain.Operation, error) {
	rows, err := s.reads.Query("SELECT data FROM operations WHERE status IN ('running','waiting','uncertain') ORDER BY created_at DESC,id DESC")
	if err != nil {
		return nil, err
	}
	items := []domain.Operation{}
	err = decodeRows(rows, &items)
	return items, err
}

func (s *Store) StateOperations() ([]domain.Operation, int, error) {
	tx, err := s.reads.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRow("SELECT count(*) FROM operations").Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(`SELECT data FROM (
	 SELECT data,created_at,id FROM operations WHERE status IN ('running','waiting','uncertain')
	 UNION ALL SELECT data,created_at,id FROM (
	 SELECT data,created_at,id FROM operations WHERE status NOT IN ('running','waiting','uncertain') ORDER BY created_at DESC,id DESC LIMIT 50
	 )) ORDER BY created_at DESC,id DESC`)
	if err != nil {
		return nil, 0, err
	}
	items := []domain.Operation{}
	err = decodeRows(rows, &items)
	if err == nil {
		err = tx.Commit()
	}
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
