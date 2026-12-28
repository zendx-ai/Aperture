package domain

import (
	"net/url"
	"strings"

	"golang.org/x/net/idna"
)

// ScopeDiagnostic carries display-only information from an existing scope
// denial. It cannot change the scope decision or supply free-form error text.
type ScopeDiagnostic struct {
	code    string
	message string
}

func (d ScopeDiagnostic) MessageFor(code string) string {
	if code == d.code {
		return d.message
	}
	return ""
}

func BlankEvaluationDiagnostic() ScopeDiagnostic {
	return ScopeDiagnostic{
		code:    "frame_out_of_scope",
		message: "The page is at about:blank. Navigate to an allowed origin before evaluating.",
	}
}

func ScopeDestinationDiagnostic(raw string, reached bool, redactor *DiagnosticRedactor) ScopeDiagnostic {
	message := "The requested destination is outside the allowed origins"
	if reached {
		message = "The browser reached a destination outside the allowed origins"
	}
	if origin := diagnosticOrigin(raw, redactor); origin != "" {
		message += " (" + origin + ")"
	}
	return ScopeDiagnostic{
		code:    "scope_violation",
		message: message + ". Inspect the session before resuming.",
	}
}

func diagnosticOrigin(raw string, redactor *DiagnosticRedactor) string {
	u, err := url.Parse(raw)
	if err != nil || redactor == nil {
		return ""
	}
	// Rebuild from the authority only. CanonicalOrigin validates and bounds
	// the host and port. This projection is never an input to enforcement.
	authority := u.Scheme + "://" + u.Host
	origin, err := CanonicalOrigin(authority)
	if err != nil {
		return ""
	}
	// The browser can lowercase hosts or provide their ASCII DNS form.
	// Check both forms against registered secrets before disclosing the origin.
	decodedHost, _ := idna.Lookup.ToUnicode(u.Hostname())
	authority = strings.ToLower(authority)
	decodedHost = strings.ToLower(decodedHost)
	redactor.mu.RLock()
	defer redactor.mu.RUnlock()
	if redactor.Degraded() {
		return ""
	}
	for secret := range redactor.secrets {
		secret = strings.ToLower(secret)
		if strings.Contains(authority, secret) || strings.Contains(origin, secret) || strings.Contains(decodedHost, secret) {
			return ""
		}
	}
	return origin
}
