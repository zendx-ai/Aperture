package tzdata

import (
	_ "embed"
	"strings"
	"sync"

	"golang.org/x/text/language"
)

//go:embed zone1970.tab
var zone1970Raw string

var (
	once      sync.Once
	byCountry map[string][]string
)

func loadZones() {
	once.Do(func() {
		byCountry = make(map[string][]string)
		seen := make(map[string]map[string]bool)
		for _, line := range strings.Split(zone1970Raw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 3 {
				continue
			}
			zone := strings.TrimSpace(fields[2])
			if zone == "" {
				continue
			}
			for _, cc := range strings.Split(fields[0], ",") {
				cc = strings.ToUpper(strings.TrimSpace(cc))
				if len(cc) != 2 {
					continue
				}
				if seen[cc] == nil {
					seen[cc] = make(map[string]bool)
				}
				if !seen[cc][zone] {
					seen[cc][zone] = true
					byCountry[cc] = append(byCountry[cc], zone)
				}
			}
		}
	})
}

// TimezonesForCountry returns ordered candidate IANA timezone IDs for an ISO 3166 alpha-2 code.
func TimezonesForCountry(country string) []string {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if len(cc) != 2 {
		return nil
	}
	loadZones()
	list := byCountry[cc]
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	copy(out, list)
	return out
}

// IsAssignedCountry reports whether country is an assigned 2-letter ISO 3166 region code.
func IsAssignedCountry(country string) bool {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if len(cc) != 2 || cc == "ZZ" || cc == "XX" || cc == "T1" || cc < "AA" || cc > "ZZ" {
		return false
	}
	for i := 0; i < 2; i++ {
		if cc[i] < 'A' || cc[i] > 'Z' {
			return false
		}
	}
	region, err := language.ParseRegion(cc)
	if err != nil || region.IsPrivateUse() || !region.IsCountry() {
		return false
	}
	return region.String() == cc && region.Canonicalize() == region
}

// LikelyLocale returns a best-effort BCP-47 locale tag from CLDR likely subtags for an ISO 3166 country code.
func LikelyLocale(country string) string {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if len(cc) != 2 || cc == "ZZ" || cc == "XX" {
		return ""
	}
	region, err := language.ParseRegion(cc)
	if err != nil || !region.IsCountry() {
		return ""
	}
	tag, err := language.Compose(region)
	if err != nil {
		return ""
	}
	base, conf := tag.Base()
	if conf == language.No || base.String() == "und" {
		return ""
	}
	return base.String() + "-" + region.String()
}
