package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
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
		"Contents/Info.plist":        {"<plist><dict><key>CFBundleShortVersionString</key><string>" + nativeCanvasVersion + "</string></dict></plist>", 0644},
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

func TestVerifiedCanvasReopenChecksPriorVersionWithoutStartingAProbe(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS bundle version check")
	}
	platform, err := nativeCanvasHostPlatform()
	if err != nil {
		t.Fatal(err)
	}
	t.Run(platform, func(t *testing.T) {
		export, _ := canvasV2ExportFixture(t, platform)
		checkVerifiedCanvasReopen(t, export)
	})
	if platform == "darwin-amd64" {
		t.Run("legacy", func(t *testing.T) { checkVerifiedCanvasReopen(t, canvasExportFixture(t)) })
	}
}

func checkVerifiedCanvasReopen(t *testing.T, export string) {
	t.Helper()
	data, dir := t.TempDir(), t.TempDir()
	r := New(data)
	defer r.Close()
	path, err := SetupNativeCanvas(t.Context(), data, export)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := r.canvasPolicy(t.Context(), dir)
	if err != nil || policy.Executable != path {
		t.Fatalf("initial selection failed: %v", err)
	}
	policy.LastVersion = "Chrome/" + nativeCanvasVersion
	if err := privateJSON(enginePolicyPath(dir), policy); err != nil {
		t.Fatal(err)
	}
	// The test executable has no version command. A matching immutable pin,
	// bundle version and prior successful launch are sufficient for a reopen.
	if _, err = r.canvasPolicy(t.Context(), dir); err != nil {
		t.Fatalf("same build attempted an extra process: %v", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "Last Version"), []byte("151.0.0.0"), 0600); err != nil {
		t.Fatal(err)
	}
	var coded *Error
	if _, err = r.canvasPolicy(t.Context(), dir); !errors.As(err, &coded) || coded.Code != "ENGINE_DOWNGRADE_BLOCKED" {
		t.Fatalf("newer profile failed to block downgrade: %v", err)
	}
	if err = os.Remove(filepath.Join(dir, "Last Version")); err != nil {
		t.Fatal(err)
	}
	policy.Executable = filepath.Join(dir, "not-the-pinned-executable")
	if err = privateJSON(enginePolicyPath(dir), policy); err != nil {
		t.Fatal(err)
	}
	if _, err = r.canvasPolicy(t.Context(), dir); !errors.As(err, &coded) || coded.Code != "ENGINE_VERSION_UNAVAILABLE" {
		t.Fatalf("moved executable inherited previous probe: %v", err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err = r.canvasPolicy(t.Context(), dir); !errors.As(err, &coded) || coded.Code != "ENGINE_UNAVAILABLE" {
		t.Fatalf("changed build passed verification: %v", err)
	}
}

func TestBrowserProbeErrorsRemainPrivateAndSpecific(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	path := filepath.Join(t.TempDir(), "private-tool")
	if err := checkBrowserDowngrade(t.Context(), path, "150.0.0.0"); err == nil || err.Error() != domain.VersionProbeStart {
		t.Fatalf("missing executable: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := probeBrowserDowngrade(t.Context(), path, "150.0.0.0", 100*time.Millisecond); err == nil || err.Error() != domain.VersionProbeTimeout {
		t.Fatalf("timeout: %v", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkBrowserDowngrade(cancelled, path, "150.0.0.0"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"invalid", "echo private-output", "unrecognized"},
		{"exit", "echo private-output >&2; exit 7", "exited"},
	} {
		p := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+tc.body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		err := checkBrowserDowngrade(t.Context(), p, "150.0.0.0")
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-output") || strings.Contains(err.Error(), p) {
			t.Errorf("wrong safe probe error for %s: %v", tc.name, err)
		}
	}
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
