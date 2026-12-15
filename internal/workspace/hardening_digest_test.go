package workspace

import (
	"testing"

	"aperture/internal/domain"
)

func TestProfileExecutionDigestCompatibilityWithHardeningModes(t *testing.T) {
	w := &Workspace{key: []byte("0123456789abcdef0123456789abcdef")}

	base := domain.Profile{
		ID:       "p-digest",
		Engine:   "chromium",
		Locale:   "en-US",
		Timezone: "UTC",
		Viewport: domain.Viewport{Width: 1280, Height: 720},
		Seed:     1000,
	}
	explicitDefault := base
	explicitDefault.HardwareMode = domain.HardwareNative
	explicitDefault.BehaviorMode = domain.BehaviorStandard

	for _, ver := range []int{0, 1, 2} {
		dOmitted, err := w.profileExecutionDigestVersion(base, ver)
		if err != nil {
			t.Fatalf("digest v%d failed: %v", ver, err)
		}
		dExplicit, err := w.profileExecutionDigestVersion(explicitDefault, ver)
		if err != nil {
			t.Fatalf("digest v%d explicit defaults failed: %v", ver, err)
		}
		if dOmitted != dExplicit {
			t.Fatalf("digest v%d mismatch between omitted and explicit defaults: %s != %s", ver, dOmitted, dExplicit)
		}
	}

	v2Base, err := w.profileExecutionDigestVersion(base, 2)
	if err != nil {
		t.Fatal(err)
	}
	hwOpted := base
	hwOpted.HardwareMode = domain.HardwareSameClass
	v2HW, err := w.profileExecutionDigestVersion(hwOpted, 2)
	if err != nil || v2HW == v2Base {
		t.Fatalf("v2 digest did not reflect HardwareSameClass: base=%s hw=%s err=%v", v2Base, v2HW, err)
	}
	bhOpted := base
	bhOpted.BehaviorMode = domain.BehaviorHuman
	v2BH, err := w.profileExecutionDigestVersion(bhOpted, 2)
	if err != nil || v2BH == v2Base || v2BH == v2HW {
		t.Fatalf("v2 digest did not reflect BehaviorHuman: base=%s hw=%s bh=%s err=%v", v2Base, v2HW, v2BH, err)
	}

	// Pre-feature queued Run digests (v0/v1) must reject newly enabled modes with profile_changed (409).
	for _, ver := range []int{0, 1} {
		for _, mutated := range []domain.Profile{hwOpted, bhOpted} {
			if _, err := w.profileExecutionDigestVersion(mutated, ver); err == nil {
				t.Fatalf("expected v%d digest to reject opted-in mode %+v", ver, mutated)
			}
		}
	}
}
