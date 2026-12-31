package main

import (
	"testing"

	"aperture/internal/launch/launchtest"
)

func TestServeCleanupExitStatus(t *testing.T) {
	launchtest.ServeCleanupExitStatus(t, main)
}

func TestServePrivateLink(t *testing.T) {
	launchtest.ServePrivateLink(t, main)
}
