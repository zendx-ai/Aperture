package domain

import (
	"strings"
	"testing"
)

func TestScopeDestinationDiagnostic(t *testing.T) {
	for _, test := range []struct {
		name, raw, origin, secret string
	}{
		{"credentials and location", "https://fixture-user:fixture-password@Example.test:8443/fixture-path?token=fixture-query#fixture-fragment", "https://example.test:8443", ""},
		{"default port", "https://example.test:0443/somewhere", "https://example.test", ""},
		{"IPv6 port", "http://[::1]:1234/private", "http://[::1]:1234", ""},
		{"unsupported scheme", "data:text/plain,fixture-content", "", ""},
		{"invalid port", "https://fixture-host.test:99999/private", "", ""},
		{"invalid hostname", "https://fixture_host.test/private", "", ""},
		{"control character", "https://safe.test\nfixture-text", "", ""},
		{"secret hostname", "https://fixture-secret.example.test/private", "", "FIXTURE-SECRET"},
		{"secret IDN", "https://xn--bcher-kva.example.test/private", "", "bücher"},
		{"degraded redaction", "https://example.test/private", "", strings.Repeat("x", 4097)},
	} {
		t.Run(test.name, func(t *testing.T) {
			message := ScopeDestinationDiagnostic(test.raw, true, NewDiagnosticRedactor(test.secret)).MessageFor("scope_violation")
			want := "The browser reached a destination outside the allowed origins"
			if test.origin != "" {
				want += " (" + test.origin + ")"
			}
			want += ". Inspect the session before resuming."
			if message != want {
				t.Fatalf("message = %q, want %q", message, want)
			}
		})
	}
}
