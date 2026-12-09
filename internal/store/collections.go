package store

import (
	"aperture/internal/domain"
	"database/sql"
	"errors"
)

func (s *Store) CollectionSummaries() ([]domain.CollectionSummary, error) {
	tx, err := s.reads.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The index serves summaries without rows. Legacy expected counts alone
	// need a provenance check, in the same snapshot as the summary.
	rows, err := tx.Query(`SELECT json_set(json_remove(data,'$.records'),'$.recordCount',COALESCE(json_array_length(data,'$.records'),0)) FROM documents INDEXED BY collection_summaries WHERE kind='collection' ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	items := []domain.CollectionSummary{}
	if err = decodeRows(rows, &items); err != nil {
		return nil, err
	}
	for i := range items {
		summary := &items[i]
		if summary.ExpectedCount == nil || summary.RecordCount == 0 {
			continue
		}
		var queryKnown bool
		err = tx.QueryRow(`SELECT NOT EXISTS (
          SELECT 1 FROM json_each(data,'$.records') r
          WHERE json_extract(r.value,'$.query') IS NULL OR json_extract(r.value,'$.query') IS NOT json_extract(data,'$.records[0].query')
        ) FROM documents WHERE kind='collection' AND id=?`, summary.ID).Scan(&queryKnown)
		if err != nil {
			return nil, err
		}
		summary.ExpectedCount, summary.TerminationReason = domain.NormalizeCollectionExpectedCount(summary.ExpectedCount, summary.TerminationReason, queryKnown)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) CollectionRecords(id string, after int64, limit int) ([]domain.CollectionRecord, int, bool, error) {
	tx, err := s.reads.Begin()
	if err != nil {
		return nil, 0, false, err
	}
	defer tx.Rollback()
	var total int
	err = tx.QueryRow("SELECT COALESCE(json_array_length(data,'$.records'),0) FROM documents WHERE kind='collection' AND id=?", id).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.Query(`SELECT r.value FROM documents d,json_each(d.data,'$.records') r WHERE d.kind='collection' AND d.id=? AND CAST(r.key AS INTEGER)>=? ORDER BY CAST(r.key AS INTEGER) LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, 0, true, err
	}
	items := []domain.CollectionRecord{}
	err = decodeRows(rows, &items)
	if err == nil {
		err = tx.Commit()
	}
	return items, total, true, err
}
