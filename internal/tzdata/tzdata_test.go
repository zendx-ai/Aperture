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
	for cc, want := range map[string]string{
		"AU": "Australia/Sydney",
		"BR": "America/Sao_Paulo",
		"CA": "America/Toronto",
		"DE": "Europe/Berlin",
		"ES": "Europe/Madrid",
		"GB": "Europe/London",
		"IS": "Atlantic/Reykjavik",
		"MY": "Asia/Kuala_Lumpur",
		"NL": "Europe/Amsterdam",
		"PT": "Europe/Lisbon",
		"RU": "Europe/Moscow",
		"US": "America/New_York",
	} {
		zones := TimezonesForCountry(cc)
		if len(zones) == 0 || zones[0] != want {
			t.Errorf("TimezonesForCountry(%s) first = %v, want %s", cc, zones, want)
		}
	}
	if !ZoneMatchesCountry("Europe/Amsterdam", "NL") {
		t.Fatalf("expected Europe/Amsterdam to match NL")
	}
	if !ZoneMatchesCountry("Asia/Calcutta", "IN") {
		t.Fatalf("expected legacy alias Asia/Calcutta to match IN")
	}
	if !ZoneMatchesCountry("Asia/Rangoon", "MM") {
		t.Fatalf("expected legacy alias Asia/Rangoon to match MM")
	}
	for _, tc := range []struct {
		zone    string
		country string
	}{
		{"Europe/Bratislava", "SK"},
		{"Europe/Zagreb", "HR"},
		{"Africa/Accra", "GH"},
		{"Europe/Busingen", "DE"},
		{"America/Indianapolis", "US"},
		{"Atlantic/Faeroe", "FO"},
		{"America/Godthab", "GL"},
	} {
		if !ZoneMatchesCountry(tc.zone, tc.country) {
			t.Errorf("expected national zone %s to match %s", tc.zone, tc.country)
		}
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
