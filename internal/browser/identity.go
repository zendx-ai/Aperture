package browser

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"

	"github.com/go-rod/rod/lib/proto"
)

// Identity observes live browser identity signals in an isolated world without
// enabling persistent CDP Runtime discovery, enforcing session scope.
func (r *Runtime) Identity(ctx context.Context, sessionID string) (domain.IdentityReport, error) {
	ctx = identityInspection(ctx, "")
	s, err := r.get(sessionID)
	if err != nil {
		return domain.IdentityReport{}, err
	}
	select {
	case <-s.identityReady:
	case <-ctx.Done():
		return domain.IdentityReport{}, ctx.Err()
	}

	s.mu.Lock()
	in := s.input
	version := s.version
	native := s.identity
	coverage := s.coverage
	coverage.Gaps = append([]domain.IdentityGap{}, s.coverage.Gaps...)
	activePage := s.pages[s.active]
	var geomCopy *domain.SessionGeometry
	if activePage != nil {
		if g, ok := s.geometries[activePage.page.TargetID]; ok {
			copyG := g
			geomCopy = &copyG
		}
	}
	s.mu.Unlock()

	observedAt := now()
	canvasMode := in.Profile.Engine.DescribeCanvasMode(in.Profile.Seed)
	geoVal := "auto"
	if g := effectiveGeolocationPolicy(in); g != nil {
		if g.Mode == "manual" && g.Latitude != nil && g.Longitude != nil {
			geoVal = fmt.Sprintf("manual (%.4f, %.4f)", *g.Latitude, *g.Longitude)
		} else {
			geoVal = g.Mode
		}
	}
	webrtcMode := "Browser default"
	if in.Proxy != nil {
		webrtcMode = "disable_non_proxied_udp"
	}

	report := domain.IdentityReport{
		ProfileID:    in.Profile.ID,
		SessionID:    sessionID,
		ActualEngine: version,
		CanvasMode: domain.ObservedValue[string]{
			Value:      canvasMode,
			Source:     "configured",
			ObservedAt: observedAt,
			Coverage:   "profile policy",
		},
		Geolocation: domain.ObservedValue[string]{
			Value:      geoVal,
			Source:     "configured",
			ObservedAt: observedAt,
			Coverage:   coverageLabel(coverage),
		},
		WebRTC: domain.WebRTCIdentity{
			Mode: domain.ObservedValue[string]{
				Value:      webrtcMode,
				Source:     "configured",
				ObservedAt: observedAt,
				Coverage:   "profile preference",
			},
		},
		Geometry: geomCopy,
		HardwareMode: &domain.ObservedValue[string]{
			Value:      hardwareModeDescription(in.Profile),
			Source:     "configured",
			ObservedAt: observedAt,
			Coverage:   "profile policy",
		},
		Coverage: &coverage,
	}

	if native != nil {
		hintAt := observedAt
		if native.capturedAt != "" {
			hintAt = native.capturedAt
		}
		if native.ua != "" {
			report.UserAgent = domain.ObservedValue[string]{
				Value:      native.ua,
				Source:     "observed",
				ObservedAt: hintAt,
				Context:    "launch browser-probe",
				Coverage:   coverageLabel(coverage),
			}
		}
		if native.metadata != nil {
			ch := domain.ClientHintsInfo{
				Platform:     native.metadata.Platform,
				Architecture: native.metadata.Architecture,
				Model:        native.metadata.Model,
				Mobile:       native.metadata.Mobile,
			}
			for _, b := range native.metadata.Brands {
				if b != nil {
					ch.Brands = append(ch.Brands, b.Brand+" "+b.Version)
				}
			}
			for _, f := range native.metadata.FullVersionList {
				if f != nil {
					ch.FullVersionList = append(ch.FullVersionList, f.Brand+" "+f.Version)
				}
			}
			report.ClientHints = &domain.ObservedValue[domain.ClientHintsInfo]{
				Value:      ch,
				Source:     "observed",
				ObservedAt: hintAt,
				Context:    "launch navigator.userAgentData",
				Coverage:   coverageLabel(coverage),
			}
		}
	}

	if activePage == nil {
		return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "no active page"), nil
	}
	if s.checkDialog() != nil {
		return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
	}

	evalCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	probeCtx, stopDialog := s.interruptOnDialog(evalCtx, activePage.id)
	defer stopDialog()
	dialogInterrupted := func(err error) bool {
		return s.checkDialog() != nil || (err != nil && probeCtx.Err() != nil && evalCtx.Err() == nil && ctx.Err() == nil)
	}
	doc, err := activePage.topDocument(probeCtx)
	if err != nil {
		if dialogInterrupted(err) {
			return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
		}
		return domain.IdentityReport{}, err
	}
	if !s.evaluationOrigin(doc) {
		return domain.IdentityReport{}, failure("frame_out_of_scope", "The active page is outside allowedOrigins.")
	}
	client, _ := activePage.frameClient(probeCtx, doc.frame, doc.session)
	worldID := doc.world
	if worldID == 0 {
		var wErr error
		worldID, wErr = activePage.isolatedWorld(probeCtx, client, doc.frame, 0)
		if wErr != nil {
			if dialogInterrupted(wErr) {
				return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
			}
			return domain.IdentityReport{}, contextAcquisitionError(wErr)
		}
	}

	const probeExpr = `(() => {
		let vendor = "";
		let renderer = "";
		try {
			const c = document.createElement("canvas");
			const gl = c.getContext("webgl2") || c.getContext("webgl") || c.getContext("experimental-webgl");
			if (gl) {
				const ext = gl.getExtension("WEBGL_debug_renderer_info");
				vendor = ext ? String(gl.getParameter(ext.UNMASKED_VENDOR_WEBGL) || "") : "";
				renderer = ext ? String(gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) || "") : "";
				if (!vendor) vendor = String(gl.getParameter(gl.VENDOR) || "");
				if (!renderer) renderer = String(gl.getParameter(gl.RENDERER) || "");
				const lose = gl.getExtension("WEBGL_lose_context");
				if (lose) lose.loseContext();
			}
		} catch {}
		let tz = "";
		try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch {}
		return {
			ua: String(navigator.userAgent || ""),
			platform: String(navigator.platform || ""),
			lang: String(navigator.language || ""),
			langs: Array.isArray(navigator.languages) ? navigator.languages.map(String) : [],
			webdriver: Boolean(navigator.webdriver),
			tz,
			sw: Number(screen.width || 0),
			sh: Number(screen.height || 0),
			aw: Number(screen.availWidth || 0),
			ah: Number(screen.availHeight || 0),
			iw: Number(window.innerWidth || 0),
			ih: Number(window.innerHeight || 0),
			dpr: Number(window.devicePixelRatio || 1),
			hc: Number(navigator.hardwareConcurrency || 0),
			dm: Number(navigator.deviceMemory || 0),
			vendor,
			renderer,
			origin: String(location.href || "")
		};
	})()`

	client.ctx = identityInspection(client.ctx, probeExpr)
	evalRes, err := (proto.RuntimeEvaluate{
		Expression:    probeExpr,
		ContextID:     worldID,
		ReturnByValue: true,
		ReplMode:      false,
	}).Call(client)
	if err != nil {
		if dialogInterrupted(err) {
			return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
		}
		return domain.IdentityReport{}, contextAcquisitionError(err)
	}
	if evalRes.ExceptionDetails != nil || evalRes.Result == nil {
		return domain.IdentityReport{}, failure("browser_timeout", "Live identity traits could not be inspected.")
	}
	var live struct {
		UA        string   `json:"ua"`
		Platform  string   `json:"platform"`
		Lang      string   `json:"lang"`
		Langs     []string `json:"langs"`
		Webdriver bool     `json:"webdriver"`
		TZ        string   `json:"tz"`
		SW        int      `json:"sw"`
		SH        int      `json:"sh"`
		AW        int      `json:"aw"`
		AH        int      `json:"ah"`
		IW        int      `json:"iw"`
		IH        int      `json:"ih"`
		DPR       float64  `json:"dpr"`
		HC        int      `json:"hc"`
		DM        float64  `json:"dm"`
		Vendor    string   `json:"vendor"`
		Renderer  string   `json:"renderer"`
		Origin    string   `json:"origin"`
	}
	if err := evalRes.Result.Value.Unmarshal(&live); err != nil {
		return domain.IdentityReport{}, failure("serialization_error", "Live identity traits could not be decoded.")
	}
	if _, err := activePage.currentDocument(probeCtx, doc); err != nil {
		if dialogInterrupted(err) {
			return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
		}
		return domain.IdentityReport{}, err
	}
	if !s.evaluationOrigin(doc) {
		return domain.IdentityReport{}, failure("frame_out_of_scope", "The active page is outside allowedOrigins.")
	}

	cov := coverageLabel(coverage)
	ctxName := "top-frame"
	if live.Origin != "" {
		ctxName = domain.PublicURL(live.Origin)
	}
	if live.UA != "" {
		report.UserAgent = domain.ObservedValue[string]{
			Value:      live.UA,
			Source:     "observed",
			ObservedAt: observedAt,
			Context:    ctxName,
			Coverage:   cov,
		}
	}
	report.Language = domain.ObservedValue[string]{
		Value:      live.Lang,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	report.Languages = &domain.ObservedValue[[]string]{
		Value:      live.Langs,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	if in.Profile.Locale != "" {
		report.AcceptLanguage = &domain.ObservedValue[string]{
			Value:      buildAcceptLanguageHeader(in.Profile.Locale, live.Langs),
			Source:     "configured",
			ObservedAt: observedAt,
			Context:    "launch header policy",
			Coverage:   cov,
		}
	}
	report.Timezone = domain.ObservedValue[string]{
		Value:      live.TZ,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	report.WebGLVendor = &domain.ObservedValue[string]{
		Value:      live.Vendor,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	report.WebGLRenderer = domain.ObservedValue[string]{
		Value:      live.Renderer,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	if live.Renderer == "" {
		report.WebGLRenderer.Source = "unknown"
	}
	report.Webdriver = &domain.ObservedValue[bool]{
		Value:      live.Webdriver,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	screenSummary := fmt.Sprintf(
		"%dx%d (avail %dx%d) · inner %dx%d @ %sx",
		live.SW, live.SH, live.AW, live.AH, live.IW, live.IH,
		strconv.FormatFloat(live.DPR, 'f', -1, 64),
	)
	report.Screen = &domain.ObservedValue[string]{
		Value:      screenSummary,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	if live.HC > 0 {
		report.HardwareConcurrency = &domain.ObservedValue[int]{
			Value:      live.HC,
			Source:     "observed",
			ObservedAt: observedAt,
			Context:    ctxName,
			Coverage:   cov,
		}
	}
	if live.DM > 0 {
		report.DeviceMemory = &domain.ObservedValue[float64]{
			Value:      live.DM,
			Source:     "observed",
			ObservedAt: observedAt,
			Context:    ctxName,
			Coverage:   cov,
		}
	}
	expectedHC := 0
	if in.Profile.Engine.IsNative() && in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		expectedHC = sameClassHardwareConcurrency(in.Profile.Seed)
	}
	coherence := evaluateLiveHardwareCoherence(in, live.Platform, live.Renderer, live.Webdriver, live.SW, live.SH, live.AW, live.AH, live.IW, live.IH, live.HC, expectedHC, coverage.Gaps)
	if !in.Profile.Engine.IsNative() || in.Profile.Engine == "native-fingerprint" {
		if warn := domain.EngineStalenessWarning(version, r.referenceChromeVersion()); warn != "" {
			coherence += " " + warn
		}
	}
	report.HardwareCoherence = &domain.ObservedValue[string]{
		Value:      coherence,
		Source:     "observed",
		ObservedAt: observedAt,
		Context:    ctxName,
		Coverage:   cov,
	}
	return report, nil
}

func coverageLabel(c domain.IdentityCoverage) string {
	if c.Coverage == "" {
		return "complete"
	}
	if len(c.Gaps) > 0 {
		return fmt.Sprintf("%s (%d gaps)", c.Coverage, len(c.Gaps))
	}
	return c.Coverage
}

func buildAcceptLanguageHeader(locale string, langs []string) string {
	var parts []string
	seen := map[string]bool{}
	add := func(l string) {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			return
		}
		seen[l] = true
		parts = append(parts, l)
	}
	add(locale)
	for _, l := range langs {
		add(l)
	}
	if base, _, ok := strings.Cut(locale, "-"); ok && base != "" {
		add(base)
	}
	return strings.Join(parts, ", ")
}

func finalizeUnavailableLiveIdentity(report domain.IdentityReport, profile domain.Profile, coverage domain.IdentityCoverage, observedAt, reason string) domain.IdentityReport {
	report.Language = domain.ObservedValue[string]{
		Value:      profile.Locale,
		Source:     "configured",
		ObservedAt: observedAt,
		Coverage:   coverageLabel(coverage),
	}
	report.Timezone = domain.ObservedValue[string]{
		Value:      profile.Timezone,
		Source:     "configured",
		ObservedAt: observedAt,
		Coverage:   coverageLabel(coverage),
	}
	report.WebGLRenderer = domain.ObservedValue[string]{
		Value:      "",
		Source:     "unknown",
		ObservedAt: observedAt,
		Coverage:   reason,
	}
	return report
}
