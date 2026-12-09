package store

import (
	"aperture/internal/domain"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"modernc.org/sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("aperture_operation_evidence_revision", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		var op domain.Operation
		if err := json.Unmarshal([]byte(args[0].(string)), &op); err != nil {
			return nil, err
		}
		return int64(domain.AttentionEvidenceRevision(op)), nil
	})
}

type AttentionSources struct {
	Sessions        []domain.Session
	Proposals       []domain.Proposal
	Operations      []domain.Operation
	Runs            []domain.RunSummary
	Reconciliations []domain.Reconciliation
}

// One read snapshot prevents a proposal/receipt transition from splitting an inbox item.
func (s *Store) AttentionSources() (AttentionSources, error) {
	var sources AttentionSources
	tx, err := s.reads.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return sources, err
	}
	defer tx.Rollback()
	for _, read := range []struct {
		query string
		into  any
	}{
		{`SELECT data FROM sessions WHERE status='running' OR json_extract(data,'$.control')='attention'`, &sources.Sessions},
		{`SELECT data FROM documents WHERE kind='proposal' AND json_extract(data,'$.status') IN ('pending','uncertain')`, &sources.Proposals},
		{`SELECT o.data FROM operations o WHERE o.status='uncertain' AND NOT EXISTS (SELECT 1 FROM documents r WHERE r.kind='reconciliation' AND json_extract(r.data,'$.itemId')='operation:'||o.id AND json_extract(r.data,'$.revision')=aperture_operation_evidence_revision(json_object('type',json_extract(o.data,'$.type'),'status',json_extract(o.data,'$.status'),'detail',json_extract(o.data,'$.detail'),'completedAt',json_extract(o.data,'$.completedAt'),'dialog',json_extract(o.data,'$.dialog'),'dialogEvents',json_extract(o.data,'$.dialogEvents'))))`, &sources.Operations},
		{`SELECT json_object('id',id,'taskId',json_extract(data,'$.taskId'),'name',json_extract(data,'$.name'),'status',json_extract(data,'$.status'),'epoch',json_extract(data,'$.epoch'),'sessionId',json_extract(data,'$.sessionId'),'progress',json_extract(data,'$.progress'),'result',json_extract(data,'$.result'),'createdAt',json_extract(data,'$.createdAt'),'attention',json_extract(data,'$.attention')) FROM documents WHERE kind='run' AND (json_extract(data,'$.status') IN ('waiting-human','uncertain') OR (json_extract(data,'$.status')='paused' AND json_extract(data,'$.attention') IS NOT NULL AND COALESCE(json_extract(data,'$.attention.resolvedAt'),'')=''))`, &sources.Runs},
		{`SELECT data FROM documents WHERE kind='reconciliation' AND (json_extract(data,'$.itemId') LIKE 'proposal:%' OR json_extract(data,'$.itemId') LIKE 'run:%')`, &sources.Reconciliations},
	} {
		rows, err := tx.Query(read.query)
		if err != nil {
			return sources, err
		}
		if err := decodeRows(rows, read.into); err != nil {
			return sources, err
		}
	}
	return sources, tx.Commit()
}

func (t *Tx) OperationReconciled(id string, revision int) (bool, error) {
	var count int
	err := t.tx.QueryRow(`SELECT COUNT(*) FROM documents WHERE kind='reconciliation' AND json_extract(data,'$.itemId')=? AND json_extract(data,'$.revision')=?`, "operation:"+id, revision).Scan(&count)
	return count > 0, err
}
func (s *Store) Reconciliations(out *[]domain.Reconciliation) error {
	rows, err := s.reads.Query(`SELECT data FROM documents WHERE kind='reconciliation' ORDER BY json_extract(data,'$.at') DESC,id DESC LIMIT 100`)
	if err != nil {
		return err
	}
	return decodeRows(rows, out)
}
func (s *Store) ReconciliationCount() (int, error) {
	var count int
	err := s.reads.QueryRow(`SELECT COUNT(*) FROM documents WHERE kind='reconciliation'`).Scan(&count)
	return count, err
}
