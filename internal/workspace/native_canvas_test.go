package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestNativeCanvasEngineChoicePersistsWithoutChangingLinuxProfiles(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	legacy := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Existing Linux", "engine": "fingerprint", "seed": 1000})}, human).Data.Profile
	created := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Native Canvas", "engine": "native-fingerprint", "seed": 2000})}, human).Data.Profile
	if created == nil || created.Engine != "native-fingerprint" || created.Seed != 2000 {
		t.Fatal("explicit Canvas engine choice was not preserved")
	}
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"defaultEngine": "native-fingerprint"})}, human)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: created.ID}, human); err == nil {
		t.Fatal("unavailable native engine unexpectedly started")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.DefaultEngine != "native-fingerprint" {
		t.Fatal("engine preference did not persist")
	}
	seen := map[string]domain.Profile{}
	for _, profile := range state.Profiles {
		seen[profile.ID] = profile
	}
	if seen[legacy.ID].Engine != "fingerprint" || seen[legacy.ID].Seed != 1000 {
		t.Fatal("existing Linux profile was silently migrated")
	}
	if seen[created.ID].Engine != "native-fingerprint" || seen[created.ID].Seed != 2000 {
		t.Fatal("native profile identity changed across restart")
	}
}

func TestSavedNativeCanvasPinRefusesWrongHostThroughWorkspace(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("cross-host regression fixture runs on the available Intel Mac")
	}
	const source = "4ff4b64971c8097631a4f17d2f7fb050e8ede62b1b3c0f1ef0a1fffcac11bbb7"
	const patch = "33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306"
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	dataDir := t.TempDir()
	runtime := browser.New(dataDir)
	w, err := workspace.New(dataDir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Wrong host pin", "engine": "native-fingerprint", "seed": 1000})}, human).Data.Profile
	if profile == nil {
		t.Fatal("profile was not created")
	}
	manifest := []byte("[]")
	inputsFile, err := os.ReadFile(filepath.Join("..", "..", "engine", "inputs.macos-arm64.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inputs map[string]any
	if err := json.Unmarshal(inputsFile, &inputs); err != nil {
		t.Fatal(err)
	}
	gnArgs, err := os.ReadFile(filepath.Join("..", "..", "engine", "args.macos-arm64.gn"))
	if err != nil {
		t.Fatal(err)
	}
	recipe, err := json.Marshal(map[string]any{
		"schemaVersion": 2, "platform": "darwin-arm64", "version": "150.0.7871.186",
		"sourceSha256": source, "canvasPatchSha256": patch, "gnArgsSha256": digest(gnArgs),
		"inputsSha256": digest(inputsFile), "inputs": inputs,
		"configuration":         map[string]string{"gnArgs": string(gnArgs)},
		"declaredRecipePatches": []map[string]string{{"sha256": patch}},
	})
	if err != nil {
		t.Fatal(err)
	}
	identity := []byte(fmt.Sprintf(`{"schemaVersion":2,"engine":"aperture-native-canvas","version":"150.0.7871.186","platform":"darwin-arm64","executable":"Chromium.app/Contents/MacOS/Chromium","bundle":"Chromium.app","bundleManifestSha256":"%s","sourceSha256":"%s","canvasPatchSha256":"%s","recipeSha256":"%s"}`, digest(manifest), source, patch, digest(recipe)))
	buildID := digest(identity)
	buildDir := filepath.Join(dataDir, "engines", "native-canvas", "builds", buildID)
	if err := os.MkdirAll(buildDir, 0700); err != nil {
		t.Fatal(err)
	}
	receipt, err := json.Marshal(map[string]any{
		"schemaVersion": 2, "engine": "aperture-native-canvas", "version": "150.0.7871.186", "platform": "darwin-arm64",
		"executable": "Chromium.app/Contents/MacOS/Chromium", "bundle": "Chromium.app", "bundleManifestSha256": digest(manifest),
		"sourceSha256": source, "canvasPatchSha256": patch, "recipeSha256": digest(recipe), "buildId": buildID,
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"bundle-manifest.json": manifest, "build-recipe.json": recipe, "build-receipt.json": receipt} {
		if err := os.WriteFile(filepath.Join(buildDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pinPath := filepath.Join(dataDir, "profiles", profile.ID, ".aperture-native-build")
	pin := []byte(buildID + "\n")
	if err := os.WriteFile(pinPath, pin, 0600); err != nil {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	availability := state.ProfileEngines[profile.ID]
	if availability.Available || !strings.Contains(availability.Reason, "darwin-arm64") {
		t.Fatalf("public state hid the wrong-host pin: %+v", availability)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	var unavailable *workspace.Error
	if !errors.As(err, &unavailable) || unavailable.Code != "engine_unavailable" {
		t.Fatalf("wrong-host pin selected another engine: %v", err)
	}
	if actual, err := os.ReadFile(pinPath); err != nil || string(actual) != string(pin) {
		t.Fatalf("failed start changed the profile pin: %q, %v", actual, err)
	}
}
