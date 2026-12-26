package browser

import (
	"context"

	"aperture/internal/domain"
)

type expectedDispatchKey struct{}

func (s *running) checkExpectedTarget(ctx context.Context) error {
	target, guarded := domain.ExpectedTargetFromContext(ctx)
	if !guarded {
		return nil
	}
	s.mu.Lock()
	active, page := s.active, s.pages[target.PageID]
	s.mu.Unlock()
	if active != target.PageID || page == nil || page.rev() != target.Revision {
		return failure("stale_target", "The active page or document changed. Review the current window before retrying.")
	}
	return nil
}

func checkExpectedDispatch(ctx context.Context) error {
	s, guarded := ctx.Value(expectedDispatchKey{}).(*running)
	if !guarded {
		return nil
	}
	if state, ok := ctx.Value(dispatchContextKey{}).(*dispatchState); ok && state.attempted {
		return nil
	}
	return s.checkExpectedTarget(ctx)
}

func expectedPageID(ctx context.Context) string {
	target, _ := domain.ExpectedTargetFromContext(ctx)
	return target.PageID
}
