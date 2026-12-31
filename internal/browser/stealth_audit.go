package browser

import (
	"fmt"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

type stealthBrand struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}

// liveIdentityProbe is the decoded result of the isolated-world identity
// probe in identity.go. It is kept separate from the public report so the
// audit classification can be tested without a browser.
type liveIdentityProbe struct {
	UA                      string         `json:"ua"`
	Platform                string         `json:"platform"`
	Lang                    string         `json:"lang"`
	Langs                   []string       `json:"langs"`
	Webdriver               bool           `json:"webdriver"`
	TZ                      string         `json:"tz"`
	SW                      int            `json:"sw"`
	SH                      int            `json:"sh"`
	AW                      int            `json:"aw"`
	AH                      int            `json:"ah"`
	IW                      int            `json:"iw"`
	IH                      int            `json:"ih"`
	DPR                     float64        `json:"dpr"`
	HC                      int            `json:"hc"`
	DM                      float64        `json:"dm"`
	Vendor                  string         `json:"vendor"`
	Renderer                string         `json:"renderer"`
	Origin                  string         `json:"origin"`
	Plugins                 int            `json:"plugins"`
	MimeTypes               int            `json:"mimeTypes"`
	PDFViewerEnabled        bool           `json:"pdfViewerEnabled"`
	Chrome                  bool           `json:"chrome"`
	Secure                  bool           `json:"secure"`
	MediaDevices            bool           `json:"mediaDevices"`
	PointerFine             bool           `json:"pointerFine"`
	TouchPoints             int            `json:"touchPoints"`
	OuterW                  int            `json:"outerW"`
	OuterH                  int            `json:"outerH"`
	ColorDepth              int            `json:"colorDepth"`
	CanvasStable            bool           `json:"canvasStable"`
	BlankCanvas             string         `json:"blankCanvas,omitempty"`  // "uniform" | "perturbed" | ""
	WorkerCanvas            string         `json:"workerCanvas,omitempty"` // "match" | "mismatch" | "unavailable" | ""
	WebGL2                  bool           `json:"webgl2"`
	Notification            string         `json:"notification"`
	PermissionNotifications string         `json:"permissionNotifications"`
	PermissionGeolocation   string         `json:"permissionGeolocation"`
	UADPresent              bool           `json:"uadPresent"`
	UADPlatform             string         `json:"uadPlatform"`
	UADMobile               bool           `json:"uadMobile"`
	UADBrands               []stealthBrand `json:"uadBrands"`
}

func userAgentMajor(ua string) int {
	for _, marker := range []string{"HeadlessChrome/", "Chrome/", "Chromium/"} {
		index := strings.Index(ua, marker)
		if index < 0 {
			continue
		}
		rest := ua[index+len(marker):]
		if end := strings.IndexAny(rest, "."); end > 0 {
			if major, err := strconv.Atoi(rest[:end]); err == nil {
				return major
			}
		}
	}
	return 0
}

func expectedUADPlatform(platform string) string {
	lower := strings.ToLower(platform)
	switch {
	case strings.HasPrefix(platform, "Mac"):
		return "macOS"
	case strings.HasPrefix(platform, "Win"):
		return "Windows"
	case strings.Contains(lower, "android"):
		return "Android"
	case strings.Contains(lower, "linux"):
		return "Linux"
	case strings.HasPrefix(platform, "iPhone"), strings.HasPrefix(platform, "iPad"), strings.HasPrefix(platform, "iPod"):
		return "iOS"
	case strings.Contains(lower, "cros"):
		return "Chrome OS"
	}
	return ""
}

func softwareWebGL(renderer string) bool {
	lower := strings.ToLower(renderer)
	for _, marker := range []string{"swiftshader", "llvmpipe", "softpipe", "software", "basic render"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func notificationPermissionState(permission string) string {
	if permission == "default" {
		return "prompt"
	}
	return permission
}

func localeAgrees(reported, configured string) bool {
	normalize := func(value string) string {
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "_", "-"))
	}
	reported, configured = normalize(reported), normalize(configured)
	if reported == "" || configured == "" {
		return reported == configured
	}
	return reported == configured ||
		strings.HasPrefix(reported, configured+"-") ||
		strings.HasPrefix(configured, reported+"-")
}

func stealthCheckCounts(checks []domain.StealthCheck) (passed, warnings, failed, informational int) {
	for _, check := range checks {
		switch check.Status {
		case domain.StealthPass:
			passed++
		case domain.StealthWarn:
			warnings++
		case domain.StealthFail:
			failed++
		case domain.StealthInfo:
			informational++
		}
	}
	return
}

func stealthAuditSummary(passed, warnings, failed, informational int) string {
	parts := make([]string, 0, 4)
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if warnings == 1 {
		parts = append(parts, "1 warning")
	} else if warnings > 1 {
		parts = append(parts, fmt.Sprintf("%d warnings", warnings))
	}
	if passed > 0 {
		parts = append(parts, fmt.Sprintf("%d passed", passed))
	}
	if informational == 1 {
		parts = append(parts, "1 informational")
	} else if informational > 1 {
		parts = append(parts, fmt.Sprintf("%d informational", informational))
	}
	if len(parts) == 0 {
		return "No local checks ran"
	}
	return strings.Join(parts, " · ")
}

// buildStealthAudit classifies the latest isolated-world probe. Every check is
// a local observation or a policy note; none is a third-party detection score.
func buildStealthAudit(in domain.RuntimeLaunch, live liveIdentityProbe, coverage domain.IdentityCoverage) *domain.StealthAudit {
	return buildStealthAuditWithInterception(in, live, coverage, false)
}

func buildStealthAuditWithInterception(in domain.RuntimeLaunch, live liveIdentityProbe, coverage domain.IdentityCoverage, interceptionActive bool) *domain.StealthAudit {
	checks := make([]domain.StealthCheck, 0, 24)
	add := func(id, label string, status domain.StealthCheckStatus, observed, detail string) {
		checks = append(checks, domain.StealthCheck{
			ID: id, Label: label, Status: status, Observed: observed, Detail: detail,
		})
	}
	if interceptionActive {
		add("request_interception_active", "Request interception", domain.StealthWarn, "CDP Fetch interception active",
			"Per-request interception adds IPC latency observable by timing scripts; prefer native image blocking when placeholders or overrides are unnecessary.")
	} else {
		add("request_interception_active", "Request interception", domain.StealthPass, "no CDP Fetch interception",
			"Network requests flow without CDP request-pause hooks.")
	}

	if live.Webdriver {
		add("webdriver", "WebDriver flag", domain.StealthFail, "navigator.webdriver = true",
			"The automation flag is exposed to page scripts. Check the launch flags and display mode.")
	} else {
		add("webdriver", "WebDriver flag", domain.StealthPass, "navigator.webdriver = false",
			"The launch policy cleared the flag in this browser process.")
	}

	headlessToken := strings.Contains(strings.ToLower(live.UA), "headless")
	headlessBrand := false
	for _, brand := range live.UADBrands {
		if strings.Contains(strings.ToLower(brand.Brand), "headless") {
			headlessBrand = true
		}
	}
	if headlessToken || headlessBrand {
		add("ua_headless", "User-Agent headless token", domain.StealthFail, "Headless token present",
			"Pages can read the headless product token from the User-Agent or client hints.")
	} else {
		add("ua_headless", "User-Agent headless token", domain.StealthPass, "No Headless token",
			"Neither the live User-Agent nor the client-hint brands contain a headless token.")
	}

	uaMajor := userAgentMajor(live.UA)
	switch {
	case !live.Secure && !live.UADPresent:
		add("client_hints", "User-Agent and client hints", domain.StealthInfo, "Not applicable to this insecure context",
			"navigator.userAgentData is restricted to secure contexts.")
	case !live.UADPresent:
		add("client_hints", "User-Agent and client hints", domain.StealthWarn, "Client hints unavailable",
			"This secure context did not expose navigator.userAgentData; confirm the engine policy.")
	default:
		brandSummary := make([]string, 0, len(live.UADBrands))
		majorMatches := uaMajor == 0
		for _, brand := range live.UADBrands {
			brandSummary = append(brandSummary, brand.Brand+" "+brand.Version)
			if uaMajor > 0 && brand.Version == strconv.Itoa(uaMajor) {
				majorMatches = true
			}
		}
		platformExpected := expectedUADPlatform(live.Platform)
		platformMismatch := platformExpected != "" && live.UADPlatform != "" && platformExpected != live.UADPlatform
		desktopPlatform := platformExpected == "macOS" || platformExpected == "Windows" || platformExpected == "Linux"
		mobileMismatch := live.UADMobile && desktopPlatform
		observed := strings.Join(brandSummary, ", ")
		if live.UADPlatform != "" {
			observed += " · " + live.UADPlatform
		}
		if live.UADMobile {
			observed += " · mobile"
		}
		if len(live.UADBrands) == 0 || !majorMatches || platformMismatch || mobileMismatch {
			add("client_hints", "User-Agent and client hints", domain.StealthFail, observed,
				"Live client hints do not agree with the User-Agent major version, desktop/mobile form factor or navigator.platform.")
		} else {
			add("client_hints", "User-Agent and client hints", domain.StealthPass, observed,
				"Live client-hint brands, form factor and platform agree with the User-Agent and navigator.platform.")
		}
	}

	if live.Chrome {
		add("chrome_object", "Chromium runtime object", domain.StealthPass, "window.chrome present",
			"The renderer exposes the Chromium runtime object. Installed extensions can change its keys.")
	} else {
		add("chrome_object", "Chromium runtime object", domain.StealthWarn, "window.chrome absent",
			"Some stripped Chromium builds omit this object; pages can treat its absence as a signal.")
	}

	if live.Plugins > 0 && live.MimeTypes > 0 && live.PDFViewerEnabled {
		add("pdf_plugins", "PDF viewer plugins", domain.StealthPass,
			fmt.Sprintf("%d plugins · %d MIME types · PDF viewer enabled", live.Plugins, live.MimeTypes),
			"Built-in PDF viewer entries are exposed as in regular desktop Chrome.")
	} else {
		add("pdf_plugins", "PDF viewer plugins", domain.StealthWarn,
			fmt.Sprintf("%d plugins · %d MIME types · PDF viewer enabled: %t", live.Plugins, live.MimeTypes, live.PDFViewerEnabled),
			"Empty or partial plugin lists are a common headless or stripped-build signal.")
	}

	if live.Notification == "" || live.PermissionNotifications == "" {
		add("notification_permission", "Notification permission agreement", domain.StealthInfo, "Unavailable in this context",
			"The notification permission could not be compared here.")
	} else if notificationPermissionState(live.Notification) == live.PermissionNotifications {
		add("notification_permission", "Notification permission agreement", domain.StealthPass,
			live.Notification+" ↔ "+live.PermissionNotifications,
			"Notification.permission and Permissions.query report the same state.")
	} else {
		add("notification_permission", "Notification permission agreement", domain.StealthFail,
			live.Notification+" ↔ "+live.PermissionNotifications,
			"Pages can detect a disagreement between Notification.permission and the Permissions API.")
	}

	geoMode := resolveGeolocationMode(in.Proxy != nil, effectiveGeolocationPolicy(in))
	switch geoMode {
	case "deny":
		if live.PermissionGeolocation == "denied" {
			add("geolocation_permission", "Geolocation permission policy", domain.StealthPass, "denied",
				"The live Permissions API state matches the profile's default-deny geolocation policy.")
		} else {
			add("geolocation_permission", "Geolocation permission policy", domain.StealthFail,
				live.PermissionGeolocation+" reported · denied configured",
				"Pages can query the Permissions API and see a state that contradicts the configured geolocation policy.")
		}
	case "manual":
		if live.PermissionGeolocation == "granted" {
			add("geolocation_permission", "Geolocation permission policy", domain.StealthPass, "granted",
				"The live Permissions API state matches the profile's manual geolocation policy.")
		} else {
			add("geolocation_permission", "Geolocation permission policy", domain.StealthFail,
				live.PermissionGeolocation+" reported · granted configured",
				"The manual geolocation policy is not reflected in the live Permissions API state.")
		}
	default:
		add("geolocation_permission", "Geolocation permission policy", domain.StealthInfo,
			live.PermissionGeolocation+" · browser default",
			"No profile geolocation override is configured; the live permission state follows browser defaults.")
	}

	expectedHC := 0
	if live.HC <= 0 {
		add("hardware_concurrency", "Hardware concurrency", domain.StealthFail, "Unavailable",
			"navigator.hardwareConcurrency did not return a positive number.")
	} else if in.Profile.Engine.IsNative() && !domain.EngineOwnsField(in.Profile.Engine, domain.FieldHardwareConcurrency) && in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		expectedHC = sameClassHardwareConcurrency(in.Profile.Seed)
		if live.HC != expectedHC {
			add("hardware_concurrency", "Hardware concurrency", domain.StealthFail,
				fmt.Sprintf("%d reported · %d expected", live.HC, expectedHC),
				"The same-class override did not hold in this context.")
		} else {
			add("hardware_concurrency", "Hardware concurrency", domain.StealthPass,
				fmt.Sprintf("%d logical threads · seeded same-class bucket", live.HC),
				"The reported logical CPU count follows the host-bounded same-class bucket.")
		}
	} else {
		add("hardware_concurrency", "Hardware concurrency", domain.StealthPass,
			fmt.Sprintf("%d logical threads · host value", live.HC),
			"The host value is exposed directly; profiles without same-class coherence share it.")
	}

	if live.DM > 0 {
		add("device_memory", "Device memory", domain.StealthPass,
			fmt.Sprintf("%g GiB reported", live.DM),
			"navigator.deviceMemory follows the host browser; Aperture does not override it.")
	} else {
		add("device_memory", "Device memory", domain.StealthInfo, "Not exposed",
			"This Chromium build does not expose navigator.deviceMemory.")
	}

	mobilePersona := in.Profile.Engine == domain.EngineAndroidDevice || (in.Profile.Persona != nil && in.Profile.Persona.Class == domain.PersonaMobileEmulated)
	if mobilePersona {
		if live.TouchPoints > 0 {
			add("touch_points", "Touch points", domain.StealthPass, fmt.Sprintf("%d touch points reported", live.TouchPoints),
				"Mobile persona exposes multi-touch input matching its declared form factor.")
		} else {
			add("touch_points", "Touch points", domain.StealthFail, "0 touch points reported",
				"Mobile persona expects positive navigator.maxTouchPoints.")
		}
		if !live.PointerFine {
			add("pointer_media", "Pointer and hover media features", domain.StealthPass, "coarse/non-hover primary pointer",
				"matchMedia aligns with the declared mobile primary input.")
		} else {
			add("pointer_media", "Pointer and hover media features", domain.StealthWarn, "fine hover pointer reported",
				"Mobile persona expects coarse primary pointer without hover.")
		}
	} else {
		if live.TouchPoints == 0 {
			add("touch_points", "Touch points", domain.StealthPass, "0 touch points",
				"Desktop engines declare a non-touch pointer.")
		} else {
			add("touch_points", "Touch points", domain.StealthWarn, fmt.Sprintf("%d touch points reported", live.TouchPoints),
				"Confirm that touch input matches the hardware and form factor the profile claims.")
		}

		if live.PointerFine {
			add("pointer_media", "Pointer and hover media features", domain.StealthPass, "fine pointer with hover",
				"matchMedia reports a desktop mouse-like primary input.")
		} else {
			add("pointer_media", "Pointer and hover media features", domain.StealthWarn, "no fine hover pointer",
				"Headless or remote display environments can lose hover and pointer media features.")
		}
	}

	var screenIssues []string
	if live.SW <= 0 || live.SH <= 0 || live.AW <= 0 || live.AH <= 0 || live.DPR <= 0 {
		screenIssues = append(screenIssues, "display geometry unavailable")
	} else {
		if live.SW < live.AW || live.SH < live.AH {
			screenIssues = append(screenIssues, "screen size < available area")
		}
		if live.IW > live.AW || live.IH > live.AH {
			screenIssues = append(screenIssues, "viewport exceeds available area")
		}
	}
	screenObserved := fmt.Sprintf("%dx%d · avail %dx%d · viewport %dx%d @ %sx · %d-bit color",
		live.SW, live.SH, live.AW, live.AH, live.IW, live.IH, strconv.FormatFloat(live.DPR, 'f', -1, 64), live.ColorDepth)
	if len(screenIssues) > 0 {
		add("screen_geometry", "Screen and viewport geometry", domain.StealthFail, screenObserved,
			strings.Join(screenIssues, "; ")+".")
	} else {
		add("screen_geometry", "Screen and viewport geometry", domain.StealthPass, screenObserved,
			"Reported screen, available area and viewport geometry are internally consistent.")
	}

	switch {
	case live.OuterW <= 0 || live.OuterH <= 0:
		add("window_frame", "Window frame", domain.StealthWarn, "outer window dimensions unavailable",
			"Pages can read outerWidth and outerHeight; confirm the display mode exposes a frame.")
	case live.OuterW < live.IW || live.OuterH < live.IH:
		add("window_frame", "Window frame", domain.StealthFail,
			fmt.Sprintf("outer %dx%d · inner %dx%d", live.OuterW, live.OuterH, live.IW, live.IH),
			"The outer window is smaller than its viewport, which is a contradiction pages can observe.")
	case live.OuterW == live.IW && live.OuterH == live.IH:
		add("window_frame", "Window frame", domain.StealthWarn,
			fmt.Sprintf("outer %dx%d · inner %dx%d", live.OuterW, live.OuterH, live.IW, live.IH),
			"No frame delta is visible; frame-less displays can be treated as a headless signal.")
	default:
		add("window_frame", "Window frame", domain.StealthPass,
			fmt.Sprintf("outer %dx%d · inner %dx%d", live.OuterW, live.OuterH, live.IW, live.IH),
			"The window exposes a positive frame delta around the viewport.")
	}

	switch {
	case live.Renderer == "" && !live.WebGL2:
		add("webgl_renderer", "WebGL renderer", domain.StealthWarn, "WebGL unavailable",
			"Pages cannot read a WebGL renderer here; confirm this matches the engine qualification.")
	case in.Profile.Engine == "fingerprint":
		add("webgl_renderer", "WebGL renderer", domain.StealthInfo,
			live.Renderer,
			"The Linux worker uses its documented software WebGL preset; Xvfb and SwiftShader remain observable.")
	case live.Renderer == "":
		add("webgl_renderer", "WebGL renderer", domain.StealthWarn, "Renderer string unavailable",
			"WebGL exists but the debug renderer string is hidden.")
	case softwareWebGL(live.Renderer):
		add("webgl_renderer", "WebGL renderer", domain.StealthWarn, live.Renderer,
			"Software rendering is visible to pages and can link profiles that share this host.")
	default:
		add("webgl_renderer", "WebGL renderer", domain.StealthPass, live.Renderer,
			"WebGL follows the real host rendering class; shader timing and GPU computation are not fabricated.")
	}

	if live.CanvasStable {
		add("canvas_repeatability", "Canvas repeatability", domain.StealthPass, "identical draws return identical pixels",
			"Canvas variation is deterministic per profile seed where the engine supports it; fonts and other drawing stay host-authentic.")
	} else {
		add("canvas_repeatability", "Canvas repeatability", domain.StealthFail, "repeated readback differs",
			"Identical Canvas draws should be stable within one profile; non-determinism is observable and breaks page expectations.")
	}

	switch live.BlankCanvas {
	case "uniform":
		add("blank_canvas_invariance", "Blank/solid Canvas invariance", domain.StealthPass, "solid fill pixels exact",
			"Solid-fill regions are unperturbed, avoiding uniform-region noise detection.")
	case "perturbed":
		add("blank_canvas_invariance", "Blank/solid Canvas invariance", domain.StealthFail, "solid fill pixels altered",
			"Noise altered a uniform solid-fill canvas; detectors easily flag perturbed blank/solid regions.")
	default:
		add("blank_canvas_invariance", "Blank/solid Canvas invariance", domain.StealthInfo, "not probed",
			"Solid-fill canvas invariance was not sampled in this context.")
	}

	switch live.WorkerCanvas {
	case "match":
		add("worker_canvas_parity", "Main-thread vs worker Canvas parity", domain.StealthPass, "main and OffscreenCanvas worker match",
			"Canvas rendering matches across main thread and dedicated worker contexts.")
	case "mismatch":
		add("worker_canvas_parity", "Main-thread vs worker Canvas parity", domain.StealthFail, "main and worker Canvas differ",
			"Canvas output differs between main thread and OffscreenCanvas worker; detectors compare both realms.")
	default:
		add("worker_canvas_parity", "Main-thread vs worker Canvas parity", domain.StealthInfo, "unavailable in this context",
			"Worker OffscreenCanvas parity could not be sampled (CSP or OffscreenCanvas unsupported).")
	}

	noiseScope := domain.NoiseOff
	if in.Profile.Persona != nil && in.Profile.Persona.Noise.Valid() {
		noiseScope = in.Profile.Persona.Noise
	}
	if noiseScope == domain.NoiseSite {
		add("noise_scope_coherence", "Canvas noise scope", domain.StealthWarn, "site (per-eTLD+1)",
			"Per-site noise changes hashes across registrable domains like Brave Shields; prefer profile scope for logged-in accounts.")
	} else {
		add("noise_scope_coherence", "Canvas noise scope", domain.StealthInfo, string(noiseScope),
			"Noise scope follows the configured profile policy.")
	}

	if in.Profile.Persona != nil {
		switch in.Profile.Persona.GPU {
		case domain.GPUHost:
			add("persona_gpu_policy", "Persona GPU policy", domain.StealthPass, "host (native pixels match renderer)",
				"Reported GPU strings and limits match the real rendering hardware.")
		case domain.GPUPersonaString:
			add("persona_gpu_policy", "Persona GPU policy", domain.StealthWarn, "persona-string (experimental)",
				"Reported GPU label may diverge from actual host shader math, precision, and fill-rate timing.")
		case domain.GPUBridge:
			add("persona_gpu_policy", "Persona GPU policy", domain.StealthWarn, "bridge (self-hosted render host)",
				"WebGL/Canvas readbacks route through a remote GPU host (fallback=block); readback latency and unbridged WebGPU remain observable.")
		}
	}

	if in.Proxy != nil {
		if in.Profile.ExpectedProxyIP != "" {
			add("webrtc_exit_agreement", "WebRTC exit agreement", domain.StealthInfo,
				"fixed exit configured ("+in.Profile.ExpectedProxyIP+")",
				"Verify the live route check agrees; engines without verified static IP fabrication enforce disable_non_proxied_udp.")
		} else {
			add("webrtc_exit_agreement", "WebRTC exit agreement", domain.StealthInfo,
				"disable_non_proxied_udp (no static exit IP)",
				"Non-proxied UDP is blocked without fabricating server-reflexive candidates on unverified or rotating exits.")
		}
	} else {
		add("webrtc_exit_agreement", "WebRTC exit agreement", domain.StealthInfo, "direct connection",
			"No proxy is assigned; WebRTC follows browser defaults.")
	}

	switch {
	case !live.Secure:
		add("media_devices", "Media devices surface", domain.StealthInfo, "Not applicable to this insecure context",
			"navigator.mediaDevices is restricted to secure contexts.")
	case !live.MediaDevices:
		add("media_devices", "Media devices surface", domain.StealthWarn, "navigator.mediaDevices unavailable",
			"Secure contexts normally expose navigator.mediaDevices; check the engine policy and site permissions.")
	default:
		add("media_devices", "Media devices surface", domain.StealthPass, "navigator.mediaDevices present",
			"Device labels remain gated by browser permissions.")
	}

	if in.Profile.Locale != "" {
		if localeAgrees(live.Lang, in.Profile.Locale) {
			add("language", "Navigator language", domain.StealthPass, live.Lang,
				"navigator.language matches the configured profile locale.")
		} else {
			add("language", "Navigator language", domain.StealthFail,
				fmt.Sprintf("%s reported · %s configured", live.Lang, in.Profile.Locale),
				"navigator.language does not match the configured profile locale.")
		}
	}

	if in.Profile.Timezone != "" {
		reported, reportedErr := domain.CanonicalTimezone(live.TZ)
		expected, expectedErr := domain.CanonicalTimezone(in.Profile.Timezone)
		if reportedErr == nil && expectedErr == nil && reported == expected {
			add("timezone", "Time zone", domain.StealthPass, live.TZ,
				"Intl resolved time zone matches the configured profile time zone.")
		} else {
			add("timezone", "Time zone", domain.StealthFail,
				fmt.Sprintf("%s reported · %s configured", live.TZ, in.Profile.Timezone),
				"The live Intl resolved time zone does not match the configured profile time zone.")
		}
	}

	hostSurfaces := "audio graph output · installed fonts · GPU timing"
	if in.Profile.Engine == "fingerprint" {
		hostSurfaces = "Xvfb display · SwiftShader · audio graph output · installed fonts"
	}
	add("host_authentic", "Host-authentic surfaces", domain.StealthInfo, hostSurfaces,
		"These surfaces remain tied to the real host and can overlap across profiles; they are reported as limits, not hidden.")

	if len(in.ExtensionWARWarnings) > 0 {
		add("extension_war_probe", "Extension web-accessible resources", domain.StealthWarn,
			strings.Join(in.ExtensionWARWarnings, ", "),
			"Pinned extensions expose web_accessible_resources that websites may probe; review necessity for sensitive accounts.")
	}

	if coverage.Coverage != "" && len(coverage.Gaps) > 0 {
		add("context_coverage", "Identity context coverage", domain.StealthWarn,
			fmt.Sprintf("%s · %d gaps", coverage.Coverage, len(coverage.Gaps)),
			"At least one browsing context reported an identity coverage gap; review the coverage details.")
	}

	passed, warnings, failed, informational := stealthCheckCounts(checks)
	return &domain.StealthAudit{
		Summary: stealthAuditSummary(passed, warnings, failed, informational),
		Checks:  checks,
	}
}
