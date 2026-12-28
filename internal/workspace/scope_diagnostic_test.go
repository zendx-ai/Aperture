package workspace

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"aperture/internal/domain"
)

type scopeFixtureError struct {
	code       string
	diagnostic domain.ScopeDiagnostic
}

func (e scopeFixtureError) CodeValue() string { return e.code }
func (e scopeFixtureError) Error() string {
	return "Browser said https://fixture-user:fixture-password@example.test/fixture-path?secret=fixture-query."
}
func (e scopeFixtureError) MessageValue() string                         { return e.Error() }
func (e scopeFixtureError) ScopeDiagnosticValue() domain.ScopeDiagnostic { return e.diagnostic }

func TestCanonicalScopeDiagnosticErrors(t *testing.T) {
	for _, test := range []struct {
		name, code, message string
		diagnostic          domain.ScopeDiagnostic
	}{
		{"unrecognized payload", "SCOPE_VIOLATION", safeRuntimeMessages["scope_violation"], domain.ScopeDiagnostic{}},
		{"wrong code", "SCOPE_VIOLATION", safeRuntimeMessages["scope_violation"], domain.BlankEvaluationDiagnostic()},
		{"requested destination", "SCOPE_VIOLATION", "The requested destination is outside the allowed origins (https://example.test:8443). Inspect the session before resuming.", domain.ScopeDestinationDiagnostic("https://fixture-user:fixture-password@example.test:8443/fixture-path?secret=fixture-query", false, domain.NewDiagnosticRedactor())},
		{"blank evaluation", "FRAME_OUT_OF_SCOPE", "The page is at about:blank. Navigate to an allowed origin before evaluating.", domain.BlankEvaluationDiagnostic()},
	} {
		t.Run(test.name, func(t *testing.T) {
			problem := asError(fmt.Errorf("wrapped runtime failure: %w", scopeFixtureError{code: test.code, diagnostic: test.diagnostic}))
			if problem.StatusCode != http.StatusForbidden || problem.Code != strings.ToLower(test.code) || problem.Message != test.message {
				t.Fatalf("unexpected canonical error: %#v", problem)
			}
		})
	}
}
