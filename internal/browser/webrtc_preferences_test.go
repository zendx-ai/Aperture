package browser_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"github.com/google/uuid"
)

// The public launch boundary receives a synthetic executable that exits before
// opening CDP. Every test here is browser-free, including policy recovery.
func preferenceRuntime(t *testing.T) (*browser.Runtime, string) {
	t.Helper()
	root := t.TempDir()
	binary := filepath.Join(root, "engines", "chrome", "engine-exits")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHROMIUM_PATH", binary)
	r := browser.New(root)
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	profile := filepath.Join(root, "profile")
	if err := r.ConfigureProfileEngine(context.Background(), profile, domain.ProfileEnginePolicy{Family: "testing", Keychain: "system", Acknowledged: true}); err != nil {
		t.Fatal(err)
	}
	return r, profile
}

func launchPreferences(t *testing.T, r *browser.Runtime, profile string, proxied bool) error {
	t.Helper()
	in := domain.RuntimeLaunch{SessionID: uuid.NewString(), DataDir: profile, ArtifactDir: filepath.Join(profile, "artifacts"), UploadDir: filepath.Join(profile, "uploads"), Display: domain.DisplayHeadless, Profile: domain.Profile{Engine: "chromium", Timezone: "UTC", Locale: "en-US", Viewport: domain.Viewport{Width: 1280, Height: 720}}}
	if proxied {
		in.Proxy = &domain.RuntimeProxy{Server: "http://127.0.0.1:8888"}
	}
	_, err := r.Launch(context.Background(), in)
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "ENGINE_LAUNCH_FAILED" {
		t.Fatalf("synthetic launch returned an unexpected result: %v", err)
	}
	return err
}

func TestLaunchPreparationUpdatesWebRTCPreferences(t *testing.T) {
	r, profile := preferenceRuntime(t)
	path := filepath.Join(profile, "Default", "Preferences")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const original = `{"browser":{"custom":true},"large":9007199254740993,"webrtc":{"custom":"keep"}}`
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	for _, proxied := range []bool{true, true, false, false} {
		launchPreferences(t, r, profile, proxied)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var prefs map[string]json.RawMessage
		if err = json.Unmarshal(data, &prefs); err != nil {
			t.Fatal(err)
		}
		if string(prefs["browser"]) != `{"custom":true}` || string(prefs["large"]) != "9007199254740993" {
			t.Fatalf("unrelated preferences changed: %s", data)
		}
		var rtc map[string]json.RawMessage
		if err = json.Unmarshal(prefs["webrtc"], &rtc); err != nil || string(rtc["custom"]) != `"keep"` {
			t.Fatalf("unrelated WebRTC preference changed: %s, %v", data, err)
		}
		for key, value := range map[string]string{"ip_handling_policy": `"disable_non_proxied_udp"`, "multiple_routes_enabled": "false", "nonproxied_udp_enabled": "false"} {
			if proxied && string(rtc[key]) != value || !proxied && rtc[key] != nil {
				t.Fatalf("proxied=%v, %s=%s", proxied, key, rtc[key])
			}
		}
		stat, err := os.Stat(path)
		if err != nil || stat.Mode().Perm() != 0600 {
			t.Fatalf("preferences are not private: %v, %v", stat, err)
		}
	}
}

func TestLaunchPreparationCreatesPrivatePreferences(t *testing.T) {
	for _, proxied := range []bool{true, false} {
		r, profile := preferenceRuntime(t)
		launchPreferences(t, r, profile, proxied)
		for path, permission := range map[string]os.FileMode{filepath.Join(profile, "Default"): 0700, filepath.Join(profile, "Default", "Preferences"): 0600} {
			stat, err := os.Stat(path)
			if err != nil || stat.Mode().Perm() != permission {
				t.Fatalf("new preferences path %s: %v, %v", path, stat, err)
			}
		}
	}
}

func TestLaunchPreparationPreservesInvalidPreferences(t *testing.T) {
	for _, original := range []string{`{"browser":`, `not JSON`, `[]`, `null`, `{"webrtc":42}`} {
		for _, proxied := range []bool{true, false} {
			r, profile := preferenceRuntime(t)
			path := filepath.Join(profile, "Default", "Preferences")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			err := launchPreferences(t, r, profile, proxied)
			if !strings.Contains(strings.ToLower(err.Error()), "preferences") {
				t.Fatalf("invalid preferences reached the engine: %v", err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != original {
				t.Fatalf("invalid preferences were overwritten: %s, %v", data, err)
			}
		}
	}
}
