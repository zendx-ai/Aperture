package release

import (
	"fmt"
	"regexp"
	"strings"
)

var requiredUIUnits = []string{
	"a definite invalid_action response lets an identical action dispatch again",
	"a lost response and an in-progress replay preserve the original intent",
	"a stalled HTTP request times out with actionable unknown-outcome guidance",
	"a slow command stays connected and reports Still working until it settles",
	"a command ignores a client cancellation signal",
	"loaded resources refresh every page with requests bounded to 500 rows",
	"local speech emits bounded mono PCM16, including overshoot and device resampling",
	"window numbers survive refresh, removal, and delayed starts",
	"normalizes final speech and routes across live windows",
	"voice punctuation and traditional spellings preserve the intended control and window",
	"refuses ambiguous targets, action chaining, unsafe schemes and destructive speech",
	"a delayed command retains a single owner, page, URL and revision",
	"only unique controls can be targeted and sensitive values are refused",
	"common English and Mandarin window phrases keep the addressed destination",
	"protects exact URL punctuation and refuses broad writes even with a single open window",
	"ambiguous spoken ordinals never become a different live number",
}

// The Node runner can exit successfully after a skipped file, TODO case,
// or a changed test selection. Require named executions and matching totals.
func requireUIUnitEvidence(output []byte) error {
	report := strings.ReplaceAll(string(output), "\r\n", "\n")
	ok := regexp.MustCompile(`(?m)^ok [0-9]+ - (.+)$`).FindAllStringSubmatch(report, -1)
	seen := make(map[string]bool, len(ok))
	for _, match := range ok {
		if seen[match[1]] {
			return fmt.Errorf("duplicate UI test evidence")
		}
		seen[match[1]] = true
	}
	for _, title := range requiredUIUnits {
		if !seen[title] {
			return fmt.Errorf("missing required UI test: %s", title)
		}
	}
	for metric, want := range map[string]int{"tests": len(ok), "pass": len(ok), "fail": 0, "cancelled": 0, "skipped": 0, "todo": 0} {
		prefix := "# " + metric + " "
		if strings.Count(report, "\n"+prefix) != 1 || !strings.Contains(report, fmt.Sprintf("\n%s%d\n", prefix, want)) {
			return fmt.Errorf("unexpected UI test count for %s", metric)
		}
	}
	return nil
}
