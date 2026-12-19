package release

import (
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
