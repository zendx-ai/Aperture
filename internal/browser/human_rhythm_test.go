package browser

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestNaturalRhythmFatigueRecoveryAndBounds(t *testing.T) {
	var rhythm naturalRhythm
	seed := 4242
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	initial, _ := rhythm.begin(seed, at)
	if math.IsNaN(initial) || initial < 0 || initial > 0.10 {
		t.Fatalf("initial fatigue = %v, want within [0, 0.10]", initial)
	}

	high := initial
	for i := 0; i < 30; i++ {
		at = at.Add(3 * time.Second)
		high, _ = rhythm.begin(seed, at)
		if high < 0 || high > 1 {
			t.Fatalf("fatigue out of bounds during active session: %v", high)
		}
		rhythm.end(at.Add(2*time.Second), 2*time.Second)
	}
	if high <= initial+0.2 {
		t.Fatalf("60s of active input did not raise fatigue enough: initial=%v high=%v", initial, high)
	}

	later := at.Add(2*time.Second + 10*time.Minute)
	recovered, _ := rhythm.begin(seed, later)
	if recovered < 0 || recovered >= high/4 {
		t.Fatalf("idle time did not recover fatigue: high=%v recovered=%v", high, recovered)
	}

	for i := 0; i < 120; i++ {
		at = at.Add(20 * time.Second)
		_, _ = rhythm.begin(seed, at)
		rhythm.end(at.Add(15*time.Second), 15*time.Second)
	}
	clamped := rhythm.fatigue
	if clamped < 0 || clamped > 1 {
		t.Fatalf("fatigue exceeded clamp after long active session: %v", clamped)
	}
	if math.IsNaN(clamped) || math.IsInf(clamped, 0) {
		t.Fatalf("fatigue must remain finite, got %v", clamped)
	}
}

func TestNaturalRhythmSwitchesSeedStateAndDrawsDistractionDeterministically(t *testing.T) {
	var rhythm naturalRhythm
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	_, _ = rhythm.begin(1, at)
	rhythm.end(at.Add(30*time.Second), 30*time.Second)
	switched, distracted := rhythm.begin(2, at.Add(31*time.Second))
	if switched < 0 || switched > 0.10 {
		t.Fatalf("new seed did not reset session fatigue: %v", switched)
	}

	first := distracted
	_, second := rhythm.begin(2, at.Add(31*time.Second))
	if first != second {
		t.Fatal("same seed, action and timestamp must draw the same distraction decision")
	}

	distractions := 0
	for seed := 1; seed <= 400; seed++ {
		var probe naturalRhythm
		_, decision := probe.begin(seed, at)
		if decision {
			distractions++
		}
	}
	if distractions == 0 || distractions > 60 {
		t.Fatalf("distraction rate outside expected bounded range: %d/400", distractions)
	}
}

func TestApplyRhythmChangesTimingOnlyAndHonorsShortDeadlines(t *testing.T) {
	persona := newMotorPersona(4242, true)
	baseTempo, baseInterval, baseTypo, baseOvershoot := persona.baseTempoMS, persona.reportIntervalMS, persona.typoRate, persona.overshootRate
	persona.applyRhythm(1, true, context.Background())
	if persona.baseTempoMS <= baseTempo || persona.baseTempoMS > baseTempo*1.15 {
		t.Fatalf("fatigue tempo multiplier out of bounds: %v -> %v", baseTempo, persona.baseTempoMS)
	}
	if persona.reportIntervalMS <= baseInterval || persona.reportIntervalMS > baseInterval*1.13 {
		t.Fatalf("fatigue report interval multiplier out of bounds: %v -> %v", baseInterval, persona.reportIntervalMS)
	}
	if persona.typoRate <= baseTypo || persona.typoRate > baseTypo*1.81 {
		t.Fatalf("fatigue typo multiplier out of bounds: %v -> %v", baseTypo, persona.typoRate)
	}
	if persona.overshootRate > 0.42 || persona.overshootRate < baseOvershoot {
		t.Fatalf("fatigue overshoot rate out of bounds: %v -> %v", baseOvershoot, persona.overshootRate)
	}
	if !persona.distraction || persona.distractionAfter < 2 || persona.distractionAfter > 4 {
		t.Fatalf("expected bounded distraction plan, got enabled=%v after=%d", persona.distraction, persona.distractionAfter)
	}

	shortCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	short := newMotorPersona(4242, true)
	short.applyRhythm(1, true, shortCtx)
	if short.distraction {
		t.Fatal("distraction must be disabled when the action deadline is short")
	}

	clear := newMotorPersona(4242, true)
	clear.applyRhythm(-1, false, context.Background())
	if clear.distraction || math.IsNaN(clear.baseTempoMS) || clear.typoRate <= 0 {
		t.Fatal("zero fatigue must keep a valid persona without distraction")
	}

	var nilPersona *motorPersona
	nilPersona.applyRhythm(1, true, context.Background())
}
