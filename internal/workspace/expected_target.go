package workspace

import (
	"context"

	"aperture/internal/domain"
)

func (w *Workspace) guardExpectedTarget(ctx context.Context, sessionID string, target *domain.ExpectedTarget, p domain.Principal, lease *domain.Lease) (context.Context, error) {
	if target == nil {
		return ctx, nil
	}
	generation, err := w.grant(sessionID, p, lease)
	if err != nil {
		return ctx, err
	}
	stale := func() (context.Context, error) {
		return ctx, fail("stale_target", "The target session, active page or document changed. Review the current window before retrying.", 409)
	}
	if generation != target.Generation {
		return stale()
	}
	info, err := w.runtime.Info(inspectionContext(ctx, p), sessionID)
	if err != nil {
		return ctx, asError(err)
	}
	if info.ActivePageID == nil || *info.ActivePageID != target.PageID {
		return stale()
	}
	for _, page := range info.Pages {
		if page.ID == target.PageID && page.Revision == target.Revision {
			return domain.WithExpectedTarget(ctx, *target), nil
		}
	}
	return stale()
}
