package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestProfilesKeepTheirEngineFamily(t *testing.T) {
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	launch := func(engine domain.EngineKind, profile string) error {
		_, err := r.Launch(ctx, sessionLaunch(root, uuid.NewString(), domain.Profile{Engine: engine, StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) { in.DataDir = profile }))
		return err
	}
	// A Canvas profile switched to ordinary Chromium must not run its pinned
	// build without the Canvas pin and bundle verification.
	canvas := filepath.Join(root, "canvas")
	if err := os.MkdirAll(canvas, 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = privateJSON(enginePolicyPath(canvas), nativeProfilePolicy{Schema: 1, Executable: executable, Family: "native-fingerprint", KeychainMode: "system"}); err != nil {
		t.Fatal(err)
	}
	if code := ownerErrorCode(launch("chromium", canvas)); code != "ENGINE_POLICY_INVALID" {
		t.Fatalf("Canvas profile opened as ordinary Chromium: %q", code)
	}
	// Unpinned state from another family must not be re-keyed by Canvas.
	legacy := filepath.Join(root, "legacy")
	if err = os.MkdirAll(filepath.Join(legacy, "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	if code := ownerErrorCode(launch("native-fingerprint", legacy)); code != "LEGACY_ENGINE_REVIEW_REQUIRED" {
		t.Fatalf("legacy profile opened by the Canvas engine without review: %q", code)
	}
	if _, err = os.Stat(enginePolicyPath(legacy)); !os.IsNotExist(err) {
		t.Fatal("rejected Canvas launch recorded a policy for the legacy profile")
	}
}

func TestEngineQualificationMatchesCards(t *testing.T) {
	r := New(t.TempDir())
	defer r.Close()
	cards, err := r.Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if card.ID == "chromium" {
			continue
		}
		policy := nativeProfilePolicy{Family: card.EngineFamily, KeychainMode: card.KeychainMode}
		if got := policy.qualification(); got != card.Qualification {
			t.Errorf("%s session qualification = %q, card = %q", card.ID, got, card.Qualification)
		}
		policy.KeychainMode = "legacy-mock"
		if got := policy.qualification(); got != "legacy" {
			t.Errorf("legacy precedence: %q", got)
		}
	}
}

func TestNewProfileAvailabilityUsesLaunchCandidates(t *testing.T) {
	t.Setenv("APERTURE_CHROMIUM_PATH", filepath.Join(t.TempDir(), "missing-chrome"))
	r := New(t.TempDir())
	defer r.Close()
	cards, err := r.Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cards[0].Available {
		t.Error("new-profile engine is available despite its selected executable being absent")
	}
	if _, err = r.selectNativePolicy(context.Background(), t.TempDir()); ownerErrorCode(err) != "ENGINE_UNAVAILABLE" {
		t.Fatalf("launch policy: %v", err)
	}
}

func TestExplicitTestingRecoveryKeepsSeparateCandidates(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Chrome for Testing")
	if err := os.WriteFile(path, []byte("testing-browser"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHROMIUM_PATH", path)
	r := New(root)
	defer r.Close()
	profile := filepath.Join(root, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.ConfigureProfileEngine(context.Background(), profile, domain.ProfileEnginePolicy{Family: "testing", Keychain: "system", Acknowledged: true}); err != nil {
		t.Fatal(err)
	}
	saved, valid, err := domain.ReadStoredProfileEngine(profile)
	policy := nativeProfilePolicy(saved)
	if err != nil || !valid || policy.Executable != path || policy.qualification() != "testing-only" {
		t.Fatalf("explicit testing policy: %+v valid=%v err=%v", policy, valid, err)
	}
	if policy.qualification() == "maintained" {
		t.Fatal("testing recovery inherited regular-browser qualification")
	}
}
