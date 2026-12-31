package persona

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestNoGoRodImportInPersonaPackage(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range f.Imports {
			if strings.Contains(imp.Path.Value, "go-rod") {
				t.Fatalf("internal/persona must not import go-rod (%s imports %s)", entry.Name(), imp.Path.Value)
			}
		}
	}
}

func TestPersonaStoreRoundTripAndPathSafety(t *testing.T) {
	store := NewStore(t.TempDir())
	preset, ok := LookupPreset("windows-11-intel-uhd")
	if !ok {
		t.Fatal("missing windows-11-intel-uhd preset")
	}
	preset.Digest = ""
	saved, err := store.Save(preset)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(saved.Digest) != 64 {
		t.Fatalf("expected sha256 digest, got %q", saved.Digest)
	}
	loaded, err := store.Load(saved.ID, saved.Revision)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Digest != saved.Digest || loaded.WebGL.Renderer != saved.WebGL.Renderer {
		t.Fatalf("round-trip mismatch: %+v vs %+v", loaded, saved)
	}
	info, err := os.Stat(filepath.Join(store.Root(), saved.ID, "1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 file perm, got %o", info.Mode().Perm())
	}
	if _, err := store.Load("../escape", 1); err == nil {
		t.Fatal("expected path traversal rejection")
	}
	if err := store.Delete("../escape"); err == nil {
		t.Fatal("expected delete traversal rejection")
	}
	summaries, err := store.ListSummaries(map[string]int{saved.ID: 3})
	if err != nil || len(summaries) != 1 || summaries[0].UsedByProfiles != 3 {
		t.Fatalf("unexpected summaries: %+v err=%v", summaries, err)
	}
	if err := store.Delete(saved.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestPersonaPresetsAndLintRules(t *testing.T) {
	presets := Presets()
	if len(presets) != 6 {
		t.Fatalf("expected 6 presets, got %d", len(presets))
	}
	for _, p := range presets {
		class := domain.PersonaCrossOS
		if p.Platform == "android" {
			class = domain.PersonaMobileEmulated
		}
		if p.Platform == "darwin" {
			class = domain.PersonaHostSameClass
		}
		policy := domain.PersonaPolicy{Class: class, Noise: domain.NoiseProfile, GPU: domain.GPUHost}
		findings := Lint(&p, policy, domain.EngineChromiumPersona, 150, "darwin", true)
		if HasBlockingErrors(findings) {
			t.Fatalf("preset %s failed lint unexpectedly: %+v", p.ID, findings)
		}
	}

	win, _ := LookupPreset("windows-11-intel-uhd")
	// Major mismatch must error.
	f := Lint(&win, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseProfile, GPU: domain.GPUHost}, domain.EngineChromiumPersona, 159, "darwin", true)
	assertFinding(t, f, "MAJOR_MISMATCH", "error")

	// Widevine must error on persona-chromium.
	winWV := win
	winWV.Widevine = true
	f = Lint(&winWV, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseProfile, GPU: domain.GPUHost}, domain.EngineChromiumPersona, 150, "darwin", true)
	assertFinding(t, f, "WIDEVINE_UNSUPPORTED", "error")

	// host-same-class on wrong OS must error.
	f = Lint(&win, domain.PersonaPolicy{Class: domain.PersonaHostSameClass, Noise: domain.NoiseProfile, GPU: domain.GPUHost}, domain.EngineChromiumPersona, 150, "darwin", true)
	assertFinding(t, f, "CLASS_PLATFORM_CONFLICT", "error")

	// site noise warns about Brave signature; unverified exit warns about WebRTC.
	f = Lint(&win, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseSite, GPU: domain.GPUHost}, domain.EngineChromiumPersona, 150, "darwin", false)
	assertFinding(t, f, "SITE_NOISE_ACCOUNT_WARNING", "warn")
	assertFinding(t, f, "WEBRTC_UNVERIFIED_EXIT", "warn")

	// bridge with empty URL defers to workspace Settings.GPUBridge (info), while invalid/insecure URLs error.
	f = Lint(&win, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseProfile, GPU: domain.GPUBridge}, domain.EngineChromiumPersona, 150, "darwin", true)
	assertFinding(t, f, "GPU_BRIDGE_USES_WORKSPACE", "info")
	f = Lint(&win, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseProfile, GPU: domain.GPUBridge, BridgeURL: "ws://bridge.example/render"}, domain.EngineChromiumPersona, 150, "darwin", true)
	assertFinding(t, f, "GPU_BRIDGE_URL_INVALID", "error")
	f = Lint(&win, domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseProfile, GPU: domain.GPUBridge, BridgeURL: "ws://127.0.0.1:9000/render"}, domain.EngineChromiumPersona, 150, "darwin", true)
	if HasBlockingErrors(f) {
		t.Fatalf("local ws:// GPU bridge must pass lint, got %+v", f)
	}

	// mobile-emulated emits warning on android preset.
	mob, _ := LookupPreset("android-pixel-emulated")
	f = Lint(&mob, domain.PersonaPolicy{Class: domain.PersonaMobileEmulated, Noise: domain.NoiseProfile, GPU: domain.GPUHost}, domain.EngineChromiumPersona, 150, "darwin", true)
	assertFinding(t, f, "MOBILE_EMULATED_WARNING", "warn")
}

func TestCompileChromiumDeterminismAndWebRTCGuard(t *testing.T) {
	doc, _ := LookupPreset("macos-x64-chrome")
	profile := domain.Profile{Seed: 4242, Timezone: "America/New_York", Locale: "en-US"}
	policy := domain.PersonaPolicy{Class: domain.PersonaHostSameClass, Noise: domain.NoiseProfile, GPU: domain.GPUHost}

	spec1, err := CompileChromium(&doc, policy, profile, "")
	if err != nil {
		t.Fatal(err)
	}
	spec2, err := CompileChromium(&doc, policy, profile, "")
	if err != nil {
		t.Fatal(err)
	}
	if spec1.LaunchDigest != spec2.LaunchDigest {
		t.Fatal("CompileChromium must be deterministic")
	}
	if spec1.WebRTCMode != "disable-non-proxied-udp" {
		t.Fatalf("expected disable-non-proxied-udp without verified exit, got %s", spec1.WebRTCMode)
	}
	joined := strings.Join(spec1.Args, " ")
	if strings.Contains(joined, "--webrtc-ip=") {
		t.Fatal("must not fabricate --webrtc-ip without verified exit IP")
	}
	if !strings.Contains(joined, "--disable-gpu-fingerprint") {
		t.Fatal("host GPU policy must set --disable-gpu-fingerprint")
	}

	// Verify gzip+base64 --fingerprint-profile decodes cleanly.
	var encoded string
	for _, a := range spec1.Args {
		if strings.HasPrefix(a, "--fingerprint-profile=") {
			encoded = strings.TrimPrefix(a, "--fingerprint-profile=")
		}
	}
	gzBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("gzip open: %v", err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	var decoded PersonaDocument
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.ID != doc.ID {
		t.Fatalf("decoded profile mismatch: err=%v id=%q", err, decoded.ID)
	}

	// With verified static exit IP, emit --webrtc-ip.
	specExit, err := CompileChromium(&doc, policy, profile, "203.0.113.7")
	if err != nil {
		t.Fatal(err)
	}
	if specExit.WebRTCMode != "verified-exit" || !strings.Contains(strings.Join(specExit.Args, " "), "--webrtc-ip=203.0.113.7") {
		t.Fatalf("expected verified-exit --webrtc-ip flag, got %+v", specExit)
	}
}

func assertFinding(t *testing.T, findings []domain.PersonaLintFinding, code, severity string) {
	t.Helper()
	for _, f := range findings {
		if f.Code == code && f.Severity == severity {
			return
		}
	}
	t.Fatalf("expected finding %s (%s) in %+v", code, severity, findings)
}
