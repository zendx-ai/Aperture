package domain

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// InputMode belongs to the current controller's grant, not the saved identity.
type InputMode string

type InputRule struct {
	Hostname          string          `json:"hostname"`
	IncludeSubdomains bool            `json:"includeSubdomains"`
	Mode              InteractionMode `json:"mode"`
}

type InputPacing struct {
	Mode     InteractionMode `json:"mode"`
	Source   string          `json:"source"`
	Hostname string          `json:"hostname,omitempty"`
	Rule     *InputRule      `json:"rule,omitempty"`
}

// InputPolicy is a snapshot passed across the browser boundary for one action.
// Runtime resolves it against the actual active page before issuing input.
type InputPolicy struct {
	Mode    InputMode
	Default InteractionMode
	Rules   []InputRule
}

func ValidInputMode(mode InputMode) bool {
	return mode == "rules" || mode == "instant" || mode == "natural"
}

func NormalizeInputRules(rules []InputRule) ([]InputRule, error) {
	if len(rules) > 100 {
		return nil, fmt.Errorf("Use at most 100 website rules.")
	}
	result := make([]InputRule, 0, len(rules))
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		if rule.Mode != "instant" && rule.Mode != "natural" {
			return nil, fmt.Errorf("Choose Fast or Natural input for each website rule.")
		}
		host, err := ruleHostname(rule.Hostname)
		if err != nil {
			return nil, err
		}
		if rule.IncludeSubdomains && (host == "localhost" || isIPAddress(host)) {
			return nil, fmt.Errorf("IP addresses and localhost use exact matching; disable Include subdomains.")
		}
		if seen[host] {
			return nil, fmt.Errorf("Keep one input rule per hostname.")
		}
		seen[host] = true
		rule.Hostname = host
		result = append(result, rule)
	}
	return result, nil
}

func ruleHostname(value string) (string, error) {
	bad := func() (string, error) {
		return "", fmt.Errorf("Enter a hostname or HTTP(S) address without credentials or wildcards.")
	}
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 8000 || strings.ContainsAny(value, "*\\") {
		return bad()
	}
	if address, err := netip.ParseAddr(value); err == nil {
		if address.Zone() != "" {
			return bad()
		}
		return address.String(), nil
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
		return bad()
	}
	host := canonicalHostname(u.Hostname())
	if host == "" {
		return bad()
	}
	if isIPAddress(host) || host == "localhost" {
		return host, nil
	}
	suffix, _ := publicsuffix.PublicSuffix(host)
	if suffix == host {
		return "", fmt.Errorf("Use a website hostname, such as example.com, rather than a public suffix.")
	}
	return host, nil
}

func isIPAddress(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

func canonicalHostname(value string) string {
	value = strings.TrimSuffix(strings.ToLower(value), ".")
	if address, err := netip.ParseAddr(value); err == nil {
		if address.Zone() != "" {
			return ""
		}
		return address.String()
	}
	host, err := idna.Lookup.ToASCII(value)
	if err != nil || len(host) == 0 || len(host) > 253 {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return ""
			}
		}
	}
	return host
}

func (policy InputPolicy) Resolve(pageURL string) InputPacing {
	host := ""
	if u, err := url.Parse(pageURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		host = canonicalHostname(u.Hostname())
	}
	result := InputPacing{Mode: policy.Default, Source: "profile", Hostname: host}
	if result.Mode != "natural" {
		result.Mode = "instant"
	}
	if policy.Mode == "instant" || policy.Mode == "natural" {
		result.Mode, result.Source = InteractionMode(policy.Mode), "task"
		return result
	}
	for _, rule := range policy.Rules {
		if host != rule.Hostname && !(rule.IncludeSubdomains && strings.HasSuffix(host, "."+rule.Hostname)) {
			continue
		}
		if result.Rule == nil || len(rule.Hostname) > len(result.Rule.Hostname) {
			result.Mode, result.Source, result.Rule = rule.Mode, "website", new(rule)
		}
	}
	return result
}
