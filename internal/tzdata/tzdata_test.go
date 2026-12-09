package tzdata

import (
	"slices"
	"testing"
)

func TestTimezonesForCountryAndLikelyLocale(t *testing.T) {
	jpZones := TimezonesForCountry("jp")
	if len(jpZones) != 1 || jpZones[0] != "Asia/Tokyo" {
		t.Fatalf("unexpected JP timezones: %v", jpZones)
	}
	usZones := TimezonesForCountry("US")
	if len(usZones) < 10 || !slices.Contains(usZones, "America/New_York") {
		t.Fatalf("unexpected US timezones: %v", usZones)
	}
	if len(TimezonesForCountry("INVALID")) != 0 {
		t.Fatalf("expected nil for invalid country")
	}

	if got := LikelyLocale("JP"); got != "ja-JP" {
		t.Fatalf("LikelyLocale(JP) = %q, want ja-JP", got)
	}
	if got := LikelyLocale("DE"); got != "de-DE" {
		t.Fatalf("LikelyLocale(DE) = %q, want de-DE", got)
	}
	if got := LikelyLocale("US"); got != "en-US" {
		t.Fatalf("LikelyLocale(US) = %q, want en-US", got)
	}
	if got := LikelyLocale("XX"); got != "" {
		t.Fatalf("LikelyLocale(XX) = %q, want empty", got)
	}
	for _, wantValid := range []string{"US", "JP", "GB", "SG"} {
		if !IsAssignedCountry(wantValid) {
			t.Fatalf("expected %s to be an assigned country", wantValid)
		}
	}
	for _, wantInvalid := range []string{"XX", "ZZ", "T1", "QQ", "QZ", "AA", "QZ1", "12"} {
		if IsAssignedCountry(wantInvalid) {
			t.Fatalf("expected %s to be rejected as unassigned/invalid country", wantInvalid)
		}
	}
}
