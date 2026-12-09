package workspace

import (
	"encoding/json"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/tzdata"
)

func suggestIdentityForCountry(country string) *domain.IdentitySuggestions {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if !isValidISO2Country(cc) {
		return nil
	}
	zones := tzdata.TimezonesForCountry(cc)
	if zones == nil {
		zones = []string{}
	}
	locale := tzdata.LikelyLocale(cc)
	return &domain.IdentitySuggestions{
		Country:   cc,
		Timezones: zones,
		Locale:    locale,
	}
}

func isValidISO2Country(cc string) bool {
	return tzdata.IsAssignedCountry(cc)
}

func validProvenanceSource(s string) bool {
	return s == "proxy" || s == "manual" || s == "unknown"
}

func mergeProfileProvenance(p *domain.Profile, oldProxyID *string, input domain.ProfileInput, fields map[string]json.RawMessage, proxyRev int) error {
	if p.IdentitySources == nil {
		p.IdentitySources = &domain.IdentityProvenance{
			Locale:   "unknown",
			Timezone: "unknown",
		}
	}
	proxyChanged := (oldProxyID == nil) != (p.ProxyID == nil) || (oldProxyID != nil && p.ProxyID != nil && *oldProxyID != *p.ProxyID)
	if proxyChanged {
		if p.IdentitySources.Locale == "proxy" {
			p.IdentitySources.Locale = "unknown"
		}
		if p.IdentitySources.Timezone == "proxy" {
			p.IdentitySources.Timezone = "unknown"
		}
		p.IdentitySources.ProxyID = ""
		p.IdentitySources.Revision = 0
	}
	_, hasExplicitSources := fields["identitySources"]
	if input.IdentitySources != nil || hasExplicitSources {
		if input.IdentitySources == nil {
			p.IdentitySources = &domain.IdentityProvenance{Locale: "unknown", Timezone: "unknown"}
			return nil
		}
		src := *input.IdentitySources
		if src.Locale == "" {
			src.Locale = "unknown"
		}
		if src.Timezone == "" {
			src.Timezone = "unknown"
		}
		if !validProvenanceSource(src.Locale) || !validProvenanceSource(src.Timezone) {
			return fail("validation_error", "identitySources values must be proxy, manual, or unknown.", 400)
		}
		if src.Locale == "proxy" || src.Timezone == "proxy" {
			if p.ProxyID == nil || *p.ProxyID == "" {
				return fail("validation_error", "Proxy provenance requires an assigned proxy.", 400)
			}
			src.ProxyID = *p.ProxyID
			src.Revision = proxyRev
		} else {
			src.ProxyID = ""
			src.Revision = 0
		}
		p.IdentitySources = &src
		return nil
	}
	if fields == nil {
		return nil
	}
	if _, ok := fields["locale"]; ok {
		p.IdentitySources.Locale = "manual"
	}
	if _, ok := fields["timezone"]; ok {
		p.IdentitySources.Timezone = "manual"
	}
	if p.IdentitySources.Locale != "proxy" && p.IdentitySources.Timezone != "proxy" {
		p.IdentitySources.ProxyID = ""
		p.IdentitySources.Revision = 0
	}
	return nil
}
