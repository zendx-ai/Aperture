package browser

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/persona"
)

func syntheticBinaryHeader(platform string) []byte {
	buf := make([]byte, 128)
	switch platform {
	case "darwin-amd64", "darwin-arm64":
		binary.LittleEndian.PutUint32(buf[:4], 0xfeedfacf)
		cpu := uint32(0x01000007)
		if platform == "darwin-arm64" {
			cpu = 0x0100000c
		}
		binary.LittleEndian.PutUint32(buf[4:8], cpu)
	case "linux-amd64":
		copy(buf, "\x7fELF")
		buf[4], buf[5] = 2, 1
		binary.LittleEndian.PutUint16(buf[18:20], 62)
	case "windows-amd64":
		copy(buf, "MZ")
		binary.LittleEndian.PutUint32(buf[0x3c:0x40], 64)
		copy(buf[64:], "PE\x00\x00")
		binary.LittleEndian.PutUint16(buf[68:70], 0x8664)
	}
	return buf
}

func buildSyntheticPersonaExport(t *testing.T, platform, version string, omit ...string) (string, string) {
	return buildSyntheticPersonaExportWithExec(t, platform, version, syntheticBinaryHeader(platform), omit...)
}

func buildSyntheticPersonaExportWithExec(t *testing.T, platform, version string, execBytes []byte, omit ...string) (string, string) {
	t.Helper()
	layout, ok := bundleLayoutsFor(version)[platform]
	if !ok {
		t.Fatalf("unknown platform %s", platform)
	}
	dir := t.TempDir()
	bundle := filepath.Join(dir, layout.bundle)
	relExec := strings.TrimPrefix(layout.executable, layout.bundle+"/")
	files := map[string][]byte{relExec: execBytes}
	for _, required := range layout.required {
		files[required] = []byte("fixture required file")
	}
	for _, binaryPath := range layout.binaries {
		files[binaryPath] = syntheticBinaryHeader(platform)
	}
	for _, name := range omit {
		delete(files, name)
	}
	entries := make([]bundleEntry, 0, len(files)+len(layout.links))
	for name, data := range files {
		path := filepath.Join(bundle, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0644)
		if name == relExec || slices.Contains(layout.binaries, name) {
			mode = 0755
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, bundleEntry{
			Path:   name,
			Type:   "file",
			Size:   int64(len(data)),
			Mode:   uint32(mode),
			SHA256: sha256Hex(data),
		})
	}
	for _, link := range layout.links {
		if slices.Contains(omit, link) {
			continue
		}
		path := filepath.Join(bundle, filepath.FromSlash(link))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		target := "Versions/" + version + "/Chromium Framework"
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, bundleEntry{Path: link, Type: "symlink", Target: target})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	manifestBytes, _ := json.Marshal(entries)
	recipeBytes := []byte(`{"schemaVersion":3,"platform":"` + platform + `","version":"` + version + `"}`)
	licBytes := []byte(`{"licenses":["BSD-3-Clause"]}`)
	if err := os.WriteFile(filepath.Join(dir, "bundle-manifest.json"), manifestBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build-recipe.json"), recipeBytes, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "license-manifest.json"), licBytes, 0600); err != nil {
		t.Fatal(err)
	}
	srcDigest := strings.Repeat("a", 64)
	patchDigest := strings.Repeat("b", 64)
	manifestDigest := sha256Hex(manifestBytes)
	recipeDigest := sha256Hex(recipeBytes)
	licDigest := sha256Hex(licBytes)
	ident := personaChromiumIdentity{
		SchemaVersion:         3,
		Engine:                personaChromiumEngineName,
		Version:               version,
		Platform:              platform,
		Executable:            layout.executable,
		Bundle:                layout.bundle,
		BundleManifestSHA256:  manifestDigest,
		SourceSHA256:          srcDigest,
		PatchSeriesSHA256:     patchDigest,
		RecipeSHA256:          recipeDigest,
		LicenseManifestSHA256: licDigest,
	}
	identRaw, _ := json.Marshal(ident)
	buildID := sha256Hex(identRaw)
	receipt := personaChromiumReceipt{
		SchemaVersion:         3,
		Engine:                personaChromiumEngineName,
		Version:               version,
		Platform:              platform,
		Executable:            layout.executable,
		Bundle:                layout.bundle,
		BundleManifestSHA256:  manifestDigest,
		SourceSHA256:          srcDigest,
		PatchSeriesSHA256:     patchDigest,
		RecipeSHA256:          recipeDigest,
		LicenseManifestSHA256: licDigest,
		BuildID:               buildID,
		PatchManifest: []PersonaPatchAdmission{
			{Name: "001-aperture-canvas-text-invariant.patch", Action: "included", License: "BSD-3-Clause", SHA256: patchDigest, Reason: "draw-time canvas invariant"},
			{Name: "130-humanized-input.patch", Action: "excluded", License: "BSD-3-Clause", Reason: "avoid double humanization"},
		},
	}
	receiptBytes, _ := json.MarshalIndent(receipt, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "build-receipt.json"), receiptBytes, 0600); err != nil {
		t.Fatal(err)
	}
	return dir, buildID
}

func TestPersonaChromiumSetupPinAndTamperRejection(t *testing.T) {
	host, err := engineHostPlatform()
	if err != nil {
		t.Skip("unsupported host platform")
	}
	exportDir, buildID := buildSyntheticPersonaExport(t, host, "150.0.7871.186")
	dataDir := t.TempDir()
	installed, err := SetupPersonaChromium(context.Background(), dataDir, exportDir)
	if err != nil {
		t.Fatalf("SetupPersonaChromium failed: %v", err)
	}
	if !strings.Contains(installed, buildID) {
		t.Fatalf("expected installed path to include buildID %s, got %s", buildID, installed)
	}
	profileDir := filepath.Join(dataDir, "profiles", "p1")
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		t.Fatal(err)
	}
	path, ver, pinnedID, err := preparePersonaChromiumProfileLaunch(context.Background(), dataDir, profileDir)
	if err != nil || path != installed || ver != "150.0.7871.186" || pinnedID != buildID {
		t.Fatalf("prepare failed: path=%q ver=%q id=%q err=%v", path, ver, pinnedID, err)
	}
	// Removing current.<platform> pointer must not break already-pinned profile.
	if err := os.Remove(filepath.Join(personaChromiumRoot(dataDir), "current."+host)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := preparePersonaChromiumProfileLaunch(context.Background(), dataDir, profileDir); err != nil {
		t.Fatalf("pinned profile should remain launchable after default pointer removal: %v", err)
	}
	// Tampering installed executable must fail verification.
	if err := os.WriteFile(installed, []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := preparePersonaChromiumProfileLaunch(context.Background(), dataDir, profileDir); err == nil {
		t.Fatal("tampered persona-chromium executable must fail verification")
	}

	// Missing required layout file must fail verification.
	missingReq := "icudtl.dat"
	if strings.HasPrefix(host, "darwin-") {
		missingReq = "Contents/Info.plist"
	}
	incompleteDir, _ := buildSyntheticPersonaExport(t, host, "150.0.7871.186", missingReq)
	if _, err := SetupPersonaChromium(context.Background(), t.TempDir(), incompleteDir); err == nil {
		t.Fatalf("persona-chromium export missing %s must be rejected", missingReq)
	}

	// Wrong-architecture executable header must fail verification.
	wrongArch := "linux-amd64"
	if host == "linux-amd64" {
		wrongArch = "darwin-amd64"
	}
	wrongArchDir, _ := buildSyntheticPersonaExportWithExec(t, host, "150.0.7871.186", syntheticBinaryHeader(wrongArch))
	if _, err := SetupPersonaChromium(context.Background(), t.TempDir(), wrongArchDir); err == nil {
		t.Fatal("persona-chromium export with mismatched binary architecture must be rejected")
	}

	// Wrong platform export must be rejected.
	wrongPlatform := "linux-amd64"
	if host == "linux-amd64" {
		wrongPlatform = "darwin-amd64"
	}
	wrongDir, _ := buildSyntheticPersonaExport(t, wrongPlatform, "150.0.7871.186")
	if _, err := SetupPersonaChromium(context.Background(), t.TempDir(), wrongDir); err == nil {
		t.Fatal("wrong-platform persona-chromium export must be rejected")
	}
}

func TestPersonaChromiumCompileAndLintGate(t *testing.T) {
	dataDir := t.TempDir()
	store := persona.NewStore(dataDir)
	preset, _ := persona.LookupPreset("macos-x64-chrome")
	preset.Digest = ""
	saved, err := store.Save(preset)
	if err != nil {
		t.Fatal(err)
	}
	in := domain.RuntimeLaunch{
		Profile: domain.Profile{
			Engine:   domain.EngineChromiumPersona,
			Seed:     777,
			Timezone: "UTC",
			Persona: &domain.PersonaPolicy{
				Class: domain.PersonaCrossOS,
				Noise: domain.NoiseProfile,
				GPU:   domain.GPUHost,
				Ref:   &domain.PersonaRef{ID: saved.ID, Revision: saved.Revision, Digest: saved.Digest},
			},
		},
	}
	// Without verified static exit IP -> no --webrtc-ip flag.
	args, digest, err := compilePersonaChromiumArgs(dataDir, in, "150.0.7871.186")
	if err != nil || digest != saved.Digest {
		t.Fatalf("compile failed: digest=%q err=%v", digest, err)
	}
	if strings.Contains(strings.Join(args, " "), "--webrtc-ip=") {
		t.Fatal("must not emit --webrtc-ip without verified exit IP")
	}
	// With verified static exit IP -> emits --webrtc-ip.
	in.VerifiedProxyExitIP = "203.0.113.55"
	argsExit, _, err := compilePersonaChromiumArgs(dataDir, in, "150.0.7871.186")
	if err != nil || !strings.Contains(strings.Join(argsExit, " "), "--webrtc-ip=203.0.113.55") {
		t.Fatalf("expected --webrtc-ip flag with verified exit, got args=%v err=%v", argsExit, err)
	}
	// Major version mismatch must fail closed.
	if _, _, err := compilePersonaChromiumArgs(dataDir, in, "159.0.0.0"); err == nil {
		t.Fatal("major version mismatch must be blocked by persona lint")
	}
}
