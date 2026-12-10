package workspace

import (
	"context"

	"aperture/internal/domain"
)

func (w *Workspace) pickCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var data domain.CommandData
	if err := human(p); err != nil {
		return data, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()

	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return data, err
	}
	pr, ok := w.runtime.(domain.PickerRuntime)
	if !ok {
		return data, fail("not_implemented", "Element picking is unavailable in this browser runtime.", 501)
	}
	call, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	if err != nil {
		return data, err
	}
	defer cancel()

	var origins []string
	if c.AllowedOrigins != nil {
		origins = *c.AllowedOrigins
	}
	input := domain.PickInput{
		SessionID:      c.SessionID,
		PageID:         c.PageID,
		Point:          c.Point,
		Ref:            c.Ref,
		Within:         c.Within,
		Revision:       c.Revision,
		AllowedOrigins: origins,
	}
	res, err := pr.Pick(domain.HumanInputContext(call), c.SessionID, input)
	if err == nil {
		err = call.Err()
	}
	if err == nil {
		err = w.checkGeneration(c.SessionID, p, generation, c.Lease)
	}
	if err != nil {
		if scopeErr := w.attentionForScopeError(c.SessionID, err); scopeErr != nil {
			return data, scopeErr
		}
		return data, asError(err)
	}
	data.Pick = &res
	return data, nil
}
