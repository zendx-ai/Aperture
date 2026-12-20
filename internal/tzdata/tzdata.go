package tzdata

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/language"
)

//go:embed zone1970.tab
var zone1970Raw string

//go:embed zone.tab
var zoneLegacyRaw string

var representativeZones = map[string]string{
	"AU": "Australia/Sydney",
	"BR": "America/Sao_Paulo",
	"CA": "America/Toronto",
	"CL": "America/Santiago",
	"DE": "Europe/Berlin",
	"DK": "Europe/Copenhagen",
	"EC": "America/Guayaquil",
	"ES": "Europe/Madrid",
	"FR": "Europe/Paris",
	"GB": "Europe/London",
	"ID": "Asia/Jakarta",
	"IS": "Atlantic/Reykjavik",
	"KZ": "Asia/Almaty",
	"LU": "Europe/Luxembourg",
	"MX": "America/Mexico_City",
	"MY": "Asia/Kuala_Lumpur",
	"NL": "Europe/Amsterdam",
	"NO": "Europe/Oslo",
	"NZ": "Pacific/Auckland",
	"PT": "Europe/Lisbon",
	"RU": "Europe/Moscow",
	"SE": "Europe/Stockholm",
	"UA": "Europe/Kyiv",
	"US": "America/New_York",
}

var timezoneAliases = map[string]string{
	"Africa/Asmera":         "Africa/Asmara",
	"Asia/Calcutta":         "Asia/Kolkata",
	"Asia/Katmandu":         "Asia/Kathmandu",
	"Asia/Rangoon":          "Asia/Yangon",
	"Asia/Saigon":           "Asia/Ho_Chi_Minh",
	"America/Buenos_Aires":  "America/Argentina/Buenos_Aires",
	"America/Catamarca":     "America/Argentina/Catamarca",
	"America/Cordoba":       "America/Argentina/Cordoba",
	"America/Coral_Harbour": "America/Atikokan",
	"America/Godthab":       "America/Nuuk",
	"America/Indianapolis":  "America/Indiana/Indianapolis",
	"America/Jujuy":         "America/Argentina/Jujuy",
	"America/Louisville":    "America/Kentucky/Louisville",
	"America/Mendoza":       "America/Argentina/Mendoza",
	"Atlantic/Faeroe":       "Atlantic/Faroe",
	"Europe/Kiev":           "Europe/Kyiv",
	"Europe/Uzhgorod":       "Europe/Kyiv",
	"Europe/Zaporozhye":     "Europe/Kyiv",
	"Pacific/Enderbury":     "Pacific/Kanton",
	"Pacific/Ponape":        "Pacific/Pohnpei",
	"Pacific/Truk":          "Pacific/Chuuk",
	"US/Eastern":            "America/New_York",
	"US/Central":            "America/Chicago",
	"US/Mountain":           "America/Denver",
	"US/Pacific":            "America/Los_Angeles",
}

// CanonicalZoneAlias normalizes common legacy IANA link names to canonical IDs.
func CanonicalZoneAlias(zone string) string {
	z := strings.TrimSpace(zone)
	if canon, ok := timezoneAliases[z]; ok {
		return canon
	}
	return z
}

var (
	once      sync.Once
	byCountry map[string][]string
)

func loadZones() {
	once.Do(func() {
		byCountry = make(map[string][]string)
		secondary := make(map[string][]string)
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
			for idx, cc := range strings.Split(fields[0], ",") {
				cc = strings.ToUpper(strings.TrimSpace(cc))
				if len(cc) != 2 {
					continue
				}
				if seen[cc] == nil {
					seen[cc] = make(map[string]bool)
				}
				if seen[cc][zone] {
					continue
				}
				seen[cc][zone] = true
				if idx == 0 {
					byCountry[cc] = append(byCountry[cc], zone)
				} else {
					secondary[cc] = append(secondary[cc], zone)
				}
			}
		}
		for cc, zones := range secondary {
			byCountry[cc] = append(byCountry[cc], zones...)
		}
		// Append backward-compatibility national zones from zone.tab (e.g. Europe/Bratislava,
		// Europe/Zagreb, Africa/Accra) without disturbing zone1970.tab primary ordering.
		for _, line := range strings.Split(zoneLegacyRaw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 3 {
				continue
			}
			cc := strings.ToUpper(strings.TrimSpace(fields[0]))
			zone := strings.TrimSpace(fields[2])
			if len(cc) != 2 || zone == "" {
				continue
			}
			if seen[cc] == nil {
				seen[cc] = make(map[string]bool)
			}
			if seen[cc][zone] {
				continue
			}
			seen[cc][zone] = true
			byCountry[cc] = append(byCountry[cc], zone)
		}
		for cc, rep := range representativeZones {
			zones := byCountry[cc]
			if len(zones) == 0 {
				continue
			}
			ordered := make([]string, 0, len(zones)+1)
			ordered = append(ordered, rep)
			for _, z := range zones {
				if z != rep {
					ordered = append(ordered, z)
				}
			}
			byCountry[cc] = ordered
		}
	})
}

// ZoneMatchesCountry reports whether timezone belongs to country's candidate
// zones (including common IANA link aliases and representative national zones).
func ZoneMatchesCountry(timezone, country string) bool {
	cc := strings.ToUpper(strings.TrimSpace(country))
	tz := CanonicalZoneAlias(timezone)
	if tz == "" || len(cc) != 2 {
		return false
	}
	zones := TimezonesForCountry(cc)
	if len(zones) == 0 {
		return false
	}
	for _, z := range zones {
		if CanonicalZoneAlias(z) == tz {
			return true
		}
	}
	return slices.Contains(zones, timezone)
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
