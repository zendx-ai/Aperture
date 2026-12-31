package persona

import (
	"fmt"
	"slices"
	"strings"

	"aperture/internal/domain"
)

var validNoiseSurfaces = []string{"canvas-text", "canvas2d", "webgl", "audio"}

// Lint evaluates a persona document and policy against the target engine,
// engine major version, host OS, and proxy verification status.
func Lint(doc *PersonaDocument, policy domain.PersonaPolicy, engine domain.EngineKind, engineMajor int, hostOS string, proxyVerifiedStatic bool) []domain.PersonaLintFinding {
	var findings []domain.PersonaLintFinding
	add := func(code, severity, field, msg string) {
		findings = append(findings, domain.PersonaLintFinding{
			Code:     code,
			Severity: severity,
			Field:    field,
			Message:  msg,
		})
	}

	if !policy.Class.Valid() {
		add("INVALID_PERSONA_CLASS", "error", "persona.class", fmt.Sprintf("Unsupported persona class %q.", policy.Class))
	}
	if !policy.Noise.Valid() {
		add("UNSUPPORTED_NOISE_SCOPE", "error", "persona.noise", fmt.Sprintf("Unsupported noise scope %q.", policy.Noise))
	}
	for _, surf := range policy.NoiseSurfaces {
		if !slices.Contains(validNoiseSurfaces, surf) {
			add("UNSUPPORTED_NOISE_SCOPE", "error", "persona.noiseSurfaces", fmt.Sprintf("Unknown noise surface %q.", surf))
		}
	}
	if !policy.GPU.Valid() {
		add("INVALID_GPU_POLICY", "error", "persona.gpu", fmt.Sprintf("Unsupported GPU policy %q.", policy.GPU))
	}

	if desc, ok := domain.LookupEngine(engine); ok {
		if policy.Class.Valid() && !slices.Contains(desc.PersonaClasses, policy.Class) {
			add("CLASS_ENGINE_UNSUPPORTED", "error", "persona.class", fmt.Sprintf("Engine %q does not support persona class %q.", engine, policy.Class))
		}
		if policy.Noise.Valid() && !slices.Contains(desc.NoiseScopes, policy.Noise) {
			add("UNSUPPORTED_NOISE_SCOPE", "error", "persona.noise", fmt.Sprintf("Engine %q does not support noise scope %q.", engine, policy.Noise))
		}
		if policy.GPU.Valid() && !slices.Contains(desc.GPUPolicies, policy.GPU) {
			add("GPU_POLICY_UNSUPPORTED", "error", "persona.gpu", fmt.Sprintf("Engine %q does not support GPU policy %q.", engine, policy.GPU))
		}
	}

	if policy.GPU == domain.GPUBridge {
		if strings.TrimSpace(policy.BridgeURL) == "" {
			add("GPU_BRIDGE_USES_WORKSPACE", "info", "persona.bridgeUrl", "No profile-level bridgeUrl is set; launch will use workspace Settings.GPUBridge and fail closed if unset.")
		} else if err := domain.ValidateGPUBridgeURL(policy.BridgeURL); err != nil {
			add("GPU_BRIDGE_URL_INVALID", "error", "persona.bridgeUrl", err.Error())
		}
	}

	if policy.Noise == domain.NoiseSite {
		add("SITE_NOISE_ACCOUNT_WARNING", "warn", "persona.noise", "Per-site (eTLD+1) noise mutates Canvas/WebGL hashes across sites like Brave Shields; use profile scope for logged-in accounts and reserve site scope for logged-out research.")
	}
	if policy.Class == domain.PersonaCrossOS {
		add("CROSS_OS_GLYPH_WARNING", "warn", "persona.class", "Cross-OS personas remain experimental because CoreText, DirectWrite, and FreeType rasterize glyphs differently even with metric-compatible fonts.")
	}
	if policy.Class == domain.PersonaMobileEmulated {
		add("MOBILE_EMULATED_WARNING", "warn", "persona.class", "Emulated mobile personas on desktop keep desktop GPU, touch/coalescing, and sensor limits observable. Use android-device for real mobile fidelity.")
	}
	if policy.GPU == domain.GPUPersonaString {
		add("PERSONA_GPU_STRING_WARNING", "warn", "persona.gpu", "Persona GPU strings can diverge from actual host shader math, precision, and fill-rate timing.")
	}
	if !proxyVerifiedStatic {
		add("WEBRTC_UNVERIFIED_EXIT", "warn", "webrtc", "Without a verified static proxy exit IP, WebRTC IP fabrication is disabled and disable_non_proxied_udp is enforced instead.")
	}

	if doc == nil {
		return findings
	}
	if doc.Browser.Major != 0 && engineMajor > 0 && doc.Browser.Major != engineMajor {
		add("MAJOR_MISMATCH", "error", "browser.major", fmt.Sprintf("Persona claims Chromium major %d, which does not match engine major %d (breaks TLS JA4 and feature coherence).", doc.Browser.Major, engineMajor))
	}
	if doc.Widevine && engine == domain.EngineChromiumPersona {
		add("WIDEVINE_UNSUPPORTED", "error", "widevine", "Open/unbundled Chromium builds cannot claim Widevine DRM support.")
	}
	if policy.Class == domain.PersonaHostSameClass && hostOS != "" && doc.Platform != hostOS {
		add("CLASS_PLATFORM_CONFLICT", "error", "platform", fmt.Sprintf("host-same-class requires persona platform %q to match host OS %q.", doc.Platform, hostOS))
	}
	if doc.Platform == "android" && policy.Class != domain.PersonaMobileEmulated && engine != domain.EngineAndroidDevice {
		add("MOBILE_ON_DESKTOP_QUALIFIED", "error", "platform", "Android personas are only permitted with mobile-emulated (experimental) or real android-device engines.")
	}
	if policy.GPU == domain.GPUPersonaString && policy.Class != domain.PersonaCrossOS && hostOS != "" && doc.Platform != hostOS {
		add("GPU_CROSS_VENDOR_BLOCKED", "error", "persona.gpu", "Cross-platform GPU string overrides require experimental cross-os persona class.")
	}
	return findings
}

func HasBlockingErrors(findings []domain.PersonaLintFinding) bool {
	for _, f := range findings {
		if f.Severity == "error" {
			return true
		}
	}
	return false
}
