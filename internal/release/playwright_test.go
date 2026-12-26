package release

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseRequiresExecutedPlaywrightCases(t *testing.T) {
	const passing = `{"errors":[],"stats":{"expected":1},"suites":[{"suites":[{"specs":[{"file":"access.spec.ts","title":"Credential scope","tests":[{"expectedStatus":"passed","status":"expected","results":[{"status":"passed"}]}]}]}]}]}`
	check := playwrightEvidence([]string{"Credential scope"}, false)
	if err := check([]byte(passing)); err != nil {
		t.Fatal(err)
	}
	for name, sample := range map[string]string{
		"absent suite":       `{"stats":{"expected":1}}`,
		"no evidence":        `{}`,
		"unexpected error":   strings.Replace(passing, `"errors":[]`, `"errors":[{}]`, 1),
		"different test":     strings.Replace(passing, "Credential scope", "Unrelated test", 1),
		"skip":               strings.Replace(passing, `"status":"passed"`, `"status":"skipped"`, 1),
		"expected failure":   strings.Replace(passing, `"expectedStatus":"passed"`, `"expectedStatus":"failed"`, 1),
		"flaky":              strings.Replace(passing, `"status":"expected"`, `"status":"flaky"`, 1),
		"conflicting totals": strings.Replace(passing, `"expected":1`, `"expected":2`, 1),
		"retried":            strings.Replace(passing, `[{"status":"passed"}]`, `[{"status":"timedOut"},{"status":"passed"}]`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if check([]byte(sample)) == nil {
				t.Fatal("unexecuted or inconsistent case passed")
			}
		})
	}
}

func TestReleaseUIUsesCandidateAssets(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "Aperture.app", "Contents", "MacOS", "Aperture")
	want := "APERTURE_ASSET_DIR=" + filepath.Join(root, "Aperture.app", "Contents", "Resources", "dist")
	for _, check := range playwrightChecks(binary, t.TempDir()) {
		if check.id != "ui" {
			continue
		}
		if len(check.cmd) < 3 || check.cmd[0] != "env" || check.cmd[1] != want || check.cmd[2] != strings.Replace(want, "APERTURE_ASSET_DIR", "APERTURE_E2E_ASSET_DIR", 1) {
			t.Fatal("release UI does not select the exact bundled frontend")
		}
		return
	}
	t.Fatal("missing release UI check")
}
