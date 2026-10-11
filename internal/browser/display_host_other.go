//go:build !darwin

package browser

import (
	"aperture/internal/domain"
	"context"
)

func hostMainDisplay(context.Context) domain.DisplayConfiguration { return defaultDisplay() }
