package domain

import "testing"

func TestEngineRegistryCompleteness(t *testing.T) {
	kinds := AllEngineKinds()
	if len(kinds) != 4 {
		t.Fatalf("expected 4 registered engines, got %d: %v", len(kinds), kinds)
	}
	for _, kind := range kinds {
		desc, ok := LookupEngine(kind)
		if !ok {
			t.Fatalf("missing descriptor for %q", kind)
		}
		if !kind.Valid() {
			t.Fatalf("expected %q to be valid", kind)
		}
		if desc.Protocol != ProtocolCDP {
			t.Fatalf("expected Chromium-only CDP protocol for %q, got %q", kind, desc.Protocol)
		}
		if len(desc.DisplayModes) == 0 || len(desc.ProxySchemes) == 0 || len(desc.KeychainModes) == 0 {
			t.Fatalf("incomplete descriptor for %q", kind)
		}
		if desc.CheckpointLayout == "" {
			t.Fatalf("missing checkpoint layout for %q", kind)
		}
		for _, field := range AllIdentityFields() {
			owner, ok := desc.FieldOwner[field]
			if !ok || (owner != OwnerController && owner != OwnerEngine) {
				t.Fatalf("engine %q missing valid owner for field %q", kind, field)
			}
		}
	}
}

func TestEngineRegistryFieldOwnership(t *testing.T) {
	if EngineOwnsField(EngineChromeRegular, FieldUA) {
		t.Fatal("regular chrome must remain controller-owned")
	}
	if EngineOwnsField(EngineLinuxWorker, FieldUA) {
		t.Fatal("legacy linux worker must remain controller-owned")
	}
	for _, field := range allIdentityFields {
		if EngineOwnsField(EngineChromiumPersona, field) != (field != FieldLocale) {
			t.Fatalf("persona-chromium must own every identity field except locale; got %s wrong", field)
		}
	}
	if !EngineOwnsField(EngineAndroidDevice, FieldUA) || !EngineOwnsField(EngineAndroidDevice, FieldScreenMetrics) {
		t.Fatal("android-device must own UA and screen metrics")
	}
	if EngineOwnsField(EngineAndroidDevice, FieldTimezone) {
		t.Fatal("android-device allows controller-managed timezone when explicitly requested")
	}
}

func TestEngineRegistryLegacyBehaviorPreserved(t *testing.T) {
	if !EngineChromeRegular.IsNative() || !EngineChromiumPersona.IsNative() {
		t.Fatal("expected native engines to report IsNative=true")
	}
	if EngineLinuxWorker.IsNative() || EngineAndroidDevice.IsNative() {
		t.Fatal("linux worker and android device must not report IsNative=true")
	}
	if got := EngineLinuxWorker.DisplayModes(); len(got) != 1 || got[0] != DisplayWindow {
		t.Fatalf("unexpected linux worker display modes: %v", got)
	}
	if got := EngineKind("gecko"); got.Valid() {
		t.Fatal("gecko must not be registered in Chromium-only architecture")
	}
}
