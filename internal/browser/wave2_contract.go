package browser

import (
	"context"

	"aperture/internal/domain"
)

// Wave 2 runtime capabilities; each owning ticket replaces its placeholder.

func (r *Runtime) PageInfo(ctx context.Context, id, pageID string) (domain.PageInfo, error) {
	return r.readPageInfo(ctx, id, pageID)
}
