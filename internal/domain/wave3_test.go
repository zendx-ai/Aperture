package domain

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func jsonFieldNames(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if f.Anonymous && tag == "" {
			out = append(out, jsonFieldNames(f.Type)...)
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		out = append(out, name)
	}
	return out
}

func TestWave3GoAndTypeScriptKeyParity(t *testing.T) {
	rawBytes, err := os.ReadFile("../../src/shared/wave3.parity.ts")
	if err != nil {
		t.Fatal(err)
	}
	content := string(rawBytes)
	const startMarker = "export const WAVE3_KEYS = "
	const endMarker = " as const;"
	start := strings.Index(content, startMarker)
	if start < 0 {
		t.Fatal("missing WAVE3_KEYS start marker")
	}
	rest := content[start+len(startMarker):]
	end := strings.Index(rest, endMarker)
	if end < 0 {
		t.Fatal("missing WAVE3_KEYS end marker")
	}
	jsonText := rest[:end]
	jsonText = regexp.MustCompile(`(?m)^(\s*)([A-Za-z0-9_]+):`).ReplaceAllString(jsonText, `$1"$2":`)
	jsonText = regexp.MustCompile(`,(\s*[\]}])`).ReplaceAllString(jsonText, `$1`)
	var expected map[string][]string
	if err := json.Unmarshal([]byte(jsonText), &expected); err != nil {
		t.Fatal(err)
	}
	types := map[string]any{
		"Blocker":                Blocker{},
		"Proxy":                  Proxy{},
		"ProxyCheck":             ProxyCheck{},
		"ProxyCountryAcceptance": ProxyCountryAcceptance{},
		"Route":                  Route{},
		"Group":                  Group{},
		"GeolocationPolicy":      GeolocationPolicy{},
		"IdentityProvenance":     IdentityProvenance{},
		"TemplateSettings":       TemplateSettings{},
		"Template":               Template{},
		"ItemOutcome":            ItemOutcome{},
		"BulkCounts":             BulkCounts{},
		"BulkOperation":          BulkOperation{},
		"PartitionKey":           PartitionKey{},
		"Cookie":                 Cookie{},
		"CookieLossCounts":       CookieLossCounts{},
		"CookieExportResult":     CookieExportResult{},
		"CookieImportResult":     CookieImportResult{},
		"WebRTCIdentity":         WebRTCIdentity{},
		"ExtensionInfo":          ExtensionInfo{},
		"IdentityReport":         IdentityReport{},
		"RetentionSettings":      RetentionSettings{},
		"Profile":                Profile{},
	}
	if len(expected) != len(types) {
		t.Fatalf("key schema mismatch: json=%d go=%d", len(expected), len(types))
	}
	for name, sample := range types {
		got := slices.Clone(jsonFieldNames(reflect.TypeOf(sample)))
		want := slices.Clone(expected[name])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s keys mismatch:\ngot:  %v\nwant: %v", name, got, want)
		}
	}
}

func TestParseProxyLineAndServer(t *testing.T) {
	valid := []struct {
		line               string
		scheme, host, u, p string
		port               int
	}{
		{"http://user:pass@proxy.test:8080", "http", "proxy.test", "user", "pass", 8080},
		{"https://[::1]", "https", "::1", "", "", 443},
		{"socks5://[fe80::1%en0]", "socks5", "fe80::1%en0", "", "", 1080},
		{"[2001:db8::1]:8080", "http", "2001:db8::1", "", "", 8080},
		{"user:pass@[2001:db8::1]:8080", "http", "2001:db8::1", "user", "pass", 8080},
		{"[2001:db8::1]:8080:user:pass", "http", "2001:db8::1", "user", "pass", 8080},
		{"proxy.test:8080:user:abc@evil.example", "http", "proxy.test", "user", "abc@evil.example", 8080},
		{"proxy.test:8080:user:abc:def@evil.example", "http", "proxy.test", "user", "abc:def@evil.example", 8080},
	}
	for _, tc := range valid {
		ep, u, p, err := ParseProxyLine(tc.line)
		if err != nil {
			t.Fatalf("ParseProxyLine(%q) failed: %v", tc.line, err)
		}
		if ep.Scheme != tc.scheme || ep.Host != tc.host || ep.Port != tc.port || u != tc.u || p != tc.p {
			t.Fatalf("ParseProxyLine(%q) = (%+v, %q, %q), want (%s, %s, %d, %q, %q)", tc.line, ep, u, p, tc.scheme, tc.host, tc.port, tc.u, tc.p)
		}
	}
	for _, bad := range []string{
		"", "ftp://proxy.test:21", "http://proxy.test:", "http://999.1.1.1:8080",
		"http://[::1::2]:8080", "http://[1:2:3:4:5:6:7:8:9]:8080", "http://proxy.test/path",
		"http://proxy.test:8080?x=1", "proxy.test:8080:user:abc@other.test:9000", "user:pass@proxy.test",
	} {
		if _, _, _, err := ParseProxyLine(bad); err == nil {
			t.Fatalf("ParseProxyLine(%q) unexpectedly succeeded", bad)
		}
	}
	if err := EngineKind("fingerprint").AcceptsProxy("socks5", true); err != nil {
		t.Fatalf("expected worker engine to accept authenticated socks5 via local relay: %v", err)
	}
	if err := EngineKind("chromium").AcceptsProxy("socks5", true); err != nil {
		t.Fatalf("expected native engine to accept authenticated socks5: %v", err)
	}
}
