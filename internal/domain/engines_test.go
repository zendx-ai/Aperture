package domain

import (
	"strings"
	"testing"
)

func TestEngineStalenessWarning(t *testing.T) {
	if got := EngineStalenessWarning("150.0.7871.186", "159.0.8154.113"); !strings.Contains(got, "9 major versions") {
		t.Fatalf("expected 9 major versions warning, got %q", got)
	}
	if got := EngineStalenessWarning("158.0.1.2", "Chrome/159.0.8154.113"); !strings.Contains(got, "installed Chrome 159.0.8154.113 by 1 major version") || strings.Contains(got, "versions") {
		t.Fatalf("expected singular 1 major version warning, got %q", got)
	}
	for _, tc := range [][2]string{
		{"159.0.8154.113", "159.0.8154.113"},
		{"160.0.0.0", "159.0.8154.113"},
		{"fake", "159.0.8154.113"},
		{"150.0.7871.186", ""},
	} {
		if got := EngineStalenessWarning(tc[0], tc[1]); got != "" {
			t.Fatalf("EngineStalenessWarning(%q, %q) = %q, want empty", tc[0], tc[1], got)
		}
	}
}
