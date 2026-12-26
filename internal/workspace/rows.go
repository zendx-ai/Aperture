package workspace

import (
	"context"

	"aperture/internal/domain"
)

// Transient reads and saved captures share the same session queue and grant
// fences. Takeover can revoke a queued grant or interrupt a capture in flight.
func (w *Workspace) beginCapture(ctx context.Context, c domain.Command, p domain.Principal) (context.Context, int, func(), error) {
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, 0, nil, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	guarded, err := w.guardExpectedTarget(ctx, c.SessionID, c.ExpectedTarget, p, c.Lease)
	if err != nil {
		m.Unlock()
		return nil, 0, nil, err
	}
	input, cancel, err := w.beginInput(guarded, c.SessionID, p, generation, c.Lease)
	if err != nil {
		m.Unlock()
		return nil, 0, nil, err
	}
	return input, generation, func() { cancel(); m.Unlock() }, nil
}

func (w *Workspace) readRows(ctx context.Context, c domain.Command, p domain.Principal) (*domain.RowPage, error) {
	var query domain.RowQuery
	if err := strict(c.Input, &query); err != nil {
		return nil, err
	}
	if _, err := query.Bounds(); err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	input, generation, done, err := w.beginCapture(ctx, c, p)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := w.runtime.Rows(input, c.SessionID, query)
	if err != nil {
		return nil, asError(err)
	}
	if err = w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
		return nil, err
	}
	if err = input.Err(); err != nil {
		return nil, asError(err)
	}
	rows.Generation = generation
	w.touch(c.SessionID)
	return &rows, nil
}
