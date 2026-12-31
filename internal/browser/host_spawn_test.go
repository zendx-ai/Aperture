package browser

import (
	"errors"
	"testing"
)

func TestSpawnFailureNamesHostProblem(t *testing.T) {
	for output, code := range map[string]string{
		"[launcher] Failed to get the debug url: No usable sandbox! /home/me/private": "SANDBOX_UNAVAILABLE",
		"Running as root without --no-sandbox is not supported":                       "SANDBOX_UNAVAILABLE",
		"chrome: error while loading shared libraries: libnss3.so":                    "BROWSER_LIBRARIES_MISSING",
	} {
		coded, ok := hostSpawnFailure(errors.New(output)).(*Error)
		if !ok || coded.Code != code || coded.Stage != "spawn" {
			t.Errorf("%q = %v", output, coded)
		}
	}
	if err := hostSpawnFailure(errors.New("exit status 1")); err != nil {
		t.Errorf("unknown failure = %v", err)
	}
}
