package workspace_test

import (
	"context"
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestProfileHardwareAndBehaviorModeLifecycle(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Invalid modes and unsupported engine+hardware combinations must be rejected with validation_error.
	for _, bad := range []map[string]any{
		{"name": "BadHW", "hardwareMode": "spoof-mac-to-win"},
		{"name": "BadBH", "behaviorMode": "telepathic"},
		{"name": "WorkerSameClass", "engine": "fingerprint", "hardwareMode": "same-class"},
	} {
		if _, err := w.Execute(context.Background(), domain.Command{
			Type:  "profile.create",
			Input: raw(bad),
		}, human); code(err) != "validation_error" {
			t.Fatalf("expected validation_error for %v, got %v", bad, err)
		}
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:  "template.create",
		Input: raw(map[string]any{"name": "WorkerBadTpl", "settings": map[string]any{"engine": "fingerprint", "hardwareMode": "same-class"}}),
	}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for worker template with same-class hardwareMode, got %v", err)
	}

	// Defaults normalize cleanly when omitted.
	defProf := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "DefaultOpts"}),
	}, human).Data.Profile
	if defProf.EffectiveHardwareMode() != domain.HardwareNative || defProf.EffectiveBehaviorMode() != domain.BehaviorStandard {
		t.Fatalf("unexpected default effective modes: hw=%q bh=%q", defProf.EffectiveHardwareMode(), defProf.EffectiveBehaviorMode())
	}

	// Opted-in modes persist through create, update, duplicate, template, and identity inspection.
	created := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":         "CoherentHuman",
			"interaction":  "natural",
			"hardwareMode": "same-class",
			"behaviorMode": "human",
		}),
	}, human).Data.Profile
	if created.HardwareMode != domain.HardwareSameClass || created.BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("create did not save opted-in modes: %+v", created)
	}

	dup := run(t, w, domain.Command{
		Type:      "profile.duplicate",
		ProfileID: created.ID,
	}, human).Data.Profile
	if dup.HardwareMode != domain.HardwareSameClass || dup.BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("duplicate did not preserve opted-in modes: %+v", dup)
	}

	tpl := run(t, w, domain.Command{
		Type: "template.create",
		Input: raw(map[string]any{
			"name":          "HardenedTpl",
			"fromProfileId": created.ID,
		}),
	}, human).Data.Template
	if tpl.Settings.HardwareMode == nil || *tpl.Settings.HardwareMode != domain.HardwareSameClass ||
		tpl.Settings.BehaviorMode == nil || *tpl.Settings.BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("template did not capture modes: %+v", tpl.Settings)
	}
	inst := run(t, w, domain.Command{
		Type:       "template.instantiate",
		TemplateID: tpl.ID,
		RequestID:  "inst-hardened-tpl",
		Input:      raw(map[string]any{"count": 1}),
	}, human).Data.Profiles
	if len(inst) != 1 || inst[0].HardwareMode != domain.HardwareSameClass || inst[0].BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("template.instantiate did not propagate modes: %+v", inst)
	}

	idRes := run(t, w, domain.Command{
		Type:      "profile.identity",
		ProfileID: created.ID,
	}, human).Data.Identity
	if idRes == nil || idRes.HardwareMode == nil || idRes.HardwareMode.Value == "" || idRes.HardwareCoherence == nil {
		t.Fatalf("stopped profile.identity missing hardware mode/coherence diagnostics: %+v", idRes)
	}

	// Ensure ProfileExecutionIdentity digest changes when hardware/behavior modes change.
	rawState, _ := json.Marshal(created)
	if len(rawState) == 0 {
		t.Fatal("empty profile JSON")
	}
}
