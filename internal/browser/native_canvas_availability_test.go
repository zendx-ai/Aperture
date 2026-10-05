package browser

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestNativeCanvasProfileAvailabilityHonorsBuildPins(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("native Canvas installer targets Intel macOS")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dataDir := t.TempDir()
	// This bundle exercises installation and public availability only. Its
	// synthetic launcher is never executed.
	if _, err := SetupNativeCanvas(ctx, dataDir, canvasExportFixture(t)); err != nil {
		t.Fatal(err)
	}
	currentPath := filepath.Join(dataDir, "engines", "native-canvas", "current")
	installedPin, err := os.ReadFile(currentPath)
	if err != nil {
		t.Fatal(err)
	}
	profiles := []domain.Profile{
		{ID: "saved-native", Engine: "native-fingerprint"},
		{ID: "new-native", Engine: "native-fingerprint"},
	}
	pinPaths := make([]string, len(profiles))
	for index, profile := range profiles {
		directory := filepath.Join(dataDir, "profiles", profile.ID)
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		pinPaths[index] = filepath.Join(directory, ".aperture-native-build")
	}
	if err := os.WriteFile(pinPaths[0], installedPin, 0600); err != nil {
		t.Fatal(err)
	}
	r := New(dataDir)
	t.Cleanup(func() { _ = r.Close() })

	assertGlobalAvailability := func(want bool) {
		t.Helper()
		engines, err := r.Engines(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, engine := range engines {
			if engine.ID == "native-fingerprint" {
				assertNativeCanvasAvailability(t, domain.EngineAvailability{
					Available: engine.Available, Version: engine.Version, Reason: engine.Reason,
				}, want)
				return
			}
		}
		t.Fatal("native Canvas engine is missing from public engine status")
	}
	assertProfileAvailability := func(saved, unpinned bool) {
		t.Helper()
		directories := map[string]string{}
		for _, profile := range profiles {
			directories[profile.ID] = filepath.Join(dataDir, "profiles", profile.ID)
		}
		statuses, err := r.ProfileEngines(ctx, directories)
		if err != nil {
			t.Fatal(err)
		}
		for index, want := range []bool{saved, unpinned} {
			status, exists := statuses[profiles[index].ID]
			if !exists {
				t.Fatalf("availability is missing for profile %q", profiles[index].ID)
			}
			assertNativeCanvasAvailability(t, status, want)
		}
		if _, err := os.Lstat(pinPaths[1]); !os.IsNotExist(err) {
			t.Fatalf("availability inspection must not pin an unlaunched profile: %v", err)
		}
	}

	assertGlobalAvailability(true)
	assertProfileAvailability(true, true)

	// A damaged default must not prevent an existing profile from selecting
	// its healthy installed build. A new profile still needs a valid default.
	missingBuild := []byte(strings.Repeat("0", 64) + "\n")
	if err := os.WriteFile(currentPath, missingBuild, 0600); err != nil {
		t.Fatal(err)
	}
	assertGlobalAvailability(false)
	assertProfileAvailability(true, false)
	if actual, err := os.ReadFile(pinPaths[0]); err != nil || string(actual) != string(installedPin) {
		t.Fatalf("availability inspection changed the saved build pin: %q, %v", actual, err)
	}

	// Conversely, a healthy global default must not hide an invalid saved pin
	// by silently selecting a different build for the existing profile.
	if err := os.WriteFile(currentPath, installedPin, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinPaths[0], missingBuild, 0600); err != nil {
		t.Fatal(err)
	}
	assertGlobalAvailability(true)
	assertProfileAvailability(false, true)
	if actual, err := os.ReadFile(pinPaths[0]); err != nil || string(actual) != string(missingBuild) {
		t.Fatalf("availability inspection rewrote the invalid saved pin: %q, %v", actual, err)
	}
}

func assertNativeCanvasAvailability(t *testing.T, status domain.EngineAvailability, want bool) {
	t.Helper()
	if status.Available != want {
		t.Fatalf("native Canvas availability = %+v, want available=%t", status, want)
	}
	if want {
		if status.Version == nil || *status.Version != "150.0.7871.186" || status.Reason != "" {
			t.Fatalf("available native Canvas engine must report its pinned version without an error: %+v", status)
		}
	} else if status.Version != nil || strings.TrimSpace(status.Reason) == "" {
		t.Fatalf("unavailable native Canvas engine must report an actionable reason without claiming a version: %+v", status)
	}
}
