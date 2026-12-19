package release_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/release"
)

func TestReleaseRequiresUnambiguousCleanInstallationEvidence(t *testing.T) {
	const candidate = "corresponding-candidate"
	const platform = "darwin/amd64"
	evidence := release.Qualification{
		SchemaVersion: 1, CandidateSHA256: candidate, Platform: platform,
		VerifiedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), VerifiedBy: "Independent tester", OSVersion: "15.7.5",
		QuarantinedInstall: true, FreshUserStartup: true, UpgradePreservesData: true, RecoveryVerified: true,
	}
	valid, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "evidence.json")
	validate := func(record string) error {
		t.Helper()
		if err := os.WriteFile(path, []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		return release.ValidateQualification(path, candidate, platform)
	}
	if err := validate(string(valid)); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]string{
		"missing verifier":        strings.Replace(string(valid), "Independent tester", "  ", 1),
		"unsupported system":      strings.Replace(string(valid), "15.7.5", "14.8", 1),
		"invalid version":         strings.Replace(string(valid), "15.7.5", "unknown", 1),
		"ambiguous recovery":      strings.Replace(string(valid), `"recoveryVerified":true`, `"recoveryVerified":false,"recoveryVerified":true`, 1),
		"invalid casing":          strings.Replace(string(valid), `"recoveryVerified"`, `"RecoveryVerified"`, 1),
		"truncated second record": string(valid) + strings.Repeat(" ", 32<<10) + "{}",
		"missing recovery":        strings.Replace(string(valid), `"recoveryVerified":true`, `"recoveryVerified":false`, 1),
		"future timestamp":        strings.Replace(string(valid), evidence.VerifiedAt, time.Now().UTC().Add(40*time.Second).Format(time.RFC3339), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := validate(record); err == nil {
				t.Fatal("unqualified clean-install record accepted")
			}
		})
	}
}

func TestRequiredEvidenceRejectsConflictingGoResults(t *testing.T) {
	if release.RequiredTestsPassed([]byte("{\"Action\":\"pass\",\"Test\":\"Required\"}\n{\"Action\":\"fail\",\"Test\":\"Required\"}\n"), []string{"Required"}) == nil {
		t.Fatal("conflicting test outcome passed")
	}
}
