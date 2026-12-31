package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"aperture/internal/domain"
)

// StateSnapshot contains private stored inputs. The workspace still applies
// live browser information, display limits, viewer permissions and redaction.
type StateSnapshot struct {
	Data        domain.WorkspaceState
	Attention   AttentionSources
	HasSettings bool
}

// ReadAdmission uses one snapshot for the session limit and reservations. A
// polling client need not retain settled sessions or load profiles, task history
// or collection summaries. Every session is still validated before filtering.
func (s *Store) ReadAdmission(ctx context.Context, defaults domain.WorkspaceSettings) (domain.WorkspaceSettings, []domain.Session, error) {
	tx, err := s.reads.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return defaults, nil, err
	}
	defer tx.Rollback()
	var settings []byte
	if err = tx.QueryRowContext(ctx, "SELECT (SELECT data FROM documents WHERE kind='settings' AND id='default')").Scan(&settings); err != nil {
		return defaults, nil, err
	}
	if settings != nil {
		var stored domain.WorkspaceSettings
		if err = json.Unmarshal(settings, &stored); err != nil {
			return defaults, nil, err
		}
		defaults = stored
	}
	var sessions []domain.Session
	if sessions, err = readRetainedSessions(tx, 0, false); err != nil {
		return defaults, nil, err
	}
	return defaults, sessions, tx.Commit()
}

// RunningSessionIDs selects the browsers to inspect before reading state.
// Avoid decoding every historical session twice during each window refresh.
func (s *Store) RunningSessionIDs(ctx context.Context) ([]string, error) {
	rows, err := s.reads.QueryContext(ctx, "SELECT id FROM sessions WHERE status='running' ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ReadState uses one SQLite snapshot for counts, records and the inbox. The
// transaction ends before any live browser or engine lookup can block it.
func (s *Store) ReadState(ctx context.Context) (StateSnapshot, error) {
	return s.readState(ctx, false)
}

// ReadWorkspaceState retains the workspace display window and every reservation
// or crashed session. Full history remains available through ReadState/Sessions.
func (s *Store) ReadWorkspaceState(ctx context.Context) (StateSnapshot, error) {
	return s.readState(ctx, true)
}

func (s *Store) readState(ctx context.Context, window bool) (StateSnapshot, error) {
	var result StateSnapshot
	tx, err := s.reads.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	state := &result.Data
	if err = readStateDocuments(tx, state); err != nil {
		return StateSnapshot{}, err
	}
	// Use the indexed keys to distinguish an empty section from one
	// requiring a projection. All subsequent queries use this transaction.
	var settings []byte
	var tasks, runs, unsettled bool
	err = tx.QueryRow(`SELECT
   (SELECT data FROM documents WHERE kind='settings' AND id='default'),
   EXISTS(SELECT 1 FROM documents WHERE kind='task'),
   EXISTS(SELECT 1 FROM documents WHERE kind='run'),
   (SELECT COUNT(*) FROM documents WHERE kind='reconciliation'),
   (SELECT COUNT(*) FROM documents WHERE kind='proxy'),
   EXISTS(SELECT 1 FROM operations WHERE status IN `+unsettledStatuses+`)`).
		Scan(&settings, &tasks, &runs, &state.ReconciliationCount, &state.ProxyCount, &unsettled)
	if err != nil {
		return StateSnapshot{}, err
	}
	if state.ProxyCount > 0 {
		state.Proxies, err = proxyWindow(ctx, tx, "", "", 500)
		if err != nil {
			return StateSnapshot{}, err
		}
		state.ProxiesTruncated = len(state.Proxies) < state.ProxyCount
	}
	if settings != nil {
		result.HasSettings = true
		if err = json.Unmarshal(settings, &state.Settings); err != nil {
			return StateSnapshot{}, err
		}
	}
	if window {
		state.Sessions, err = readRetainedSessions(tx, 100, true)
	} else {
		err = readSessions(tx, &state.Sessions)
	}
	if err != nil {
		return StateSnapshot{}, err
	}
	if state.Operations, state.OperationCount, err = stateOperations(tx, unsettled); err != nil {
		return StateSnapshot{}, err
	}
	if state.Collections, err = collectionSummaries(tx); err != nil {
		return StateSnapshot{}, err
	}
	state.Tasks = []domain.TaskSummary{}
	if tasks {
		if state.Tasks, err = taskSummaries(tx); err != nil {
			return StateSnapshot{}, err
		}
	}
	state.Runs = []domain.RunSummary{}
	if runs {
		if state.Runs, err = runSummaries(tx); err != nil {
			return StateSnapshot{}, err
		}
	}
	state.Reconciliations = []domain.Reconciliation{}
	if state.ReconciliationCount != 0 {
		if err = readReconciliations(tx, &state.Reconciliations); err != nil {
			return StateSnapshot{}, err
		}
	}
	if len(state.Sessions) != 0 || len(state.Proposals) != 0 || runs || unsettled {
		if result.Attention, err = attentionSources(tx); err != nil {
			return StateSnapshot{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return StateSnapshot{}, err
	}
	return result, nil
}

type rowsQueryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

// A single ordered scan replaces seven statements. Proxies, collections, runs,
// operations and private document kinds keep their own bounded projections.
func readStateDocuments(tx *sql.Tx, state *domain.WorkspaceState) error {
	rows, err := tx.Query(`SELECT kind,data FROM documents
  WHERE kind IN ('profile','group','template','bulk','proposal','artifact','checkpoint')
  ORDER BY rowid DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	state.Profiles = []domain.Profile{}
	state.Proxies = []domain.Proxy{}
	state.Groups = []domain.Group{}
	state.Templates = []domain.Template{}
	state.BulkOperations = []domain.BulkOperation{}
	state.Proposals = []domain.Proposal{}
	state.Artifacts = []domain.Artifact{}
	state.Checkpoints = []domain.Checkpoint{}
	for rows.Next() {
		var kind string
		var raw sql.RawBytes
		if err := rows.Scan(&kind, &raw); err != nil {
			return err
		}
		switch kind {
		case "profile":
			err = appendDocument(&state.Profiles, raw)
		case "group":
			err = appendDocument(&state.Groups, raw)
		case "template":
			err = appendDocument(&state.Templates, raw)
		case "bulk":
			err = appendDocument(&state.BulkOperations, raw)
		case "proposal":
			err = appendDocument(&state.Proposals, raw)
		case "artifact":
			err = appendDocument(&state.Artifacts, raw)
		case "checkpoint":
			err = appendDocument(&state.Checkpoints, raw)
		}
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

func appendDocument[T any](items *[]T, raw []byte) error {
	var item T
	if err := json.Unmarshal(raw, &item); err != nil {
		return err
	}
	*items = append(*items, item)
	return nil
}

// Decode every row, including omitted history, so malformed or incompatible
// stored fields still fail the read. Reuse the top-level value and avoid the
// aggregate JSON buffer and growing full-history slice used by decodeRows.
// Filtering uses decoded data rather than denormalized SQL status columns.
func readRetainedSessions(q rowsQueryer, settledLimit int, keepCrashed bool) ([]domain.Session, error) {
	rows, err := q.Query("SELECT data FROM sessions ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Empty and small workspaces must not allocate a full history window.
	out := []domain.Session{}
	var session domain.Session
	var raw sql.RawBytes
	settled := 0
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		session = domain.Session{}
		if err := json.Unmarshal(raw, &session); err != nil {
			return nil, err
		}
		if session.ReservesSlot() || (keepCrashed && session.Status == "crashed") {
			out = append(out, session)
		} else if settled < settledLimit {
			out = append(out, session)
			settled++
		}
	}
	return out, rows.Err()
}
