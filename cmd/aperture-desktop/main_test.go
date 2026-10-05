package main

import (
	"strings"
	"testing"

	"aperture/internal/launch/launchtest"
)

func TestUnknownCommandListsActualVerbs(t *testing.T) {
	err := run([]string{"unknown"})
	if err == nil || strings.Contains(err.Error(), "use desktop") || !strings.Contains(err.Error(), "verify-navigation-boundary") || !strings.Contains(err.Error(), "version") {
		t.Fatalf("incorrect usage: %v", err)
	}
}

func TestServeCleanupExitStatus(t *testing.T) {
	launchtest.ServeCleanupExitStatus(t, main)
}
