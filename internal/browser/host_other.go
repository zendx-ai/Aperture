//go:build !linux

package browser

import (
	"context"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/launcher"
)

func hostLaunchReady() error { return nil }

func applyHostSwitches(*launcher.Launcher, domain.DisplayMode) {}

// Only Linux servers need a virtual display; other hosts have a desktop.
type virtualDisplay struct {
	env    []string
	config domain.DisplayConfiguration
}

func openVirtualDisplay(context.Context, domain.RuntimeLaunch) (*virtualDisplay, error) {
	return nil, nil
}

func (*virtualDisplay) close() {}
