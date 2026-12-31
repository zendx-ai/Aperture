package browser

import (
	"context"
	"errors"
	"testing"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestFieldOwnerSendGuardRejectsEngineOwnedOverrides(t *testing.T) {
	forbidden := []string{
		"Emulation.setUserAgentOverride",
		"Network.setUserAgentOverride",
		"Emulation.setDeviceMetricsOverride",
		"Emulation.setTimezoneOverride",
		"Emulation.setGeolocationOverride",
		"Emulation.setHardwareConcurrencyOverride",
	}
	for _, method := range forbidden {
		err := checkFieldOwnership(domain.EngineChromiumPersona, method)
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != "ENGINE_FIELD_OWNERSHIP_CONFLICT" {
			t.Fatalf("persona-chromium must reject %s with ENGINE_FIELD_OWNERSHIP_CONFLICT, got %v", method, err)
		}
		if err := checkFieldOwnership(domain.EngineChromeRegular, method); err != nil {
			t.Fatalf("regular chrome must allow controller %s, got %v", method, err)
		}
	}
}

func TestFieldOwnerSendPageConfigAndTargetPause(t *testing.T) {
	var sent []string
	s := &running{
		input: domain.RuntimeLaunch{
			Profile: domain.Profile{
				Engine:       domain.EngineChromiumPersona,
				Locale:       "en-US",
				Timezone:     "UTC",
				Viewport:     domain.Viewport{Width: 1280, Height: 720},
				HardwareMode: domain.HardwareSameClass,
				Seed:         42,
			},
		},
		sendCDP: func(_, method string, _ any) func(context.Context) ([]byte, error) {
			sent = append(sent, method)
			return func(context.Context) ([]byte, error) { return []byte("{}"), nil }
		},
	}
	c := targetSession{browser: s, id: "t1", ctx: context.Background()}
	if err := sendPageConfig(c, s.input, &nativeIdentity{ua: "Test"}, "page")(context.Background()); err != nil {
		t.Fatalf("sendPageConfig on persona-chromium failed: %v", err)
	}
	if err := s.sendIdentityOverrides(c, "page")(context.Background()); err != nil {
		t.Fatalf("sendIdentityOverrides on persona-chromium failed: %v", err)
	}
	if err := s.sendWorkerIdentity(c)(context.Background()); err != nil {
		t.Fatalf("sendWorkerIdentity on persona-chromium failed: %v", err)
	}
	if len(sent) != 2 || sent[0] != "Emulation.setLocaleOverride" || sent[1] != sent[0] {
		t.Fatalf("persona-chromium must receive only its locale, for the page and the worker; got %v", sent)
	}

	// Regular Chrome must still emit controller identity overrides and pause targets.
	sent = nil
	s.input.Profile.Engine = domain.EngineChromeRegular
	if err := sendPageConfig(c, s.input, &nativeIdentity{ua: "Test"}, "page")(context.Background()); err != nil {
		t.Fatalf("sendPageConfig on regular chrome failed: %v", err)
	}
	if len(sent) == 0 {
		t.Fatal("expected controller overrides on regular chrome")
	}

	// Direct targetSession.send must fail closed on engine-owned field.
	s.input.Profile.Engine = domain.EngineChromiumPersona
	err := c.send(proto.EmulationSetUserAgentOverride{UserAgent: "override"})(context.Background())
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != "ENGINE_FIELD_OWNERSHIP_CONFLICT" {
		t.Fatalf("expected ENGINE_FIELD_OWNERSHIP_CONFLICT from targetSession.send, got %v", err)
	}
}
