package launch

import (
	"errors"
	"testing"
)

func TestDispatchDoctorUsesSharedResolverWithoutOpeningApp(t *testing.T) {
	expected := errors.New("private workspace unavailable")
	resolved := false
	fallback := false
	resolve := func() (string, error) { resolved = true; return "", expected }
	err := Main([]string{"doctor"}, Shared("aperture", resolve, resolve), func() error { fallback = true; return nil })
	if !errors.Is(err, expected) || !resolved || fallback {
		t.Fatalf("doctor dispatch err=%v resolved=%v fallback=%v", err, resolved, fallback)
	}
}
