package store

import (
	"context"
	"database/sql"

	"aperture/internal/domain"
)

// Proxies reads the inventory size and requested page from a single snapshot.
func (s *Store) Proxies(ctx context.Context, createdAt, id string, limit int) ([]domain.Proxy, int, error) {
	tx, err := s.reads.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var total int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM documents WHERE kind='proxy'`).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, err := proxyWindow(ctx, tx, createdAt, id, limit)
	if err != nil {
		return nil, 0, err
	}
	if err = tx.Commit(); err != nil {
		return nil, 0, err
	}
	return page, total, nil
}

// The document key breaks ties for entries created by a single import.
// Use the ordered index even without planner statistics on a new workspace.
// Only public metadata is read. Credentials live in a separate column.
func proxyWindow(ctx context.Context, tx *sql.Tx, createdAt, id string, limit int) ([]domain.Proxy, error) {
	query := `SELECT data FROM documents INDEXED BY proxy_created WHERE kind='proxy'`
	var args []any
	if id != "" {
		query += ` AND (` + proxyCreated + `,id)<(?,?)`
		args = append(args, createdAt, id)
	}
	query += ` ORDER BY ` + proxyCreated + ` DESC,id DESC LIMIT ?`
	rows, err := tx.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	var page []domain.Proxy
	if err = decodeRows(rows, &page); err != nil {
		return nil, err
	}
	return page, nil
}
