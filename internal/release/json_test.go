package release_test

import (
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/release"
)

func TestStrictReleaseJSONPreservesErrorMessages(t *testing.T) {
	for _, test := range []struct{ payload, qualification, source string }{
		{`{} {}`, "qualification must contain one record", "source metadata must contain one object"},
		{`{} trailing`, "qualification must contain one record", "source metadata must contain one object"},
		{`{"unknown":true}`, `json: unknown field "unknown"`, `json: unknown field "unknown"`},
	} {
		t.Run(test.payload, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "source.json")
			if err := os.WriteFile(path, []byte(test.payload), 0600); err != nil {
				t.Fatal(err)
			}
			if err := release.ValidateQualification(path, "candidate", "darwin/amd64"); err == nil || err.Error() != test.qualification {
				t.Fatalf("qualification error: %v", err)
			}
			if _, err := release.ReadSourceSnapshot(dir); err == nil || err.Error() != test.source {
				t.Fatalf("source error: %v", err)
			}
		})
	}
}
