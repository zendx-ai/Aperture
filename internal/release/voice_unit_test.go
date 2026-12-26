package release

import (
	"fmt"
	"strings"
	"testing"
)

func TestVoiceUnitEvidenceRejectsMissingAndSkippedCases(t *testing.T) {
	var verify func([]byte) error
	for _, gate := range requiredChecks("fixture", "fixture") {
		if gate.id == "ui_unit" {
			verify = gate.verify
		}
	}
	if verify == nil {
		t.Fatal("voice and command tests require named evidence")
	}
	for _, text := range []string{"", "TAP version 13\nok 1 - unrelated\n1..1\n# tests 1\n# pass 1\n# skipped 0\n", "ok 1 - local speech emits bounded mono PCM16, including overshoot and device resampling # SKIP\n# skipped 1\n"} {
		if verify([]byte(text)) == nil {
			t.Error("accepted missing evidence")
		}
	}
	var tap strings.Builder
	size := len(requiredUIUnits)
	fmt.Fprintln(&tap, "TAP version 13")
	for i, test := range requiredUIUnits {
		fmt.Fprintf(&tap, "ok %d - %s\n", i+1, test)
	}
	fmt.Fprintf(&tap, "1..%d\n# tests %d\n# pass %d\n# fail 0\n# cancelled 0\n# skipped 0\n# todo 0\n", size, size, size)
	valid := tap.String()
	if err := verify([]byte(valid)); err != nil {
		t.Fatalf("complete evidence rejected: %v", err)
	}
	for _, change := range [][2]string{
		{"# skipped 0", "# skipped 1"}, {"# todo 0", "# todo 1"}, {"ok 1 -", "not ok 1 -"}, {"ok 2 -", "ok 2 - unrelated "},
		{"# fail 0", "# fail 1"}, {"# cancelled 0", "# cancelled 1"}, {"# tests ", "# tests 0 "}, {"# pass ", "# pass 0 "},
	} {
		if verify([]byte(strings.Replace(valid, change[0], change[1], 1))) == nil {
			t.Errorf("accepted inconsistent evidence for %s", change[0])
		}
	}
}
