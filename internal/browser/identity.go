package browser

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"

	"github.com/go-rod/rod/lib/proto"
)

var (
	errLiveIdentityProbeUnavailable = errors.New("live identity probe unavailable")
	errLiveIdentityProbeDecode      = errors.New("live identity probe could not be decoded")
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

	const probeExpr = `(async () => {
		let vendor = "";
		let renderer = "";
		let webgl2 = false;
		try {
			const c = document.createElement("canvas");
			const gl2 = c.getContext("webgl2");
			webgl2 = Boolean(gl2);
			const gl = gl2 || c.getContext("webgl") || c.getContext("experimental-webgl");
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
		let canvasStable = false;
		let blankCanvas = "";
		let workerCanvas = "unavailable";
		try {
			const c = document.createElement("canvas");
			c.width = 120;
			c.height = 40;
			const g = c.getContext("2d", { willReadFrequently: true });
			const draw = () => {
				g.clearRect(0, 0, c.width, c.height);
				g.fillStyle = "#334455";
				g.fillRect(0, 0, c.width, c.height);
				g.font = "16px sans-serif";
				g.fillStyle = "#f0e0c0";
				g.fillText("Aperture 123", 6, 26);
				return g.getImageData(0, 0, c.width, c.height).data;
			};
			const first = draw();
			const second = draw();
			canvasStable = first.length === second.length && first.every((value, index) => value === second[index]);
			const solid = document.createElement("canvas");
			solid.width = 32;
			solid.height = 32;
			const sg = solid.getContext("2d", { willReadFrequently: true });
			sg.fillStyle = "#224466";
			sg.fillRect(0, 0, 32, 32);
			const sd = sg.getImageData(0, 0, 32, 32).data;
			let uniform = sd.length === 32 * 32 * 4;
			for (let i = 0; i < sd.length && uniform; i += 4) {
				if (sd[i] !== 0x22 || sd[i + 1] !== 0x44 || sd[i + 2] !== 0x66 || sd[i + 3] !== 0xff) {
					uniform = false;
				}
			}
			blankCanvas = uniform ? "uniform" : "perturbed";
			if (typeof OffscreenCanvas !== "undefined" && typeof Worker !== "undefined" && typeof Blob !== "undefined") {
				try {
					const hashArr = (data) => {
						let h = 2166136261 >>> 0;
						for (let i = 0; i < data.length; i += 4) {
							h ^= data[i]; h = Math.imul(h, 16777619) >>> 0;
							h ^= data[i + 1]; h = Math.imul(h, 16777619) >>> 0;
							h ^= data[i + 2]; h = Math.imul(h, 16777619) >>> 0;
							h ^= data[i + 3]; h = Math.imul(h, 16777619) >>> 0;
						}
						return h >>> 0;
					};
					const mainHash = hashArr(first);
					const workerSrc = "self.onmessage=()=>{try{const c=new OffscreenCanvas(120,40);const g=c.getContext('2d',{willReadFrequently:true});g.clearRect(0,0,120,40);g.fillStyle='#334455';g.fillRect(0,0,120,40);g.font='16px sans-serif';g.fillStyle='#f0e0c0';g.fillText('Aperture 123',6,26);const d=g.getImageData(0,0,120,40).data;let h=2166136261>>>0;for(let i=0;i<d.length;i+=4){h^=d[i];h=Math.imul(h,16777619)>>>0;h^=d[i+1];h=Math.imul(h,16777619)>>>0;h^=d[i+2];h=Math.imul(h,16777619)>>>0;h^=d[i+3];h=Math.imul(h,16777619)>>>0;}self.postMessage({ok:true,hash:h>>>0});}catch(e){self.postMessage({ok:false});}};";
					const blob = new Blob([workerSrc], { type: "application/javascript" });
					const url = URL.createObjectURL(blob);
					const w = new Worker(url);
					const wRes = await new Promise((resolve) => {
						const timer = setTimeout(() => resolve({ ok: false }), 400);
						w.onmessage = (ev) => { clearTimeout(timer); resolve(ev.data || { ok: false }); };
						w.onerror = () => { clearTimeout(timer); resolve({ ok: false }); };
						w.postMessage(1);
					});
					w.terminate();
					URL.revokeObjectURL(url);
					if (wRes && wRes.ok) {
						workerCanvas = wRes.hash === mainHash ? "match" : "mismatch";
					}
				} catch {}
			}
		} catch {}
		let permissionNotifications = "";
		let permissionGeolocation = "";
		try {
			const query = async (name) => {
				try { return String((await navigator.permissions.query({name})).state || ""); } catch { return ""; }
			};
			const states = await Promise.all(["notifications", "geolocation"].map(query));
			[permissionNotifications, permissionGeolocation] = states;
		} catch {}
		let notification = "";
		try { notification = typeof Notification !== "undefined" ? String(Notification.permission || "") : ""; } catch {}
		let uadPresent = false;
		let uadPlatform = "";
		let uadMobile = false;
		let uadBrands = [];
		try {
			if (navigator.userAgentData) {
				uadPresent = true;
				uadPlatform = String(navigator.userAgentData.platform || "");
				uadMobile = Boolean(navigator.userAgentData.mobile);
				uadBrands = Array.from(navigator.userAgentData.brands || []).map((brand) => ({
					brand: String(brand.brand || ""),
					version: String(brand.version || "")
				}));
			}
		} catch {}
		let tz = "";
		try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch {}
		let plugins = 0;
		let mimeTypes = 0;
		let pdfViewerEnabled = false;
		try {
			plugins = Number(navigator.plugins && navigator.plugins.length || 0);
			mimeTypes = Number(navigator.mimeTypes && navigator.mimeTypes.length || 0);
			pdfViewerEnabled = Boolean(navigator.pdfViewerEnabled);
		} catch {}
		let chrome = false;
		try { chrome = typeof window.chrome === "object" && window.chrome !== null; } catch {}
		let pointerFine = false;
		try {
			pointerFine = Boolean(window.matchMedia && window.matchMedia("(hover: hover) and (pointer: fine)").matches);
		} catch {}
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
			origin: String(location.href || ""),
			plugins,
			mimeTypes,
			pdfViewerEnabled,
			chrome,
			secure: Boolean(window.isSecureContext),
			mediaDevices: Boolean(navigator.mediaDevices),
			pointerFine,
			touchPoints: Number(navigator.maxTouchPoints || 0),
			outerW: Number(window.outerWidth || 0),
			outerH: Number(window.outerHeight || 0),
			colorDepth: Number(screen.colorDepth || 0),
			canvasStable,
			blankCanvas,
			workerCanvas,
			webgl2,
			notification,
			permissionNotifications,
			permissionGeolocation,
			uadPresent,
			uadPlatform,
			uadMobile,
			uadBrands
		};
	})()`

	client.ctx = identityInspection(client.ctx, probeExpr)
	probeLive := func() (liveIdentityProbe, error) {
		evalRes, err := (proto.RuntimeEvaluate{
			Expression:    probeExpr,
			ContextID:     worldID,
			ReturnByValue: true,
			ReplMode:      false,
			AwaitPromise:  true,
		}).Call(client)
		if err != nil {
			return liveIdentityProbe{}, err
		}
		if evalRes.ExceptionDetails != nil || evalRes.Result == nil {
			return liveIdentityProbe{}, errLiveIdentityProbeUnavailable
		}
		var live liveIdentityProbe
		if err := evalRes.Result.Value.Unmarshal(&live); err != nil {
			return liveIdentityProbe{}, errLiveIdentityProbeDecode
		}
		return live, nil
	}
	live, err := probeLive()
	if err != nil {
		if dialogInterrupted(err) {
			return finalizeUnavailableLiveIdentity(report, in.Profile, coverage, observedAt, "dialog open"), nil
		}
		switch {
		case errors.Is(err, errLiveIdentityProbeUnavailable):
			return domain.IdentityReport{}, failure("browser_timeout", "Live identity traits could not be inspected.")
		case errors.Is(err, errLiveIdentityProbeDecode):
			return domain.IdentityReport{}, failure("serialization_error", "Live identity traits could not be decoded.")
		default:
			return domain.IdentityReport{}, contextAcquisitionError(err)
		}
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

	audit := buildStealthAuditWithInterception(in, live, coverage, s.hasActiveRequestInterception())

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
	if in.Profile.Engine.IsNative() && !domain.EngineOwnsField(in.Profile.Engine, domain.FieldHardwareConcurrency) && in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		expectedHC = sameClassHardwareConcurrency(in.Profile.Seed)
	}
	coherence := evaluateLiveHardwareCoherence(in, live.Platform, live.Renderer, live.Webdriver, live.SW, live.SH, live.AW, live.AH, live.IW, live.IH, live.HC, expectedHC, coverage.Gaps)
	if !in.Profile.Engine.IsNative() || in.Profile.Engine.HasBuildPins() {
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
	report.StealthAudit = audit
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
