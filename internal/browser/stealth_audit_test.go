package browser

import (
	"strings"
	"testing"

	"aperture/internal/domain"
)

func passingLiveProbe() liveIdentityProbe {
	hc := sameClassHardwareConcurrency(4242)
	return liveIdentityProbe{
		UA:                      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36",
		Platform:                "MacIntel",
		Lang:                    "en-US",
		Langs:                   []string{"en-US"},
		TZ:                      "America/New_York",
		SW:                      1440,
		SH:                      900,
		AW:                      1440,
		AH:                      875,
		IW:                      1280,
		IH:                      720,
		DPR:                     2,
		HC:                      hc,
		DM:                      32,
		Vendor:                  "Google Inc. (AMD)",
		Renderer:                "ANGLE (AMD, ANGLE Metal Renderer: AMD Radeon RX 6800 XT, Unspecified Version)",
		Origin:                  "https://example.test/",
		Plugins:                 5,
		MimeTypes:               2,
		PDFViewerEnabled:        true,
		Chrome:                  true,
		Secure:                  true,
		MediaDevices:            true,
		PointerFine:             true,
		OuterW:                  1280,
		OuterH:                  807,
		ColorDepth:              24,
		CanvasStable:            true,
		WebGL2:                  true,
		Notification:            "default",
		PermissionNotifications: "prompt",
		PermissionGeolocation:   "prompt",
		UADPresent:              true,
		UADPlatform:             "macOS",
		UADBrands:               []stealthBrand{{Brand: "Google Chrome", Version: "159"}, {Brand: "Chromium", Version: "159"}},
	}
}

func passingStealthLaunch() domain.RuntimeLaunch {
	return domain.RuntimeLaunch{Profile: domain.Profile{
		Engine: "chromium", Locale: "en-US", Timezone: "America/New_York", Seed: 4242,
		HardwareMode: domain.HardwareSameClass,
	}}
}

func findStealthCheck(t *testing.T, audit *domain.StealthAudit, id string) domain.StealthCheck {
	t.Helper()
	for _, check := range audit.Checks {
		if check.ID == id {
			return check
		}
	}
	t.Fatalf("stealth audit missing check %q: %+v", id, audit.Checks)
	return domain.StealthCheck{}
}

func TestStealthAuditClassifiesBaselineAsPassing(t *testing.T) {
	audit := buildStealthAudit(passingStealthLaunch(), passingLiveProbe(), domain.IdentityCoverage{Coverage: "complete"})
	if audit == nil || len(audit.Checks) == 0 {
		t.Fatal("expected a non-empty stealth audit")
	}
	if strings.Contains(audit.Summary, "failed") || strings.Contains(audit.Summary, "warning") {
		t.Fatalf("baseline should have no failure or warning, got %q", audit.Summary)
	}
	for _, check := range audit.Checks {
		if check.Status == domain.StealthFail || check.Status == domain.StealthWarn {
			t.Errorf("baseline check %s status = %s, want pass or info (observed %q)", check.ID, check.Status, check.Observed)
		}
		if check.Label == "" || check.Observed == "" {
			t.Errorf("check %s must carry a label and observation", check.ID)
		}
	}
	for _, id := range []string{"webdriver", "ua_headless", "client_hints", "notification_permission", "screen_geometry", "window_frame", "webgl_renderer", "canvas_repeatability", "language", "timezone"} {
		if check := findStealthCheck(t, audit, id); check.Status != domain.StealthPass {
			t.Errorf("%s status = %s, want pass (%s)", id, check.Status, check.Observed)
		}
	}
	host := findStealthCheck(t, audit, "host_authentic")
	if host.Status != domain.StealthInfo || !strings.Contains(host.Observed, "fonts") {
		t.Fatalf("expected explicit host-authentic limits, got %+v", host)
	}
	if got := findStealthCheck(t, audit, "hardware_concurrency").Observed; !strings.Contains(got, "seeded same-class bucket") {
		t.Fatalf("hardware concurrency detail = %q", got)
	}
}

func TestStealthAuditFlagsContradictionsAndWarnings(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*domain.RuntimeLaunch, *liveIdentityProbe, *domain.IdentityCoverage)
		id     string
		want   domain.StealthCheckStatus
	}{
		{
			name: "webdriver exposed",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.Webdriver = true
			},
			id: "webdriver", want: domain.StealthFail,
		},
		{
			name: "headless UA and brand token",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.UA = strings.Replace(live.UA, "Chrome/", "HeadlessChrome/", 1)
				live.UADBrands = append(live.UADBrands, stealthBrand{Brand: "HeadlessChrome", Version: "159"})
			},
			id: "ua_headless", want: domain.StealthFail,
		},
		{
			name: "client hint major mismatch",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.UADBrands = []stealthBrand{{Brand: "Chromium", Version: "150"}}
			},
			id: "client_hints", want: domain.StealthFail,
		},
		{
			name: "client hint platform mismatch",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.UADPlatform = "Windows"
			},
			id: "client_hints", want: domain.StealthFail,
		},
		{
			name: "mobile client hint on desktop profile",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.UADMobile = true
			},
			id: "client_hints", want: domain.StealthFail,
		},
		{
			name: "notification permission mismatch",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.Notification = "default"
				live.PermissionNotifications = "denied"
			},
			id: "notification_permission", want: domain.StealthFail,
		},
		{
			name: "same-class hardware override drifted",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.HC++
			},
			id: "hardware_concurrency", want: domain.StealthFail,
		},
		{
			name: "viewport exceeds available area",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.IW = live.AW + 1
			},
			id: "screen_geometry", want: domain.StealthFail,
		},
		{
			name: "outer frame smaller than viewport",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.OuterH = live.IH - 1
			},
			id: "window_frame", want: domain.StealthFail,
		},
		{
			name: "frame-less window",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.OuterW, live.OuterH = live.IW, live.IH
			},
			id: "window_frame", want: domain.StealthWarn,
		},
		{
			name: "software renderer on native engine",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.Renderer = "ANGLE (Google, Vulkan 1.3.0 (SwiftShader Device (Subzero)), SwiftShader driver)"
			},
			id: "webgl_renderer", want: domain.StealthWarn,
		},
		{
			name: "unstable canvas readback",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.CanvasStable = false
			},
			id: "canvas_repeatability", want: domain.StealthFail,
		},
		{
			name: "touch points on desktop profile",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.TouchPoints = 5
			},
			id: "touch_points", want: domain.StealthWarn,
		},
		{
			name: "locale mismatch",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.Lang = "fr-FR"
			},
			id: "language", want: domain.StealthFail,
		},
		{
			name: "timezone mismatch",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.TZ = "Asia/Tokyo"
			},
			id: "timezone", want: domain.StealthFail,
		},
		{
			name: "proxied geolocation default deny not reflected",
			mutate: func(in *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				in.Proxy = &domain.RuntimeProxy{Server: "http://127.0.0.1:8888"}
				live.PermissionGeolocation = "prompt"
			},
			id: "geolocation_permission", want: domain.StealthFail,
		},
		{
			name: "manual geolocation permission granted",
			mutate: func(in *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				lat, lon := 35.6762, 139.6503
				in.Profile.Geolocation = &domain.GeolocationPolicy{Mode: "manual", Latitude: &lat, Longitude: &lon}
				live.PermissionGeolocation = "granted"
			},
			id: "geolocation_permission", want: domain.StealthPass,
		},
		{
			name: "identity coverage gap",
			mutate: func(_ *domain.RuntimeLaunch, _ *liveIdentityProbe, coverage *domain.IdentityCoverage) {
				coverage.Coverage = "partial"
				coverage.Gaps = []domain.IdentityGap{{Context: "worker", Field: "timezone", Reason: "override_failed"}}
			},
			id: "context_coverage", want: domain.StealthWarn,
		},
		{
			name: "worker software WebGL is informational",
			mutate: func(in *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				in.Profile.Engine = "fingerprint"
				live.Renderer = "Google SwiftShader"
			},
			id: "webgl_renderer", want: domain.StealthInfo,
		},
		{
			name: "insecure context omits client hints and media devices normally",
			mutate: func(_ *domain.RuntimeLaunch, live *liveIdentityProbe, _ *domain.IdentityCoverage) {
				live.Secure = false
				live.UADPresent = false
				live.UADPlatform = ""
				live.UADBrands = nil
				live.MediaDevices = false
			},
			id: "client_hints", want: domain.StealthInfo,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := passingStealthLaunch()
			live := passingLiveProbe()
			coverage := domain.IdentityCoverage{Coverage: "complete"}
			tc.mutate(&in, &live, &coverage)
			audit := buildStealthAudit(in, live, coverage)
			check := findStealthCheck(t, audit, tc.id)
			if check.Status != tc.want {
				t.Fatalf("%s status = %s, want %s (observed %q, summary %q)", tc.id, check.Status, tc.want, check.Observed, audit.Summary)
			}
			if check.Detail == "" {
				t.Fatalf("%s must explain the finding", tc.id)
			}
		})
	}
}

func TestStealthAuditSummaryCountsAndInsecureMediaDevices(t *testing.T) {
	live := passingLiveProbe()
	live.OuterW, live.OuterH = live.IW, live.IH
	live.Secure = false
	live.UADPresent = false
	live.UADBrands = nil
	live.MediaDevices = false
	live.HC++
	audit := buildStealthAudit(passingStealthLaunch(), live, domain.IdentityCoverage{Coverage: "complete"})
	if !strings.Contains(audit.Summary, "1 failed") || !strings.Contains(audit.Summary, "1 warning") || !strings.Contains(audit.Summary, "informational") {
		t.Fatalf("unexpected summary counts: %q", audit.Summary)
	}
	passed, warnings, failed, informational := stealthCheckCounts(audit.Checks)
	if passed+warnings+failed+informational != len(audit.Checks) {
		t.Fatalf("summary counts do not cover every check: %d+%d+%d+%d vs %d", passed, warnings, failed, informational, len(audit.Checks))
	}
	if check := findStealthCheck(t, audit, "media_devices"); check.Status != domain.StealthInfo {
		t.Fatalf("insecure context media devices status = %s, want info", check.Status)
	}
}

func TestUserAgentMajorAndPlatformHelpers(t *testing.T) {
	cases := map[string]int{
		"Mozilla/5.0 (Macintosh) AppleWebKit/537.36 Chrome/159.0.0.0 Safari/537.36": 159,
		"Mozilla/5.0 (X11; Linux x86_64) HeadlessChrome/150.0.0.0 Safari/537.36":    150,
		"Chromium/151.2.3.4": 151,
		"unknown":            0,
	}
	for ua, want := range cases {
		if got := userAgentMajor(ua); got != want {
			t.Errorf("userAgentMajor(%q) = %d, want %d", ua, got, want)
		}
	}
	if expectedUADPlatform("MacIntel") != "macOS" || expectedUADPlatform("Win32") != "Windows" ||
		expectedUADPlatform("Linux x86_64") != "Linux" || expectedUADPlatform("Linux aarch64") != "Linux" ||
		expectedUADPlatform("unknown") != "" {
		t.Fatal("unexpected platform mapping")
	}
	if notificationPermissionState("default") != "prompt" || notificationPermissionState("denied") != "denied" {
		t.Fatal("notification permission mapping drifted")
	}
	for _, tc := range []struct {
		reported, configured string
		want                 bool
	}{
		{"en-US", "en-US", true},
		{"en-US", "en", true},
		{"en", "en-US", true},
		{"de_DE", "de-DE", true},
		{"fr-FR", "en-US", false},
		{"english", "en", false},
	} {
		if got := localeAgrees(tc.reported, tc.configured); got != tc.want {
			t.Errorf("localeAgrees(%q, %q) = %v, want %v", tc.reported, tc.configured, got, tc.want)
		}
	}
}

func TestStealthAuditV2ChecksAndMobilePersona(t *testing.T) {
	in := passingStealthLaunch()
	live := passingLiveProbe()
	live.BlankCanvas = "perturbed"
	live.WorkerCanvas = "mismatch"
	in.Profile.Persona = &domain.PersonaPolicy{
		Class: domain.PersonaMobileEmulated,
		Noise: domain.NoiseSite,
		GPU:   domain.GPUPersonaString,
	}
	in.Proxy = &domain.RuntimeProxy{Server: "http://proxy.test:8080"}
	live.TouchPoints = 5
	live.PointerFine = false

	audit := buildStealthAuditWithInterception(in, live, domain.IdentityCoverage{Coverage: "complete"}, true)
	if got := findStealthCheck(t, audit, "blank_canvas_invariance").Status; got != domain.StealthFail {
		t.Fatalf("blank_canvas_invariance = %s, want fail", got)
	}
	if got := findStealthCheck(t, audit, "worker_canvas_parity").Status; got != domain.StealthFail {
		t.Fatalf("worker_canvas_parity = %s, want fail", got)
	}
	if got := findStealthCheck(t, audit, "noise_scope_coherence").Status; got != domain.StealthWarn {
		t.Fatalf("noise_scope_coherence = %s, want warn", got)
	}
	if got := findStealthCheck(t, audit, "persona_gpu_policy").Status; got != domain.StealthWarn {
		t.Fatalf("persona_gpu_policy = %s, want warn", got)
	}
	if got := findStealthCheck(t, audit, "request_interception_active").Status; got != domain.StealthWarn {
		t.Fatalf("request_interception_active = %s, want warn", got)
	}
	if got := findStealthCheck(t, audit, "touch_points").Status; got != domain.StealthPass {
		t.Fatalf("mobile touch_points = %s, want pass", got)
	}
	if got := findStealthCheck(t, audit, "pointer_media").Status; got != domain.StealthPass {
		t.Fatalf("mobile pointer_media = %s, want pass", got)
	}

	// Uniform blank + matching worker pass cleanly.
	live.BlankCanvas = "uniform"
	live.WorkerCanvas = "match"
	in.Profile.Persona.GPU = domain.GPUHost
	in.Profile.Persona.Noise = domain.NoiseProfile
	clean := buildStealthAuditWithInterception(in, live, domain.IdentityCoverage{Coverage: "complete"}, false)
	if got := findStealthCheck(t, clean, "blank_canvas_invariance").Status; got != domain.StealthPass {
		t.Fatalf("uniform blank = %s, want pass", got)
	}
	if got := findStealthCheck(t, clean, "worker_canvas_parity").Status; got != domain.StealthPass {
		t.Fatalf("matching worker = %s, want pass", got)
	}
	if got := findStealthCheck(t, clean, "persona_gpu_policy").Status; got != domain.StealthPass {
		t.Fatalf("host gpu = %s, want pass", got)
	}
	if got := findStealthCheck(t, clean, "request_interception_active").Status; got != domain.StealthPass {
		t.Fatalf("no interception = %s, want pass", got)
	}
}
