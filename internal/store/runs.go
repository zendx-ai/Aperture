package store

import (
	"aperture/internal/domain"
	"encoding/json"
	"strings"
)

func (t *Tx) AddRunRecord(runID string, r domain.CapturedRecord) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	_, e = t.tx.Exec("INSERT INTO run_records(run_id,record_id,source_key,digest,data) VALUES(?,?,?,?,?)", runID, r.ID, r.SourceKey, r.ContentDigest, string(b))
	return e
}
func (t *Tx) AddRunEvent(event domain.RunEvent) error {
	b, e := json.Marshal(event)
	if e != nil {
		return e
	}
	_, e = t.tx.Exec("INSERT INTO run_events(run_id,data) VALUES(?,?)", event.RunID, string(b))
	return e
}
func (t *Tx) AddRunPage(runID string, page int, value any) error {
	b, e := json.Marshal(value)
	if e != nil {
		return e
	}
	_, e = t.tx.Exec("INSERT INTO run_pages(run_id,page_sequence,data) VALUES(?,?,?)", runID, page, string(b))
	return e
}
func (t *Tx) RemoveRunData(runID string) error {
	for _, stmt := range []struct {
		q string
		v any
	}{
		{"DELETE FROM run_records WHERE run_id=?", runID},
		{"DELETE FROM run_events WHERE run_id=?", runID},
		{"DELETE FROM run_pages WHERE run_id=?", runID},
		{"DELETE FROM documents WHERE kind='run-export' AND instr(id, ':') > 1 AND substr(id, 1, instr(id, ':') - 1)=?", runID},
		{"DELETE FROM documents WHERE kind='run-export-intent' AND json_extract(data,'$.runId')=?", runID},
	} {
		if _, e := t.tx.Exec(stmt.q, stmt.v); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) RunRecord(runID, recordID string) (*domain.CapturedRecord, error) {
	var data string
	e := s.reads.QueryRow("SELECT data FROM run_records WHERE run_id=? AND record_id=?", runID, recordID).Scan(&data)
	if e != nil {
		return nil, e
	}
	var r domain.CapturedRecord
	e = json.Unmarshal([]byte(data), &r)
	return &r, e
}
func (s *Store) RunRecords(runID string, after, snapshot int64, limit int) ([]domain.CapturedRecord, int64, int64, int, error) {
	if snapshot == 0 {
		if e := s.reads.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM run_records WHERE run_id=?", runID).Scan(&snapshot); e != nil {
			return nil, 0, 0, 0, e
		}
	}
	var total int
	if e := s.reads.QueryRow("SELECT COUNT(*) FROM run_records WHERE run_id=? AND sequence<=?", runID, snapshot).Scan(&total); e != nil {
		return nil, 0, 0, 0, e
	}
	rows, e := s.reads.Query("SELECT sequence,data FROM run_records WHERE run_id=? AND sequence>? AND sequence<=? ORDER BY sequence LIMIT ?", runID, after, snapshot, limit)
	if e != nil {
		return nil, 0, 0, 0, e
	}
	defer rows.Close()
	out := []domain.CapturedRecord{}
	last := after
	for rows.Next() {
		var data string
		var r domain.CapturedRecord
		if e = rows.Scan(&last, &data); e != nil {
			return nil, 0, 0, 0, e
		}
		if e = json.Unmarshal([]byte(data), &r); e != nil {
			return nil, 0, 0, 0, e
		}
		out = append(out, r)
	}
	return out, last, snapshot, total, rows.Err()
}
func (s *Store) AllRunRecords(runID string) ([]domain.CapturedRecord, error) {
	rows, e := s.reads.Query("SELECT data FROM run_records WHERE run_id=? ORDER BY sequence", runID)
	if e != nil {
		return nil, e
	}
	var out []domain.CapturedRecord
	e = decodeRows(rows, &out)
	return out, e
}
func (s *Store) RunEvents(runID string, after int64, limit int) ([]domain.RunEvent, int, error) {
	var total int
	if e := s.reads.QueryRow("SELECT COUNT(*) FROM run_events WHERE run_id=?", runID).Scan(&total); e != nil {
		return nil, 0, e
	}
	rows, e := s.reads.Query("SELECT sequence,data FROM run_events WHERE run_id=? AND sequence>? ORDER BY sequence LIMIT ?", runID, after, limit)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []domain.RunEvent{}
	for rows.Next() {
		var sequence int64
		var data string
		var v domain.RunEvent
		if e = rows.Scan(&sequence, &data); e != nil {
			return nil, 0, e
		}
		if e = json.Unmarshal([]byte(data), &v); e != nil {
			return nil, 0, e
		}
		v.Sequence = sequence
		out = append(out, v)
	}
	return out, total, rows.Err()
}

// List metadata without decoding every saved configuration on frequent reads.
func (s *Store) TaskSummaries() ([]domain.TaskSummary, error) { return taskSummaries(s.reads) }

func taskSummaries(q rowsQueryer) ([]domain.TaskSummary, error) {
	rows, e := q.Query(`SELECT json_object('id',id,'name',json_extract(data,'$.name'),'description',json_extract(data,'$.description'),'profileId',json_extract(data,'$.config.profileId'),'revision',json_extract(data,'$.revision'),'archived',json(CASE WHEN json_extract(data,'$.archived')=1 THEN 'true' ELSE 'false' END),'acceptedRunId',json_extract(data,'$.acceptedRunId'),'createdAt',json_extract(data,'$.createdAt'),'updatedAt',json_extract(data,'$.updatedAt')) FROM documents WHERE kind='task' ORDER BY json_extract(data,'$.createdAt') DESC,id DESC`)
	if e != nil {
		return nil, e
	}
	out := []domain.TaskSummary{}
	e = decodeRows(rows, &out)
	return out, e
}
func (s *Store) RunSummaries() ([]domain.RunSummary, error) { return runSummaries(s.reads) }

func runSummaries(q rowsQueryer) ([]domain.RunSummary, error) {
	rows, e := q.Query(`SELECT json_object('id',id,'taskId',json_extract(data,'$.taskId'),'name',json_extract(data,'$.name'),'status',json_extract(data,'$.status'),'epoch',json_extract(data,'$.epoch'),'sessionId',json_extract(data,'$.sessionId'),'progress',json_extract(data,'$.progress'),'result',json_extract(data,'$.result'),'createdAt',json_extract(data,'$.createdAt'),'attention',json_extract(data,'$.attention')) FROM documents WHERE kind='run' ORDER BY json_extract(data,'$.createdAt') DESC,id DESC`)
	if e != nil {
		return nil, e
	}
	out := []domain.RunSummary{}
	e = decodeRows(rows, &out)
	return out, e
}
func (s *Store) ActiveRuns() ([]domain.Run, error) {
	args := make([]any, len(domain.TerminalRunStatuses))
	for i, status := range domain.TerminalRunStatuses {
		args[i] = string(status)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, e := s.reads.Query(`SELECT data FROM documents WHERE kind='run' AND (json_extract(data,'$.status') NOT IN (`+placeholders+`) OR json_extract(data,'$.cleanupPending')=1) ORDER BY rowid`, args...)
	if e != nil {
		return nil, e
	}
	out := []domain.Run{}
	e = decodeRows(rows, &out)
	return out, e
}

func (s *Store) RunRecordWatermark(runID string) (int64, error) {
	var watermark int64
	e := s.reads.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM run_records WHERE run_id=?", runID).Scan(&watermark)
	return watermark, e
}

func (s *Store) CountRuns(status domain.RunStatus) (int, error) {
	var count int
	e := s.reads.QueryRow("SELECT COUNT(*) FROM documents WHERE kind='run' AND json_extract(data,'$.status')=?", string(status)).Scan(&count)
	return count, e
}
