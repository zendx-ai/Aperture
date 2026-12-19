package release

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// A successful Playwright process may have run an empty or filtered suite.
// Require a single successful attempt for each case, including critical paths.
type playwrightSuite struct {
	Suites []playwrightSuite
	Specs  []struct {
		File, Title string
		Tests       []struct {
			ExpectedStatus, Status string
			Results                []struct{ Status string }
		}
	}
}

const optionalCanvasUI = "an installed native Canvas engine creates, controls and restarts a profile through the UI"

func playwrightEvidence(required []string, allowUninstalledCanvas bool) func([]byte) error {
	return func(data []byte) error {
		var report struct {
			Errors []json.RawMessage
			Stats  struct{ Expected, Skipped, Unexpected, Flaky int }
			Suites []playwrightSuite
		}
		if err := json.Unmarshal(data, &report); err != nil || len(report.Errors) > 0 || report.Stats.Expected < 1 || report.Stats.Unexpected != 0 || report.Stats.Flaky != 0 {
			return errors.New("Playwright did not report a successful suite")
		}
		passed := make(map[string]bool)
		total, skipped := 0, 0
		for len(report.Suites) > 0 {
			suite := report.Suites[0]
			report.Suites = append(report.Suites[1:], suite.Suites...)
			for _, spec := range suite.Specs {
				for _, test := range spec.Tests {
					if allowUninstalledCanvas && filepath.Base(spec.File) == "native-canvas.spec.ts" && spec.Title == optionalCanvasUI && test.Status == "skipped" && len(test.Results) == 1 && test.Results[0].Status == "skipped" {
						skipped++
						continue
					}
					if test.ExpectedStatus != "passed" || test.Status != "expected" || len(test.Results) != 1 || test.Results[0].Status != "passed" {
						return errors.New("a required Playwright case failed, retried, or did not run")
					}
					passed[spec.Title] = true
					total++
				}
			}
		}
		if total != report.Stats.Expected || skipped != report.Stats.Skipped || skipped > 1 {
			return errors.New("Playwright totals disagree with the individual case results")
		}
		for _, title := range required {
			if !passed[title] {
				return errors.New("a required Playwright case was not executed")
			}
		}
		return nil
	}
}

func playwrightChecks(binary, outputDir string) []check {
	const clientCase = ": identity, popup, OOPIF, dialog, download policy, disconnect, revoke and takeover"
	return []check{
		{id: "ui", cmd: []string{"npm", "run", "-s", "test:e2e", "--", "--forbid-only", "--reporter=json", "--output", filepath.Join(outputDir, "ui-artifacts")}, verify: playwrightEvidence([]string{
			"only the launch URL grants the trusted interface",
			"connecting Claude Code shows a run-scoped configuration without its secret",
			"revocation errors refresh access state and diagnostics save the reviewed bytes",
			"a name-only edit preserves a shared proxy without credentials",
			"a name-only edit preserves a shared proxy outside the summary",
			"saved profiles have no mode and a kept Quick session survives Stop",
		}, os.Getenv("APERTURE_TEST_NATIVE_CANVAS_EXPORT") == "")},
		{id: "external_clients", cmd: []string{"env", "APERTURE_RELEASE_APP=" + binary, "node_modules/.bin/playwright", "test", "--config", "tests/external/playwright.config.ts", "--reporter=json", "--output", filepath.Join(outputDir, "client-artifacts")}, verify: playwrightEvidence([]string{
			"Playwright" + clientCase, "Puppeteer" + clientCase,
			"Browser desk external takeover reports inspection and preserves attention",
		}, false)},
	}
}
