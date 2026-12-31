package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aperture/internal/domain"
)

const fixtureEngineVersion = "150.0.7871.186"

func hostPersonaExport(t *testing.T) (export, buildID, host string) {
	t.Helper()
	host, err := engineHostPlatform()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bundleLayoutsFor("")[host]; !ok {
		t.Skipf("no engine layout for %s", host)
	}
	export, buildID = buildSyntheticPersonaExport(t, host, fixtureEngineVersion)
	return export, buildID, host
}

// resealPersonaExport makes a changed manifest self-consistent, so a rejection
// proves the check itself and not a stale digest.
func resealPersonaExport(t *testing.T, root string, manifest []byte) string {
	t.Helper()
	path := filepath.Join(root, "build-receipt.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var receipt personaChromiumReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt.BundleManifestSHA256 = sha256Hex(manifest)
	identity, err := json.Marshal(personaChromiumIdentity{
		SchemaVersion: receipt.SchemaVersion, Engine: receipt.Engine, Version: receipt.Version, Platform: receipt.Platform,
		Executable: receipt.Executable, Bundle: receipt.Bundle, BundleManifestSHA256: receipt.BundleManifestSHA256,
		SourceSHA256: receipt.SourceSHA256, PatchSeriesSHA256: receipt.PatchSeriesSHA256,
		RecipeSHA256: receipt.RecipeSHA256, LicenseManifestSHA256: receipt.LicenseManifestSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	receipt.BuildID = sha256Hex(identity)
	if raw, err = json.Marshal(receipt); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{path: raw, filepath.Join(root, "bundle-manifest.json"): manifest} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return receipt.BuildID
}

func TestEngineBundleInstallRejectsUnsafeExports(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, export, bundle string){
		"unrecorded file": func(t *testing.T, _, bundle string) {
			if err := os.WriteFile(filepath.Join(bundle, "extra.dylib"), []byte("unexpected code"), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"escaping link": func(t *testing.T, export, bundle string) {
			if err := os.Symlink("../build-receipt.json", filepath.Join(bundle, "outside")); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(export, "bundle-manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			var entries []bundleEntry
			if err := json.Unmarshal(data, &entries); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, bundleEntry{Path: "outside", Type: "symlink", Target: "../build-receipt.json"})
			if data, err = json.Marshal(entries); err != nil {
				t.Fatal(err)
			}
			resealPersonaExport(t, export, data)
		},
		"linked receipt": func(t *testing.T, export, _ string) { replaceWithLink(t, filepath.Join(export, "build-receipt.json")) },
		"linked manifest": func(t *testing.T, export, _ string) {
			replaceWithLink(t, filepath.Join(export, "bundle-manifest.json"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			export, _, host := hostPersonaExport(t)
			change(t, export, filepath.Join(export, bundleLayoutsFor(fixtureEngineVersion)[host].bundle))
			data := t.TempDir()
			if _, err := SetupPersonaChromium(t.Context(), data, export); err == nil {
				t.Fatal("the installer accepted an unsafe export")
			}
			if _, err := os.Stat(filepath.Join(personaChromiumRoot(data), "current."+host)); !os.IsNotExist(err) {
				t.Fatal("an unsafe export became the current engine")
			}
		})
	}
}

func replaceWithLink(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+".actual"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(path)+".actual", path); err != nil {
		t.Fatal(err)
	}
}

func TestEngineBundleFailedInstallKeepsCurrentBuild(t *testing.T) {
	export, buildID, host := hostPersonaExport(t)
	data := t.TempDir()
	installed, err := SetupPersonaChromium(t.Context(), data, export)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	layout := bundleLayoutsFor(fixtureEngineVersion)[host]
	if err := os.WriteFile(filepath.Join(export, layout.bundle, layout.binaries[0]), append(syntheticBinaryHeader(host), 1), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupPersonaChromium(t.Context(), data, export); err == nil {
		t.Fatal("the installer accepted changed engine code")
	}
	current, err := os.ReadFile(filepath.Join(personaChromiumRoot(data), "current."+host))
	if err != nil || strings.TrimSpace(string(current)) != buildID {
		t.Fatalf("a failed install changed the current engine: %q, %v", current, err)
	}
	if after, err := os.ReadFile(installed); err != nil || string(after) != string(before) {
		t.Fatalf("a failed install changed installed bytes: %v", err)
	}
}

func TestEngineBundleRequiresEveryPlatformFile(t *testing.T) {
	for platform, layout := range bundleLayoutsFor(fixtureEngineVersion) {
		t.Run(platform, func(t *testing.T) {
			for _, missing := range append(append([]string{""}, layout.required...), layout.links...) {
				var omit []string
				if missing != "" {
					omit = []string{missing}
				}
				export, _ := buildSyntheticPersonaExport(t, platform, fixtureEngineVersion, omit...)
				_, err := verifyPinnedBundle(t.Context(), personaChromiumSpec(), export)
				if accepted := err == nil; accepted != (missing == "") {
					t.Errorf("missing %q: %v", missing, err)
				}
			}
		})
	}
}

func TestEngineBundleConcurrentInstallKeepsOneVerifiedDefault(t *testing.T) {
	export, buildID, host := hostPersonaExport(t)
	data := t.TempDir()
	errs := make([]error, 4)
	var group sync.WaitGroup
	for i := range errs {
		group.Go(func() { _, errs[i] = SetupPersonaChromium(t.Context(), data, export) })
	}
	group.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent installation failed: %v", err)
		}
	}
	root := personaChromiumRoot(data)
	if current, err := os.ReadFile(filepath.Join(root, "current."+host)); err != nil || strings.TrimSpace(string(current)) != buildID {
		t.Fatalf("concurrent install changed the selected build: %q, %v", current, err)
	}
	if _, err := verifyPinnedBundleBuild(t.Context(), personaChromiumSpec(), filepath.Join(root, "builds", buildID), buildID); err != nil {
		t.Fatalf("concurrent install published an incomplete build: %v", err)
	}
}

func TestEngineBundleRejectsAnotherBuildUnderItsPinnedDigest(t *testing.T) {
	export, buildID, _ := hostPersonaExport(t)
	data := t.TempDir()
	if _, err := SetupPersonaChromium(t.Context(), data, export); err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(personaChromiumRoot(data), "builds", buildID)
	manifest, err := os.ReadFile(filepath.Join(build, "bundle-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Whitespace changes a valid manifest's digest without changing its files.
	resealPersonaExport(t, build, append(manifest, '\n'))
	if _, _, _, err := inspectPersonaChromiumPath(t.Context(), data); err == nil {
		t.Fatal("a different valid receipt was accepted under the old digest")
	}
}

func TestProfileEngineAvailabilityHonorsBuildPins(t *testing.T) {
	export, buildID, host := hostPersonaExport(t)
	data := t.TempDir()
	if _, err := SetupPersonaChromium(t.Context(), data, export); err != nil {
		t.Fatal(err)
	}
	profiles := map[string]domain.ProfileEngineRef{}
	for _, id := range []string{"saved", "new"} {
		dir := filepath.Join(data, "profiles", id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		profiles[id] = domain.ProfileEngineRef{Engine: domain.EngineChromiumPersona, Dir: dir}
	}
	current := filepath.Join(personaChromiumRoot(data), "current."+host)
	pin := filepath.Join(profiles["saved"].Dir, ".aperture-persona-build")
	missing := strings.Repeat("0", 64)
	r := New(data)
	t.Cleanup(func() { _ = r.Close() })
	for _, tc := range []struct {
		name, current, pin string
		saved, fresh       bool
	}{
		{"healthy", buildID, buildID, true, true},
		{"damaged default keeps a pinned profile usable", missing, buildID, true, false},
		{"healthy default never hides a broken pin", buildID, missing, false, true},
	} {
		for path, value := range map[string]string{current: tc.current, pin: tc.pin} {
			if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		statuses, err := r.ProfileEngines(t.Context(), profiles)
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[string]bool{"saved": tc.saved, "new": tc.fresh} {
			status := statuses[id]
			if status.Available != want || want != (status.Version != nil) || want == (status.Reason != "") {
				t.Errorf("%s: %s = %+v, want available %v", tc.name, id, status, want)
			}
		}
		if got, err := os.ReadFile(pin); err != nil || strings.TrimSpace(string(got)) != tc.pin {
			t.Errorf("%s: inspection rewrote the saved pin", tc.name)
		}
		if _, err := os.Lstat(filepath.Join(profiles["new"].Dir, ".aperture-persona-build")); !os.IsNotExist(err) {
			t.Errorf("%s: inspection pinned a profile that never launched", tc.name)
		}
	}
}

func TestInterruptedFirstLaunchKeepsPersonaProfileUsable(t *testing.T) {
	export, buildID, _ := hostPersonaExport(t)
	data := t.TempDir()
	if _, err := SetupPersonaChromium(t.Context(), data, export); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "profiles", "p1")
	if err := os.MkdirAll(filepath.Join(dir, "Default"), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(data)
	t.Cleanup(func() { _ = r.Close() })
	// Browser state without proof of its engine still needs a person.
	if _, err := r.personaPolicy(t.Context(), dir); err == nil || ownerErrorCode(err) != "LEGACY_ENGINE_REVIEW_REQUIRED" {
		t.Fatalf("unidentified state = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".aperture-persona-build"), []byte(buildID+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if policy, err := r.personaPolicy(t.Context(), dir); err != nil || policy.BuildID != buildID {
		t.Fatalf("pinned profile = %+v, %v", policy, err)
	}
}
