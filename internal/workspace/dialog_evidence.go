package workspace

import (
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func (w *Workspace) recordDialogEvidence(sid, observedAt string, dialog *domain.Dialog, event *domain.DialogEvent) error {
	operations, err := w.store.UnsettledOperations()
	if err != nil {
		return err
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		at, err := time.Parse(time.RFC3339Nano, observedAt)
		if err != nil {
			return err
		}
		for _, candidate := range operations {
			if candidate.SessionID == nil || *candidate.SessionID != sid {
				continue
			}
			var op domain.Operation
			found, err := tx.Operation(candidate.ID, &op)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			created, err := time.Parse(time.RFC3339Nano, op.CreatedAt)
			if err != nil || at.Before(created) {
				continue
			}
			if op.CompletedAt != nil {
				completed, err := time.Parse(time.RFC3339Nano, *op.CompletedAt)
				// Operation timestamps have millisecond precision; browser events have nanoseconds.
				if err != nil || at.Truncate(time.Millisecond).After(completed.Truncate(time.Millisecond)) {
					continue
				}
			}
			if op.Status != "running" && op.Status != "uncertain" && op.Status != "waiting" {
				continue
			}
			if dialog != nil {
				copy := *dialog
				op.Dialog = &copy
			}
			if event != nil {
				events := []domain.DialogEvent{}
				if op.DialogEvents != nil {
					events = append(events, (*op.DialogEvents)...)
				}
				events = append(events, *event)
				if len(events) > 50 {
					events = events[len(events)-50:]
				}
				op.DialogEvents = &events
			}
			if err = tx.Set("operation", op.ID, op, nil); err != nil {
				return err
			}
		}
		return nil
	})
}
