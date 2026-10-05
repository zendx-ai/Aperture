package release

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyDeveloperIDRequiresStrongSignatureAndAllChecks(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
  -d) printf '%s\n' "$APERTURE_TEST_SIGNATURE"; exit 0 ;;
esac
printf '%s\n' "${0##*/}" >> "$APERTURE_TEST_SIGNING_LOG"
if [ "${0##*/}" = "$APERTURE_TEST_SIGNING_FAILURE" ]; then exit 1; fi
`
	for _, command := range []string{"codesign", "xcrun", "spctl"} {
		if err := os.WriteFile(filepath.Join(dir, command), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(dir, "commands")
	t.Setenv("APERTURE_TEST_SIGNING_LOG", log)
	for _, signature := range []string{"Signature=adhoc", "Authority=Developer ID Application: Fixture", "Authority=Developer ID Application: Fixture\nflags=runtime"} {
		t.Setenv("APERTURE_TEST_SIGNATURE", signature)
		if err := VerifyDeveloperID(context.Background(), "fixture.app"); err == nil {
			t.Fatalf("weak signature accepted: %s", signature)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("verification ran before signature requirements passed")
	}
	t.Setenv("APERTURE_TEST_SIGNATURE", "Authority=Developer ID Application: Fixture\nflags=runtime\nTimestamp=Oct 4, 2026")
	for _, failed := range []string{"", "codesign", "xcrun", "spctl"} {
		t.Setenv("APERTURE_TEST_SIGNING_FAILURE", failed)
		var gates []Gate
		err := VerifyDeveloperID(context.Background(), "fixture.app", func(gate Gate, _ []byte) { gates = append(gates, gate) })
		if (err != nil) != (failed != "") || len(gates) != 3 {
			t.Fatalf("verification %s: %v %+v", failed, err, gates)
		}
		data, readErr := os.ReadFile(log)
		if readErr != nil || strings.TrimSpace(string(data)) != "codesign\nxcrun\nspctl" {
			t.Fatalf("missing independent signing checks: %v %q", readErr, data)
		}
		if err := os.Remove(log); err != nil {
			t.Fatal(err)
		}
	}
}
