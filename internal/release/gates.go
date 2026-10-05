package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Gate struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Log    string `json:"log,omitempty"`
}
type Report struct {
	SchemaVersion   int    `json:"schemaVersion"`
	GeneratedAt     string `json:"generatedAt"`
	CandidateSHA256 string `json:"candidateSHA256"`
	SourceSHA256    string `json:"sourceSHA256"`
	ProductionReady bool   `json:"productionReady"`
	Gates           []Gate `json:"gates"`
}
type AuditOptions struct {
	Smoke         bool
	Checks        bool
	OutputDir     string
	Qualification string
}

func Audit(ctx context.Context, root string, options AuditOptions) Report {
	report := Report{SchemaVersion: 1, GeneratedAt: time.Now().UTC().Format(time.RFC3339), Gates: []Gate{}}
	add := func(id string, err error, detail string) {
		status := "PASS"
		if err != nil {
			status = "FAIL"
			detail = err.Error()
		}
		report.Gates = append(report.Gates, Gate{ID: id, Status: status, Detail: detail})
	}
	manifest, err := ReadManifest(root)
	if err != nil {
		add("inventory", err, "")
		return report
	}
	report.SourceSHA256 = manifest.SourceSHA256
	binary := filepath.Join(root, "Contents", "MacOS", "Aperture")
	report.CandidateSHA256, _ = Hash(binary)
	if err = Verify(root, manifest); err != nil {
		add("inventory", err, "")
		return report
	}
	add("inventory", nil, "Every candidate file matches the staged inventory.")
	source, sourceErr := SourceHash()
	if sourceErr == nil && (source == "" || source != manifest.SourceSHA256) {
		sourceErr = fmt.Errorf("current source does not match candidate provenance")
	}
	add("source_identity", sourceErr, "Current source matches the candidate.")
	snapshotErr := VerifyCandidateSource(root, manifest)
	add("source_snapshot", snapshotErr, "Retained private build-source snapshot matches the exact source hash; base revision and dirty status are preserved.")
	if manifest.Build.Platform != "darwin/amd64" {
		add("supported_platform", fmt.Errorf("platform %s has no native qualification", manifest.Build.Platform), "")
	} else {
		add("supported_platform", nil, "Candidate target: macOS 15+ Intel; arm64, Windows and Linux desktop are unsupported.")
	}
	var dependencies []Dependency
	data, noticeErr := os.ReadFile(filepath.Join(root, "Contents", "Resources", "notices", "dependencies.json"))
	if noticeErr == nil {
		noticeErr = json.Unmarshal(data, &dependencies)
	}
	if noticeErr == nil && len(dependencies) == 0 {
		noticeErr = fmt.Errorf("dependency inventory is empty")
	}
	add("notices", noticeErr, "Dependency versions, sources and license texts are inventoried.")
	if err = os.MkdirAll(options.OutputDir, 0700); err != nil {
		add("evidence_directory", err, "")
		return report
	}
	commandGate := func(id string, timeout time.Duration, name string, args ...string) Gate {
		deadline, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(deadline, name, args...)
		cmd.Env = append(os.Environ(), "APERTURE_RELEASE_REQUIRED=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		output := stdout.Bytes()
		_ = os.WriteFile(filepath.Join(options.OutputDir, id+".stderr.log"), stderr.Bytes(), 0600)
		log := filepath.Join(options.OutputDir, id+".log")
		writeErr := os.WriteFile(log, output, 0600)
		gate := Gate{ID: id, Status: "PASS", Detail: "Command completed successfully.", Log: filepath.Base(log)}
		if err != nil {
			gate.Status = "FAIL"
			gate.Detail = "Required command failed; inspect the private local log."
		}
		if writeErr != nil {
			gate.Status = "FAIL"
			gate.Detail = "Could not preserve command evidence."
		}
		return gate
	}
	// Validate the metadata emitted by the exact executable before running it as a desktop.
	versionOutput, versionErr := exec.CommandContext(ctx, binary, "version").Output()
	if versionErr == nil {
		var actual map[string]any
		versionErr = json.Unmarshal(versionOutput, &actual)
		if versionErr == nil && (actual["version"] != manifest.Build.Version || actual["revision"] != manifest.Build.Revision || actual["platform"] != manifest.Build.Platform || actual["goVersion"] != manifest.Build.GoVersion) {
			versionErr = fmt.Errorf("executable metadata disagrees with manifest")
		}
	}
	add("binary_metadata", versionErr, "Packaged executable agrees with the candidate manifest.")
	if options.Checks && sourceErr == nil {
		checks := []check{
			{id: "docs", cmd: []string{"npm", "run", "docs:check"}},
			{id: "types", cmd: []string{"npm", "run", "typecheck"}},
			{id: "lint", cmd: []string{"npm", "run", "check"}},
			{id: "engine_tools", cmd: []string{"npm", "run", "-s", "test:engine-tools"}, verify: func(output []byte) error {
				stderr, err := os.ReadFile(filepath.Join(options.OutputDir, "engine_tools.stderr.log"))
				if err != nil {
					return err
				}
				return requiredPythonTestsPassed(append(output, stderr...))
			}},
			{id: "go_tests", cmd: []string{"go", "test", "./cmd/...", "./desktop/...", "./internal/..."}},
			{id: "race", cmd: []string{"go", "test", "-race", "./internal/..."}},
			{id: "vet", cmd: []string{"go", "vet", "./cmd/...", "./desktop/...", "./internal/..."}},
			{id: "native_browser", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealNativeBrowserWorkspaceFlow"}},
			{id: "native_pages_upload", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealPagesAndUpload/chromium"}},
			{id: "browser_security", cmd: []string{"go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestNativeLaunchKeepsBrowserSecurityDefaults", "TestRestartCleansNativeLaunchBeforeOwnerPublication", "TestLegacyProfileRequiresExplicitEnginePolicy", "TestCaptureRenderedFieldsAndExactBinding", "TestNativeCrossSiteFramesRemainIsolated", "TestExplicitLegacyKeychainRecoveryPreservesCookie"}},
			{id: "headed_browser", cmd: []string{"env", "APERTURE_TEST_HEADED=1", "go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestHeadedScopedNativeLaunch", "TestHeadedWorkspaceLoadMorePreservesDetailBudgetAndProvenance"}},
			{id: "recording", cmd: []string{"env", "APERTURE_TEST_RECORDING=1", "go", "test", "-json", "./internal/browser", "-count=1"}, tests: []string{"TestRealNativeBrowserWorkspaceFlow"}},
			{id: "ui", cmd: []string{"npm", "run", "test:e2e"}},
			{id: "npm_advisories", cmd: []string{"npm", "audit", "--audit-level=low", "--json"}},
			{id: "go_advisories", cmd: []string{"go", "run", "golang.org/x/vuln/cmd/govulncheck@v1.8.0", "-json", "./cmd/...", "./desktop/...", "./internal/..."}, verify: CheckGoAdvisories},
			{id: "binary_advisories", cmd: []string{"go", "run", "golang.org/x/vuln/cmd/govulncheck@v1.8.0", "-mode=binary", "-json", binary}, verify: CheckGoAdvisories},
		}
		for _, check := range checks {
			command := append([]string(nil), check.cmd...)
			if len(check.tests) > 0 {
				pattern, err := runPattern(check.tests)
				if err != nil {
					add(check.id, err, "")
					continue
				}
				command = append(command, "-run", pattern)
			}
			gate := commandGate(check.id, 15*time.Minute, command[0], command[1:]...)
			if gate.Status == "PASS" && (len(check.tests) > 0 || check.verify != nil) {
				output, err := os.ReadFile(filepath.Join(options.OutputDir, gate.Log))
				if err == nil && len(check.tests) > 0 {
					err = RequiredTestsPassed(output, check.tests)
				}
				if err == nil && check.verify != nil {
					err = check.verify(output)
				}
				if err != nil {
					gate.Status, gate.Detail = "FAIL", err.Error()
				}
			}
			report.Gates = append(report.Gates, gate)
		}
	} else {
		add("required_checks", fmt.Errorf("required source, browser, UI and vulnerability checks were not executed against this candidate source; use --checks"), "")
	}
	if options.Smoke {
		report.Gates = append(report.Gates, commandGate("exact_candidate_smoke", 3*time.Minute, "go", "run", "./cmd/aperture-desktop-smoke", "--app", root))
	} else {
		add("exact_candidate_smoke", fmt.Errorf("exact candidate desktop smoke has not run; use --smoke"), "")
	}
	var signingGates []Gate
	_ = VerifyDeveloperID(ctx, root, func(gate Gate, output []byte) {
		log := filepath.Join(options.OutputDir, gate.ID+".log")
		if err := os.WriteFile(log, output, 0600); err != nil {
			gate.Status, gate.Detail = "FAIL", "Could not preserve command evidence."
		}
		gate.Log = filepath.Base(log)
		signingGates = append(signingGates, gate)
	})
	signed := len(signingGates) == 3
	if !signed {
		missingStatus := "FAIL"
		identities, identityErr := exec.CommandContext(ctx, "security", "find-identity", "-v", "-p", "codesigning").CombinedOutput()
		if identityErr != nil || strings.Contains(string(identities), "0 valid identities found") {
			missingStatus = "BLOCKED(external)"
		}
		report.Gates = append(report.Gates, Gate{ID: "developer_id", Status: missingStatus, Detail: "Candidate lacks Developer ID Application signing with hardened runtime and secure timestamp. Supply an authorized Keychain identity."}, Gate{ID: "notarization", Status: missingStatus, Detail: "Requires a Developer ID signed candidate and an authorized notarytool Keychain profile."}, Gate{ID: "gatekeeper", Status: missingStatus, Detail: "Requires signed, notarized and stapled candidate."})
	} else {
		report.Gates = append(report.Gates, signingGates...)
	}
	if options.Qualification == "" {
		report.Gates = append(report.Gates, Gate{ID: "clean_install", Status: "BLOCKED(external)", Detail: "A separate clean-user machine must exercise quarantined installation, startup, upgrade and recovery for the exact signed candidate. Supply --qualification with that exact candidate attestation."})
	} else if !signed {
		add("clean_install", fmt.Errorf("clean installation evidence cannot qualify an unsigned candidate"), "")
	} else {
		add("clean_install", ValidateQualification(options.Qualification, report.CandidateSHA256, manifest.Build.Platform), "Exact signed candidate installation, startup, upgrade and recovery attested by an identified clean-machine verifier.")
	}
	finalSource, finalSourceErr := SourceHash()
	if finalSourceErr == nil && finalSource != manifest.SourceSHA256 {
		finalSourceErr = fmt.Errorf("source changed while gates ran")
	}
	add("source_unchanged", finalSourceErr, "Source remained unchanged throughout checks.")
	add("candidate_unchanged", Verify(root, manifest), "The candidate is byte-for-byte unchanged after all checks.")
	report.ProductionReady = true
	for _, gate := range report.Gates {
		if gate.Status != "PASS" {
			report.ProductionReady = false
		}
	}
	return report
}

// A zero exit status also occurs when -run matches no tests. Require each
// named native acceptance test to emit a pass event, and reject any skip.
func RequiredTestsPassed(output []byte, names []string) error {
	decoder := json.NewDecoder(bytes.NewReader(output))
	passed := map[string]bool{}
	for {
		var event struct{ Action, Test string }
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("required test evidence is not valid Go test JSON")
		}
		if event.Action == "skip" {
			return fmt.Errorf("required test skipped: %s", event.Test)
		}
		if event.Action == "pass" && event.Test != "" {
			passed[event.Test] = true
		}
	}
	for _, name := range names {
		if !passed[name] {
			return fmt.Errorf("required test did not pass or was not executed: %s", name)
		}
	}
	return nil
}

type check struct {
	id     string
	cmd    []string
	tests  []string
	verify func([]byte) error
}

func runPattern(tests []string) (string, error) {
	if len(tests) == 0 {
		return "", fmt.Errorf("required test names are empty")
	}
	depth := len(strings.Split(tests[0], "/"))
	levels := make([][]string, depth)
	for _, name := range tests {
		parts := strings.Split(name, "/")
		if len(parts) != depth {
			return "", fmt.Errorf("split top-level and subtest names into separate checks")
		}
		for level, part := range parts {
			if part == "" {
				return "", fmt.Errorf("required test name is empty")
			}
			levels[level] = append(levels[level], regexp.QuoteMeta(part))
		}
	}
	patterns := make([]string, depth)
	for level, names := range levels {
		patterns[level] = "^(" + strings.Join(names, "|") + ")$"
	}
	return strings.Join(patterns, "/"), nil
}

var pythonTestSummary = regexp.MustCompile(`(?m)^Ran ([0-9]+) tests? in `)

func requiredPythonTestsPassed(output []byte) error {
	for _, match := range pythonTestSummary.FindAllSubmatch(output, -1) {
		count, err := strconv.Atoi(string(match[1]))
		if err == nil && count > 0 {
			return nil
		}
	}
	return fmt.Errorf("required Python tests did not run")
}
