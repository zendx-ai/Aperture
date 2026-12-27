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
	uiCases := []string{
		"only the launch URL grants the trusted interface",
		"connecting Claude Code shows a run-scoped configuration without its secret",
		"revocation errors refresh access state and diagnostics save the reviewed bytes",
		"a name-only edit preserves a shared proxy without credentials",
		"a name-only edit preserves a shared proxy outside the summary",
		"a profile keeps its required exit IP until explicitly unpinned",
		"older saved connections show fresh exit checks and blocked launches",
		"a replacement credential draft stays with the reviewed gateway",
		"the proxy editor rejects credential replacement on a changed endpoint",
		"saved profiles have no mode and a kept Quick session survives Stop",
		"window board routes typed commands to the displayed target and reviews multi-window collection",
		"voice ignores interim and late transcripts, never reuses a closed target and protects other controllers",
		"interrupting multi-window work blocks duplicate sends and leaves later windows untouched",
		"push to talk stops on release, drops incomplete speech and cancels when the operator switches windows",
		"collection presets preserve bounds, profile destinations and current-page context",
		"Windows cancels reviewed input on disconnection and restores live previews after reconnect",
		"four live windows fit on desktop with a bounded preview queue and touch navigation",
		"window review refuses foreign frame input and changed controls on the same page",
		"window input rechecks the reviewed control after focus and pointer entry",
		"collection reports a node limit before the first readable text",
		"live preview refreshes a changed document even without a workspace command",
		"a delayed local microphone never starts after losing focus",
		"a delayed browser microphone never starts after losing focus",
	}
	for _, lang := range []struct{ env, name string }{{"APERTURE_TEST_VOICE_WAV", "en"}, {"APERTURE_TEST_VOICE_ZH_WAV", "zh"}} {
		if os.Getenv(lang.env) != "" {
			uiCases = append(uiCases, "recorded speech reaches only window two through the local recognizer ("+lang.name+")")
		}
	}
	// Exercise the assets the operator will receive, even when the source
	// tree has no local build or contains an older dist directory.
	assets := filepath.Join(filepath.Dir(binary), "..", "Resources", "dist")
	return []check{
		{id: "ui", cmd: []string{"env", "APERTURE_ASSET_DIR=" + assets, "APERTURE_E2E_ASSET_DIR=" + assets, "npm", "run", "-s", "test:e2e", "--", "--forbid-only", "--reporter=json", "--output", filepath.Join(outputDir, "ui-artifacts")}, verify: playwrightEvidence(uiCases, os.Getenv("APERTURE_TEST_NATIVE_CANVAS_EXPORT") == "")},
		{id: "external_clients", cmd: []string{"env", "APERTURE_RELEASE_APP=" + binary, "node_modules/.bin/playwright", "test", "--config", "tests/external/playwright.config.ts", "--reporter=json", "--output", filepath.Join(outputDir, "client-artifacts")}, verify: playwrightEvidence([]string{
			"Playwright" + clientCase, "Puppeteer" + clientCase,
			"Browser desk external takeover reports inspection and preserves attention",
		}, false)},
	}
}
