package domain_test

import (
	"aperture/internal/domain"
	"strings"
	"testing"
)

func TestDiagnosticsRedactBeforePublication(t *testing.T) {
	r := domain.NewDiagnosticRedactor("injected-value")
	got := r.Text(`token=abc123 password="two words" Authorization: Bearer opaque Cookie: sid=private; other=value
proxy injected-value https://user:pass@x.test/a?key=secret#frag`)
	for _, secret := range []string{"abc123", "two words", "opaque", "sid=private", "other=value", "injected-value", "user:pass", "key=secret", "frag"} {
		if strings.Contains(got, secret) {
			t.Fatalf("leaked %q: %s", secret, got)
		}
	}
	if u := r.URL("https://user:pass@x.test/a?key=secret#frag"); u != "https://x.test/a" {
		t.Fatalf("URL: %s", u)
	}
}

func TestDiagnosticKnownValuesOverlap(t *testing.T) {
	for i := 0; i < 100; i++ {
		r := domain.NewDiagnosticRedactor("abc", "abcdefgh")
		if got := r.Text("payload abcdefgh"); got != "payload [redacted]" {
			t.Fatalf("overlap leak: %s", got)
		}
	}
	r := domain.NewDiagnosticRedactor("https://private.test/private-path?token=value")
	if got := r.Text("https://private.test/private-path?token=value"); strings.Contains(got, "private-path") {
		t.Fatalf("known URL leaked: %s", got)
	}
}

func TestDiagnosticKnownKeyCannotDisableSecretRecognition(t *testing.T) {
	r := domain.NewDiagnosticRedactor("token", "cookie")
	got := r.Text("token=abc123\nCookie: sid=private")
	for _, secret := range []string{"abc123", "sid=private"} {
		if strings.Contains(got, secret) {
			t.Fatalf("known key disabled recognition: %s", got)
		}
	}
	r = domain.NewDiagnosticRedactor("private-prefix token=value")
	if got := r.Text("private-prefix token=value"); strings.Contains(got, "private-prefix") {
		t.Fatalf("recognition disabled known-value match: %s", got)
	}
}

func TestDiagnosticKnownPrefixCannotDisableURLRecognition(t *testing.T) {
	for _, known := range []string{"https", "h", "private"} {
		r := domain.NewDiagnosticRedactor(known)
		got := r.Text("https://x.test/a?key=credential#fragment")
		if strings.Contains(got, "credential") || strings.Contains(got, "fragment") || strings.Contains(got, "?") || strings.Contains(got, "#") {
			t.Fatalf("known %q disabled URL recognition: %s", known, got)
		}
	}
}

func TestDiagnosticPrefixedAssignmentsAndAuthorities(t *testing.T) {
	r := domain.NewDiagnosticRedactor()
	for _, name := range []string{"token", "auth_token", "id_token", "db_password", "client_api_key", "aws_secret_access_key", "userPassword", "sessionToken", "authToken", "idToken"} {
		for _, value := range []string{"private123", "Bearer private123", "Basic private123"} {
			if got := r.Text(name + "=" + value); strings.Contains(got, "private123") {
				t.Errorf("leaked %s: %s", name, got)
			}
		}
	}
	for _, raw := range []string{"ftp://user:private123@x.test/a", "//user:private123@x.test/a"} {
		if got := r.Text(raw); strings.Contains(got, "private123") {
			t.Errorf("authority leaked: %s", got)
		}
	}
}

func TestDiagnosticBudgetKeepsRecentSecretsAndReadableText(t *testing.T) {
	r := domain.NewDiagnosticRedactor()
	r.Add(strings.Repeat("x", (1<<20)+1))
	r.Add("recent-secret")
	if got := r.Text("ordinary message recent-secret"); got != "ordinary message [redacted]" {
		t.Fatalf("budget disabled diagnostics: %s", got)
	}
	r.Add("oldest-protected")
	for i := 0; i < 300; i++ {
		r.Add(strings.Repeat("a", 4090) + string(rune(1000+i)))
	}
	if got := r.Text("oldest-protected"); got != "oldest-protected" || !r.Degraded() {
		t.Fatalf("eviction did not retire the oldest value: %s", got)
	}
	r.Add("newest-secret")
	if got := r.Text("ordinary message newest-secret"); got != "ordinary message [redacted]" {
		t.Fatalf("eviction disabled diagnostics: %s", got)
	}
}

func TestDiagnosticURLKeepsEmptyAndNonHTTPIdentity(t *testing.T) {
	r := domain.NewDiagnosticRedactor()
	for raw, want := range map[string]string{"": "", "about:blank": "about:blank", "data:text/plain,secret": "data:[redacted]", "blob:https://x.test/private": "blob:[redacted]", "ftp://user:pw@x.test/a?token=secret#f": "ftp://x.test/a"} {
		if got := r.URL(raw); got != want {
			t.Errorf("%q: got %q want %q", raw, got, want)
		}
	}
}

func TestDiagnosticMatchBudgetReportsDegradation(t *testing.T) {
	r := domain.NewDiagnosticRedactor()
	for size := 6; size < 100; size++ {
		r.Add(strings.Repeat("a", size))
	}
	if got := r.Text(strings.Repeat("a", 1000)); got != "[redacted]" {
		t.Fatalf("match-budget fallback: %s", got)
	}
	if !r.Degraded() {
		t.Fatal("match-budget fallback was not reported")
	}
	if got := r.Text("ordinary message"); got != "ordinary message" {
		t.Fatal("fallback poisoned later diagnostics")
	}
}
