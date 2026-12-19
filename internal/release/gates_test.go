package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRunPatternKeepsTopLevelAndSubtestsSeparate(t *testing.T) {
	if _, err := runPattern([]string{"TestFlow", "TestPages/chromium"}); err == nil {
		t.Fatal("mixed top-level and subtest names accepted")
	}
	root := t.TempDir()
	path := filepath.Join(root, "pattern_test.go")
	if err := os.WriteFile(path, []byte("package fixture\nimport \"testing\"\nfunc TestFlow(t *testing.T) { t.Run(\"action\", func(t *testing.T){}) }\nfunc TestPages(t *testing.T) { t.Run(\"chromium\", func(t *testing.T){}) }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{{"TestFlow"}, {"TestPages/chromium"}} {
		pattern, err := runPattern(names)
		if err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command("go", "test", "-json", "-count=1", "-run", pattern, path).CombinedOutput()
		if err != nil {
			t.Fatalf("test selection: %v %s", err, output)
		}
		if err := RequiredTestsPassed(output, names); err != nil {
			t.Fatal(err)
		}
		if names[0] == "TestFlow" {
			if err := RequiredTestsPassed(output, []string{"TestFlow/action"}); err != nil {
				t.Fatal("top-level check filtered its child:", err)
			}
		}
	}
}

func TestPythonGateRequiresDiscoveredTests(t *testing.T) {
	for _, output := range []string{"", "OK\n", "Ran 0 tests in 0.000s\n\nOK\n"} {
		if err := requiredPythonTestsPassed([]byte(output)); err == nil {
			t.Fatalf("zero-test success accepted: %q", output)
		}
	}
	for _, output := range []string{"Ran 1 test in 0.001s\n\nOK\n", "Ran 27 tests in 1.001s\n\nOK\n"} {
		if err := requiredPythonTestsPassed([]byte(output)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPythonGateRequiresCompletedSuite(t *testing.T) {
	for _, data := range []string{"Ran 1 test in 0.100s\n", "Ran 1 test in 0.100s\n\nOK (skipped=1)\n", "Ran 2 tests in 0.200s\nFAILED (errors=1)\n"} {
		if err := requiredPythonTestsPassed([]byte(data)); err == nil {
			t.Error("incomplete or skipped suite accepted")
		}
	}
}

func TestNPMAuditRequiresZeroKnownFindings(t *testing.T) {
	for _, sample := range []string{"", "{}", `{"metadata":{"vulnerabilities":{"total":1}}}`, `{"error":"incomplete","metadata":{"vulnerabilities":{"total":0}}}`} {
		if checkNPMAdvisories([]byte(sample)) == nil {
			t.Error("incomplete or nonzero report was accepted")
		}
	}
	if err := checkNPMAdvisories([]byte(`{"metadata":{"vulnerabilities":{"total":0}}}`)); err != nil {
		t.Fatal(err)
	}
}
