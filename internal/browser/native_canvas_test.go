package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestNativeCanvasDoesNotFallBackToOrdinaryChrome(t *testing.T) {
	root := t.TempDir()
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := r.Launch(ctx, sessionLaunch(root, "missing-native-canvas", domain.Profile{Engine: "native-fingerprint", Seed: 1000, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: "about:blank"}))
	var failure *Error
	if !errors.As(err, &failure) || failure.Code != "ENGINE_UNAVAILABLE" {
		t.Fatalf("missing privacy engine must fail explicitly, never launch another browser: %v", err)
	}
}

func canvasExportFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	bundle := filepath.Join(root, "Chromium.app")
	files := map[string]struct {
		data string
		mode os.FileMode
	}{
		"Contents/MacOS/Chromium":    {"fixture launcher; never executed", 0755},
		"Contents/Frameworks/Engine": {"fixture framework code", 0644},
	}
	var entries []nativeCanvasEntry
	for relative, file := range files {
		path := filepath.Join(bundle, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(file.data), file.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, file.mode); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, nativeCanvasEntry{Path: relative, Type: "file", Size: int64(len(file.data)), Mode: uint32(file.mode), SHA256: sha256Hex([]byte(file.data))})
	}
	if err := os.Symlink("Frameworks/Engine", filepath.Join(bundle, "Contents", "Engine")); err != nil {
		t.Fatal(err)
	}
	entries = append(entries, nativeCanvasEntry{Path: "Contents/Engine", Type: "symlink", Target: "Frameworks/Engine"})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	manifest, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bundle-manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	receipt := nativeCanvasReceipt{SchemaVersion: 1, Engine: "aperture-native-canvas", Version: nativeCanvasVersion, Platform: "darwin-amd64", Executable: "Chromium.app/Contents/MacOS/Chromium", Bundle: "Chromium.app", BundleManifestSHA256: sha256Hex(manifest), SourceSHA256: nativeCanvasSource, CanvasPatchSHA256: nativeCanvasPatch}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build-receipt.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestNativeCanvasInstallChecksFrameworkAndPreservesCurrentBuild(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("native Canvas installer targets Intel macOS")
	}
	export := canvasExportFixture(t)
	data := t.TempDir()
	ctx := context.Background()
	executable, err := SetupNativeCanvas(ctx, data, export)
	if err != nil {
		t.Fatal(err)
	}
	if !withinBundle(data, executable) {
		t.Fatal("installation escaped the requested private directory")
	}
	before, err := os.ReadFile(filepath.Join(data, "engines", "native-canvas", "current"))
	if err != nil {
		t.Fatal(err)
	}
	// On macOS the launcher is a stub. Corrupting the framework must be detected.
	if err := os.WriteFile(filepath.Join(export, "Chromium.app", "Contents", "Frameworks", "Engine"), []byte("altered framework code"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupNativeCanvas(ctx, data, export); err == nil {
		t.Fatal("installer accepted a changed framework")
	}
	after, err := os.ReadFile(filepath.Join(data, "engines", "native-canvas", "current"))
	if err != nil || string(before) != string(after) {
		t.Fatal("failed install changed the current engine")
	}
	installedFramework := filepath.Join(filepath.Dir(filepath.Dir(executable)), "Frameworks", "Engine")
	contents, err := os.ReadFile(installedFramework)
	if err != nil || string(contents) != "fixture framework code" {
		t.Fatal("failed install changed installed engine bytes")
	}
}

func TestNativeCanvasInstallRejectsEscapingLinkAndExtraCode(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("native Canvas installer targets Intel macOS")
	}
	for _, change := range []string{"escaping-link", "extra-file"} {
		t.Run(change, func(t *testing.T) {
			export := canvasExportFixture(t)
			if change == "escaping-link" {
				link := filepath.Join(export, "Chromium.app", "Contents", "Engine")
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../../build-receipt.json", link); err != nil {
					t.Fatal(err)
				}
				// A self-consistent manifest must not authorize a link outside the app.
				manifestPath := filepath.Join(export, "bundle-manifest.json")
				data, err := os.ReadFile(manifestPath)
				if err != nil {
					t.Fatal(err)
				}
				var entries []nativeCanvasEntry
				if err := json.Unmarshal(data, &entries); err != nil {
					t.Fatal(err)
				}
				for index := range entries {
					if entries[index].Type == "symlink" {
						entries[index].Target = "../../build-receipt.json"
					}
				}
				data, err = json.Marshal(entries)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(manifestPath, data, 0600); err != nil {
					t.Fatal(err)
				}
				receiptPath := filepath.Join(export, "build-receipt.json")
				raw, err := os.ReadFile(receiptPath)
				if err != nil {
					t.Fatal(err)
				}
				var receipt nativeCanvasReceipt
				if err := json.Unmarshal(raw, &receipt); err != nil {
					t.Fatal(err)
				}
				receipt.BundleManifestSHA256 = sha256Hex(data)
				raw, err = json.Marshal(receipt)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(receiptPath, raw, 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(export, "Chromium.app", "extra.dylib"), []byte("unexpected code"), 0600); err != nil {
				t.Fatal(err)
			}
			data := t.TempDir()
			if _, err := SetupNativeCanvas(context.Background(), data, export); err == nil {
				t.Fatal("installer accepted an invalid bundle")
			}
			if _, err := os.Stat(filepath.Join(data, "engines", "native-canvas", "current")); !os.IsNotExist(err) {
				t.Fatal("invalid bundle became the current engine")
			}
		})
	}
}

func TestNativeCanvasInstallRejectsMetadataSymlinks(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("native Canvas installer targets Intel macOS")
	}
	for _, name := range []string{"build-receipt.json", "bundle-manifest.json"} {
		t.Run(name, func(t *testing.T) {
			export := canvasExportFixture(t)
			path := filepath.Join(export, name)
			if err := os.Rename(path, path+".actual"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(name+".actual", path); err != nil {
				t.Fatal(err)
			}
			if _, err := SetupNativeCanvas(context.Background(), t.TempDir(), export); err == nil {
				t.Fatal("installer accepted metadata tied to an export symlink")
			}
		})
	}
}

func TestNativeCanvasRejectsDifferentValidReceiptUnderPinnedDigest(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		t.Skip("native Canvas installer targets Intel macOS")
	}
	export := canvasExportFixture(t)
	dataDir := t.TempDir()
	executable, err := SetupNativeCanvas(context.Background(), dataDir, export)
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(executable))))
	manifestPath := filepath.Join(installed, "bundle-manifest.json")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	// Whitespace changes a valid manifest's digest without changing its files.
	manifest = append(manifest, '\n')
	if err := os.WriteFile(manifestPath, manifest, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(installed, "build-receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var receipt nativeCanvasReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt.BundleManifestSHA256 = sha256Hex(manifest)
	raw, err = json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installed, "build-receipt.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := New(dataDir)
	defer r.Close()
	engines, err := r.Engines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, engine := range engines {
		if engine.ID == "native-fingerprint" && engine.Available {
			t.Fatal("a different valid receipt was accepted under the old digest")
		}
	}
}
