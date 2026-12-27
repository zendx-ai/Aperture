package browser

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

func canvasV2ExportFixture(t *testing.T, platform string, omit ...string) (string, nativeCanvasReceipt) {
	t.Helper()
	return canvasV2RecipeFixture(t, platform, "", omit...)
}

func canvasV2RecipeFixture(t *testing.T, platform, gnSuffix string, omit ...string) (string, nativeCanvasReceipt) {
	t.Helper()
	layout := nativeCanvasPlatforms[platform]
	root := t.TempDir()
	bundle := filepath.Join(root, layout.bundle)
	relative := strings.TrimPrefix(layout.executable, layout.bundle+"/")
	launcher := make([]byte, 128)
	switch platform {
	case "darwin-amd64", "darwin-arm64":
		binary.LittleEndian.PutUint32(launcher[:4], 0xfeedfacf)
		cpu := uint32(0x01000007)
		if platform == "darwin-arm64" {
			cpu = 0x0100000c
		}
		binary.LittleEndian.PutUint32(launcher[4:8], cpu)
	case "linux-amd64":
		copy(launcher, "\x7fELF")
		launcher[4], launcher[5] = 2, 1
		binary.LittleEndian.PutUint16(launcher[18:20], 62)
	case "windows-amd64":
		copy(launcher, "MZ")
		binary.LittleEndian.PutUint32(launcher[0x3c:0x40], 64)
		copy(launcher[64:], "PE\x00\x00")
		binary.LittleEndian.PutUint16(launcher[68:70], 0x8664)
	}
	files := map[string][]byte{relative: launcher, "resources/test.txt": []byte("fixture resource")}
	for _, required := range layout.required {
		files[required] = []byte("fixture required file")
	}
	if platform == "darwin-amd64" || platform == "darwin-arm64" {
		files["Contents/Info.plist"] = []byte("<plist><dict><key>CFBundleShortVersionString</key><string>" + nativeCanvasVersion + "</string></dict></plist>")
	}
	for _, binaryPath := range layout.binaries {
		files[binaryPath] = launcher
	}
	for _, name := range omit {
		delete(files, name)
	}
	entries := make([]nativeCanvasEntry, 0, len(files))
	for name, data := range files {
		path := filepath.Join(bundle, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0644)
		if name == relative || slices.Contains(layout.binaries, name) {
			mode = 0755
		}
		if name == relative && slices.Contains(omit, "!launcher-executable") {
			mode = 0644
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
		// The manifest specifies exact modes, independent of the caller's umask.
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, nativeCanvasEntry{Path: name, Type: "file", Size: int64(len(data)), Mode: uint32(mode), SHA256: sha256Hex(data)})
	}
	for _, link := range layout.links {
		if slices.Contains(omit, link) {
			continue
		}
		path := filepath.Join(bundle, filepath.FromSlash(link))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		target := "Versions/150.0.7871.186/Chromium Framework"
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, nativeCanvasEntry{Path: link, Type: "symlink", Target: target})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	manifest, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bundle-manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{"platform": platform, "version": nativeCanvasVersion,
		"source": map[string]string{"sha256": nativeCanvasSource}, "canvasPatch": map[string]string{"sha256": nativeCanvasPatch}}
	gnArgs := "target_cpu"
	inputsFileSHA := sha256Hex([]byte("pending platform recipe"))
	if platform == "darwin-amd64" || platform == "darwin-arm64" {
		flavor := "macos-x64"
		if platform == "darwin-arm64" {
			flavor = "macos-arm64"
		}
		inputBytes, err := os.ReadFile(filepath.Join("..", "..", "engine", "inputs."+flavor+".json"))
		if err != nil || json.Unmarshal(inputBytes, &inputs) != nil {
			t.Fatalf("read reviewed inputs: %v", err)
		}
		inputsFileSHA = sha256Hex(inputBytes)
		argsBytes, err := os.ReadFile(filepath.Join("..", "..", "engine", "args."+flavor+".gn"))
		if err != nil {
			t.Fatal(err)
		}
		gnArgs = string(argsBytes) + gnSuffix
	}
	recipe := map[string]any{
		"schemaVersion": 2, "platform": platform, "version": nativeCanvasVersion,
		"sourceSha256": nativeCanvasSource, "canvasPatchSha256": nativeCanvasPatch,
		"gnArgsSha256": sha256Hex([]byte(gnArgs)), "inputsSha256": inputsFileSHA,
		"configuration": map[string]string{"gnArgs": gnArgs}, "inputs": inputs,
		"declaredRecipePatches": []map[string]string{{"sha256": nativeCanvasPatch}},
	}
	recipeData, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build-recipe.json"), recipeData, 0600); err != nil {
		t.Fatal(err)
	}
	receipt := nativeCanvasReceipt{SchemaVersion: 2, Engine: "aperture-native-canvas", Version: nativeCanvasVersion,
		Platform: platform, Bundle: layout.bundle, Executable: layout.executable,
		BundleManifestSHA256: sha256Hex(manifest), SourceSHA256: nativeCanvasSource,
		CanvasPatchSHA256: nativeCanvasPatch, RecipeSHA256: sha256Hex(recipeData)}
	identity := nativeCanvasIdentity{receipt.SchemaVersion, receipt.Engine, receipt.Version, receipt.Platform, receipt.Executable, receipt.Bundle, receipt.BundleManifestSHA256, receipt.SourceSHA256, receipt.CanvasPatchSHA256, receipt.RecipeSHA256}
	encoded, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	receipt.BuildID = sha256Hex(encoded)
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build-receipt.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return root, receipt
}

func TestNativeCanvasV2PlatformReceiptsAndHostPin(t *testing.T) {
	for _, platform := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "windows-amd64"} {
		t.Run(platform, func(t *testing.T) {
			export, receipt := canvasV2ExportFixture(t, platform)
			if platform == "linux-amd64" || platform == "windows-amd64" {
				if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "no reviewed build recipe") {
					t.Fatalf("unreviewed platform recipe became installable: %v", err)
				}
				return
			}
			verified, err := verifyNativeCanvas(context.Background(), export)
			if err != nil || verified.BuildID != receipt.BuildID {
				t.Fatalf("platform artifact verification failed: %+v, %v", verified, err)
			}
			dataDir := t.TempDir()
			if platform != runtime.GOOS+"-"+runtime.GOARCH {
				if _, err := SetupNativeCanvas(context.Background(), dataDir, export); err == nil || !strings.Contains(err.Error(), "targets "+platform) {
					t.Fatalf("wrong-host install must fail explicitly: %v", err)
				}
				return
			}
			path, err := SetupNativeCanvas(context.Background(), dataDir, export)
			if err != nil || !strings.HasSuffix(path, filepath.FromSlash(receipt.Executable)) {
				t.Fatalf("matching-host install failed: %s, %v", path, err)
			}
			pointer, err := os.ReadFile(filepath.Join(canvasEngineRoot(dataDir), "current."+platform))
			if err != nil || strings.TrimSpace(string(pointer)) != receipt.BuildID {
				t.Fatalf("v2 platform default is wrong: %q, %v", pointer, err)
			}
			profileDir := filepath.Join(dataDir, "profiles", "saved")
			if err := os.MkdirAll(profileDir, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := prepareNativeCanvasProfileLaunch(context.Background(), dataDir, profileDir); err != nil {
				t.Fatal(err)
			}
			pin, err := os.ReadFile(filepath.Join(profileDir, ".aperture-native-build"))
			if err != nil || strings.TrimSpace(string(pin)) != receipt.BuildID {
				t.Fatalf("profile pin changed format: %q, %v", pin, err)
			}
		})
	}
}

func TestNativeCanvasV2RejectsChangedRecipeAndWrongHostSavedPin(t *testing.T) {
	host := runtime.GOOS + "-" + runtime.GOARCH
	if host != "darwin-amd64" {
		t.Skip("this fixture uses the available Intel macOS host")
	}
	export, receipt := canvasV2ExportFixture(t, host)
	dataDir := t.TempDir()
	if _, err := SetupNativeCanvas(context.Background(), dataDir, export); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(export, "build-recipe.json"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupNativeCanvas(context.Background(), dataDir, export); err == nil {
		t.Fatal("installer accepted a modified build recipe")
	}
	pointer, err := os.ReadFile(filepath.Join(canvasEngineRoot(dataDir), "current."+host))
	if err != nil || strings.TrimSpace(string(pointer)) != receipt.BuildID {
		t.Fatal("failed install changed the platform default")
	}
	armExport, armReceipt := canvasV2ExportFixture(t, "darwin-arm64")
	armBuild := filepath.Join(canvasEngineRoot(dataDir), "builds", armReceipt.BuildID)
	if err := os.MkdirAll(armBuild, 0700); err != nil {
		t.Fatal(err)
	}
	if err := copyNativeCanvas(context.Background(), armExport, armBuild, armReceipt); err != nil {
		t.Fatal(err)
	}
	profileDir := filepath.Join(dataDir, "profiles", "wrong-host")
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, ".aperture-native-build"), []byte(armReceipt.BuildID+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(dataDir)
	defer r.Close()
	statuses, err := r.ProfileEngines(context.Background(), map[string]string{"wrong-host": profileDir})
	if err != nil || statuses["wrong-host"].Available || !strings.Contains(statuses["wrong-host"].Reason, "darwin-arm64") {
		t.Fatalf("wrong-host saved pin did not fail clearly: %+v, %v", statuses, err)
	}
}

func TestNativeCanvasV2RejectsConsistentlyOmittedRequiredFiles(t *testing.T) {
	for _, platform := range []string{"darwin-amd64", "darwin-arm64"} {
		t.Run(platform, func(t *testing.T) {
			required := nativeCanvasPlatforms[platform].required[0]
			export, _ := canvasV2ExportFixture(t, platform, required)
			if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "missing required") {
				t.Fatalf("self-consistent incomplete %s bundle was accepted: %v", platform, err)
			}
		})
	}
	export, _ := canvasV2ExportFixture(t, "darwin-arm64", nativeCanvasPlatforms["darwin-arm64"].links[0])
	if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "missing required") {
		t.Fatalf("self-consistent bundle missing a framework link was accepted: %v", err)
	}
	missingHelperPlist := "Contents/Frameworks/Chromium Framework.framework/Versions/" + nativeCanvasVersion + "/Helpers/Chromium Helper (Renderer).app/Contents/Info.plist"
	export, _ = canvasV2ExportFixture(t, "darwin-arm64", missingHelperPlist)
	if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "missing required") {
		t.Fatalf("self-consistent bundle missing a helper plist was accepted: %v", err)
	}
	export, _ = canvasV2ExportFixture(t, "darwin-arm64", "!launcher-executable")
	if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "not runnable") {
		t.Fatalf("non-executable launcher was accepted: %v", err)
	}
}

func TestNativeCanvasV2RejectsSelfConsistentUnreviewedInputs(t *testing.T) {
	export, receipt := canvasV2ExportFixture(t, "darwin-arm64")
	raw, err := os.ReadFile(filepath.Join(export, "build-recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var recipe map[string]any
	if err := json.Unmarshal(raw, &recipe); err != nil {
		t.Fatal(err)
	}
	inputs := recipe["inputs"].(map[string]any)
	assets := inputs["assets"].(map[string]any)
	targetStd := assets["rustTargetStd"].(map[string]any)
	targetStd["sha256"] = sha256Hex([]byte("different target standard library"))
	changed, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(export, "build-recipe.json"), changed, 0600); err != nil {
		t.Fatal(err)
	}
	receipt.RecipeSHA256 = sha256Hex(changed)
	identity := nativeCanvasIdentity{receipt.SchemaVersion, receipt.Engine, receipt.Version, receipt.Platform, receipt.Executable, receipt.Bundle, receipt.BundleManifestSHA256, receipt.SourceSHA256, receipt.CanvasPatchSHA256, receipt.RecipeSHA256}
	identityBytes, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	receipt.BuildID = sha256Hex(identityBytes)
	updated, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(export, "build-receipt.json"), updated, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyNativeCanvas(context.Background(), export); err == nil || !strings.Contains(err.Error(), "reviewed platform inputs") {
		t.Fatalf("self-consistent but unreviewed toolchain became installable: %v", err)
	}
}

func TestNativeCanvasReleaseRecipeKeepsSavedBuildsPinned(t *testing.T) {
	suffix, err := os.ReadFile("../../engine/release.macos-x64.gn")
	if err != nil {
		t.Fatal(err)
	}
	const platform = "darwin-amd64"
	override := "\n" + string(suffix)
	old, before := canvasV2ExportFixture(t, platform)
	release, after := canvasV2RecipeFixture(t, platform, override)
	if _, err := verifyNativeCanvas(t.Context(), release); err != nil {
		t.Fatalf("Intel release recipe was rejected: %v", err)
	}
	if before.BuildID == after.BuildID {
		t.Fatal("different recipes share a build ID")
	}
	for _, tc := range []struct{ platform, suffix string }{{"darwin-arm64", override}, {platform, override + "# local edit\n"}} {
		other, _ := canvasV2RecipeFixture(t, tc.platform, tc.suffix)
		if _, err := verifyNativeCanvas(t.Context(), other); err == nil || !strings.Contains(err.Error(), "reviewed platform inputs") {
			t.Fatalf("accepted unrelated recipe on %s: %v", tc.platform, err)
		}
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		return
	}
	data := t.TempDir()
	pin := func(profile string) string {
		t.Helper()
		dir := filepath.Join(data, "profiles", profile)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareNativeCanvasProfileLaunch(t.Context(), data, dir); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, ".aperture-native-build"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}
	if _, err := SetupNativeCanvas(t.Context(), data, old); err != nil {
		t.Fatal(err)
	}
	if pin("first") != before.BuildID {
		t.Fatal("initial pin mismatch")
	}
	if _, err := SetupNativeCanvas(t.Context(), data, release); err != nil {
		t.Fatal(err)
	}
	if pin("first") != before.BuildID || pin("second") != after.BuildID {
		t.Fatal("release installation changed an existing identity or lost the new default")
	}
}

func TestNativeCanvasReviewedRecipePinsMatchFiles(t *testing.T) {
	for platform, flavor := range map[string]string{"darwin-amd64": "macos-x64", "darwin-arm64": "macos-arm64"} {
		t.Run(platform, func(t *testing.T) {
			pins := nativeCanvasReviewedRecipes[platform]
			inputs, err := os.ReadFile(filepath.Join("..", "..", "engine", "inputs."+flavor+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var normalized map[string]any
			if err := json.Unmarshal(inputs, &normalized); err != nil {
				t.Fatal(err)
			}
			canonical, err := json.Marshal(normalized)
			if err != nil {
				t.Fatal(err)
			}
			gnArgs, err := os.ReadFile(filepath.Join("..", "..", "engine", "args."+flavor+".gn"))
			if err != nil {
				t.Fatal(err)
			}
			expected := []string{sha256Hex(gnArgs)}
			if platform == "darwin-amd64" {
				suffix, err := os.ReadFile("../../engine/release.macos-x64.gn")
				if err != nil {
					t.Fatal(err)
				}
				expected = append(expected, sha256Hex(append(append(gnArgs, '\n'), suffix...)))
			}
			if sha256Hex(inputs) != pins.inputsFile || sha256Hex(canonical) != pins.inputsCanonical || !slices.Equal(expected, pins.gnArgs) {
				t.Fatalf("reviewed %s recipe drifted; update receipt reader and review inputs together", platform)
			}
		})
	}
}

func TestNativeCanvasV2ConcurrentInstallKeepsOneVerifiedDefault(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("the fixture's reviewed Intel v2 recipe runs on this host")
	}
	export, receipt := canvasV2ExportFixture(t, "darwin-amd64")
	dataDir := t.TempDir()
	var group sync.WaitGroup
	errors := make(chan error, 4)
	for range 4 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := SetupNativeCanvas(context.Background(), dataDir, export)
			errors <- err
		}()
	}
	group.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent installation failed: %v", err)
		}
	}
	current, err := os.ReadFile(filepath.Join(canvasEngineRoot(dataDir), "current.darwin-amd64"))
	if err != nil || strings.TrimSpace(string(current)) != receipt.BuildID {
		t.Fatalf("concurrent install changed the selected identity: %q, %v", current, err)
	}
	build := filepath.Join(canvasEngineRoot(dataDir), "builds", receipt.BuildID)
	if _, err := verifyNativeCanvasBuild(context.Background(), build, receipt.BuildID); err != nil {
		t.Fatalf("concurrent install published an incomplete build: %v", err)
	}
}

func TestNativeCanvasV2IdentityMatchesExporterVector(t *testing.T) {
	raw, err := os.ReadFile("../../engine/tools/testdata/identity-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Receipt nativeCanvasReceipt `json:"receipt"`
		Encoded string              `json:"encoded"`
		BuildID string              `json:"buildId"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	r := vector.Receipt
	encoded, err := json.Marshal(nativeCanvasIdentity{r.SchemaVersion, r.Engine, r.Version, r.Platform, r.Executable, r.Bundle, r.BundleManifestSHA256, r.SourceSHA256, r.CanvasPatchSHA256, r.RecipeSHA256})
	if err != nil || string(encoded) != vector.Encoded || sha256Hex(encoded) != vector.BuildID {
		t.Fatalf("exporter build identity differs: %s %v", encoded, err)
	}
}
