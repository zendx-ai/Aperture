package browser

import (
	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
	"context"
	"encoding/json"
	"errors"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/launcher/flags"
	"github.com/go-rod/rod/lib/proto"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func validateProxy(engine domain.EngineKind, p *domain.RuntimeProxy) error {
	if p == nil {
		return nil
	}
	ep, e := domain.ParseProxyServer(p.Server)
	if e != nil {
		return failure("PROXY_ERROR", "Proxy server must include http://, https://, or socks5:// and a valid host.")
	}
	if err := engine.AcceptsProxy(ep.Scheme, p.Username != "" || p.Password != ""); err != nil {
		return failure("PROXY_UNSUPPORTED", err.Error())
	}
	return nil
}

func navigationURL(value string) (string, error) {
	if value == "about:blank" {
		return value, nil
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	u, e := url.Parse(value)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", failure("INVALID_URL", "Enter a valid HTTP or HTTPS address without embedded credentials.")
	}
	return u.String(), nil
}

func workerURL(raw string) string {
	if raw == "about:blank" {
		return raw
	}
	u, e := url.Parse(raw)
	if e != nil {
		return raw
	}
	if u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" {
		port := u.Port()
		u.Host = "host.docker.internal"
		if port != "" {
			u.Host += ":" + port
		}
	}
	return u.String()
}

func (r *Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	in, err := r.admitLaunch(in)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	if in.Profile.Engine.IsNative() {
		if err = hostLaunchReady(); err != nil {
			return domain.RuntimeSessionInfo{}, err
		}
	}
	hostDisplay := defaultDisplay()
	var displayDone chan struct{}
	var cancelDisplay context.CancelFunc
	if in.Profile.Engine.IsNative() && in.Display == domain.DisplayHeadless {
		if r.hostDisplay != nil {
			hostDisplay = r.hostDisplay(ctx)
		} else if in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
			hostDisplay = sameClassDisplay(in.Profile.Seed, in.Profile.Viewport)
		} else {
			var displayCtx context.Context
			displayCtx, cancelDisplay = context.WithCancel(ctx)
			displayDone = make(chan struct{})
			go func() {
				defer close(displayDone)
				hostDisplay = hostMainDisplay(displayCtx)
			}()
		}
	}
	waitDisplay := func(cancel bool) domain.DisplayConfiguration {
		if displayDone != nil {
			if cancel && cancelDisplay != nil {
				cancelDisplay()
			}
			<-displayDone
			if cancelDisplay != nil {
				cancelDisplay()
			}
			displayDone = nil
		}
		return hostDisplay
	}
	defer waitDisplay(true)

	policy, err := r.resolvePolicy(ctx, in)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	// Engine selection must inspect the user's prior state before launch
	// preparation creates Default/Preferences in a fresh profile.
	if in.Purpose != domain.LaunchMaintenance {
		if err = prepareProfilePreferencesForLaunch(in.DataDir, in.Proxy != nil, effectiveGeolocationPolicy(in), shouldUseNativeImageBlock(in.Profile.Engine, in.Profile.PageLoading)); err != nil {
			return domain.RuntimeSessionInfo{}, err
		}
	}
	var relay *proxyrelay.Relay
	if in.Profile.Engine.IsNative() && in.Proxy != nil && (in.Proxy.Username != "" || in.Proxy.Password != "") {
		ep, parseErr := domain.ParseProxyServer(in.Proxy.Server)
		if parseErr != nil {
			return domain.RuntimeSessionInfo{}, failure("PROXY_ERROR", "Proxy server is invalid.")
		}
		startedRelay, relayErr := proxyrelay.Start(proxyrelay.Upstream{
			Endpoint: ep,
			Username: in.Proxy.Username,
			Password: in.Proxy.Password,
		})
		if relayErr != nil {
			return domain.RuntimeSessionInfo{}, failure("PROXY_ERROR", "Local credential relay failed to start.")
		}
		relay = startedRelay
	}
	intent, err := r.beginLaunch(in.SessionID, string(in.Profile.Engine), in.DataDir, policy.Executable, in.UploadDir)
	if err != nil {
		if relay != nil {
			_ = relay.Close()
		}
		return domain.RuntimeSessionInfo{}, err
	}
	ready := false
	var virtual *virtualDisplay
	defer func() {
		if !ready {
			// Chrome must exit before its display disappears.
			defer virtual.close()
			cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = r.Stop(cleanup, in.SessionID)
			if relay != nil {
				_ = relay.Close()
			}
		}
	}()
	proxyURL := ""
	if relay != nil {
		proxyURL = relay.Addr()
	} else if in.Proxy != nil {
		proxyURL = in.Proxy.Server
	}
	display := waitDisplay(false)
	if virtual, err = openVirtualDisplay(ctx, in); err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	var displayEnv []string
	if virtual != nil {
		display, displayEnv = virtual.config, virtual.env
	}
	s, err := r.spawnWithDisplay(ctx, in, policy, intent, proxyURL, display, displayEnv...)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	s.virtual = virtual
	s.proxyRelay = relay
	if err = s.prepare(ctx); err != nil {
		if coded, ok := err.(*Error); ok && coded.Stage == "" {
			err = failureStage(coded.Code, coded.Message, "warmup")
		}
		s.mu.Lock()
		coverage := s.coverage
		coverage.Gaps = append([]domain.IdentityGap{}, coverage.Gaps...)
		failedInfo := domain.RuntimeSessionInfo{Version: s.version, EngineFamily: s.enginePolicy.Family, Qualification: s.enginePolicy.qualification(), KeychainMode: s.enginePolicy.KeychainMode, Identity: coverage}
		s.mu.Unlock()
		if s.coordinatorCancel != nil {
			s.coordinatorCancel()
		}
		s.closeUnpublishedBrowser()
		return failedInfo, err
	}
	r.mu.Lock()
	r.sessions[in.SessionID] = s
	delete(r.stopped, in.SessionID)
	if in.Profile.Engine == "chromium" {
		r.nativeVersion = s.version
		r.nativeVersionPath = s.enginePolicy.Executable
	}
	r.mu.Unlock()
	s.startChallengeWatcher(r.runtimeCtx)
	// prepare already enforced scope after the startup document; a reported
	// violation leaves a running session in attention for a person (B-M4).
	info, err := r.initialSessionInfo(ctx, in.SessionID)
	ready = err == nil
	return info, err
}

func (r *Runtime) initialSessionInfo(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	info, err := r.Info(domain.HumanInputContext(ctx), id)
	if err != nil {
		if coded, ok := err.(*Error); ok && coded.Stage == "" {
			return info, failureStage(coded.Code, coded.Message, "warmup")
		}
		return info, err
	}
	// The initial tab can disappear while a frame is being configured.
	// Let Launch clean up instead of publishing a session with no target.
	if info.ActivePageID != nil {
		for _, page := range info.Pages {
			if page.ID == *info.ActivePageID && page.ID != "" {
				return info, nil
			}
		}
	}
	return info, failureStage("engine_launch_failed", "The starting page closed before the browser was ready. Inspect the session before starting again.", "warmup")
}

func (r *Runtime) admitLaunch(in domain.RuntimeLaunch) (domain.RuntimeLaunch, error) {
	if !in.Profile.Engine.Valid() {
		return in, failure("ENGINE_UNAVAILABLE", "Select a supported browser engine.")
	}
	// Nothing is spawned for any engine until launch intent is journaled, so a
	// rejection before that point must not leave cleanup requiring ownership proof.
	r.markNoResources(in.SessionID, true)
	if in.Display == "" {
		in.Display = domain.DisplayWindow
	}
	if in.Purpose == domain.LaunchMaintenance && in.Profile.Engine.SupportsDisplay(domain.DisplayHeadless) {
		in.Display = domain.DisplayHeadless
	}
	// Qualification runs set this so no browser window appears on the
	// operator's desktop (decision 37); the worker's Xvfb window stays inside its container.
	if os.Getenv("APERTURE_TEST_DISPLAY") == "headless" && in.Profile.Engine.SupportsDisplay(domain.DisplayHeadless) {
		in.Display = domain.DisplayHeadless
	}
	if in.Profile.Timezone != "" {
		var err error
		in.Profile.Timezone, err = domain.CanonicalTimezone(in.Profile.Timezone)
		if err != nil {
			return in, failure("INVALID_LOCALE", err.Error())
		}
	} else {
		in.Profile.Timezone = "UTC"
	}
	if in.Profile.ProxyPolicy == "required" && in.Purpose != domain.LaunchMaintenance && in.Proxy == nil {
		return in, failureStage("PROXY_REQUIRED", "This profile requires an assigned proxy (proxyPolicy=required) and fails closed without one.", "prepare")
	}
	if e := validateProxy(in.Profile.Engine, in.Proxy); e != nil {
		return in, e
	}
	if in.Profile.StrictProxy && in.Profile.PageLoading.HasDirectStatic() {
		return in, failure("STRICT_PROXY_CONFLICT", "directStatic cannot be enabled while strictProxy is true.")
	}
	if !in.Display.Valid() || !in.Profile.Engine.SupportsDisplay(in.Display) {
		return in, failure("DISPLAY_UNSUPPORTED", "Choose a display mode supported by this engine.")
	}
	for _, dir := range []string{in.DataDir, in.ArtifactDir, in.UploadDir} {
		if dir == "" {
			return in, failure("ENGINE_LAUNCH_FAILED", "A private browser directory is required.")
		}
	}
	abs, e := filepath.Abs(in.DataDir)
	if e != nil {
		return in, e
	}
	in.DataDir = abs
	r.mu.Lock()
	if r.sessions[in.SessionID] != nil || r.pendingStops[in.SessionID] != nil {
		r.mu.Unlock()
		return in, failure("SESSION_EXISTS", "This session is already running.")
	}
	for _, s := range r.sessions {
		if s.input.DataDir == in.DataDir {
			r.mu.Unlock()
			return in, failure("PROFILE_BUSY", "This profile has an owned browser or unresolved cleanup.")
		}
	}
	for _, s := range r.pendingStops {
		if strings.EqualFold(s.input.DataDir, in.DataDir) {
			r.mu.Unlock()
			return in, failure("PROFILE_BUSY", "This profile has unresolved browser cleanup. Retry stop first.")
		}
	}
	r.mu.Unlock()
	if e := os.MkdirAll(in.DataDir, 0700); e != nil {
		return in, e
	}
	return in, nil
}

type preferenceRepairError struct{ cause *Error }

func (e *preferenceRepairError) Error() string               { return e.cause.Error() }
func (e *preferenceRepairError) CodeValue() string           { return e.cause.CodeValue() }
func (e *preferenceRepairError) MessageValue() string        { return e.cause.MessageValue() }
func (e *preferenceRepairError) PreferenceRepairValue() bool { return true }

func preferenceFailure(dataDir, message string, cause error, repair bool) error {
	var pathError *os.PathError
	if errors.As(cause, &pathError) {
		cause = pathError.Err
	}
	log.Printf("browser preferences (%s/Default/Preferences): %s", filepath.Base(dataDir), domain.RedactText(cause.Error()))
	err := &Error{Code: "ENGINE_LAUNCH_FAILED", Message: message}
	if repair {
		return &preferenceRepairError{err}
	}
	return err
}

func effectiveGeolocationPolicy(in domain.RuntimeLaunch) *domain.GeolocationPolicy {
	if in.Geolocation != nil {
		return in.Geolocation
	}
	return in.Profile.Geolocation
}

func resolveGeolocationMode(proxied bool, geo *domain.GeolocationPolicy) string {
	if geo != nil && geo.Mode == "manual" && geo.Latitude != nil && geo.Longitude != nil {
		return "manual"
	}
	if proxied || (geo != nil && geo.Mode == "deny") {
		return "deny"
	}
	return "auto"
}

func prepareProfilePreferences(dataDir string, proxied bool, geo *domain.GeolocationPolicy) error {
	return prepareProfilePreferencesForLaunch(dataDir, proxied, geo, false)
}

func prepareProfilePreferencesForLaunch(dataDir string, proxied bool, geo *domain.GeolocationPolicy, blockImagesNatively bool) error {
	path := filepath.Join(dataDir, "Default", "Preferences")
	prefs := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return preferenceFailure(dataDir, "Browser preferences could not be read. Check the profile directory permissions.", err, false)
	}
	if err == nil {
		err = json.Unmarshal(data, &prefs)
		if err == nil && prefs == nil {
			err = errors.New("preferences must be a JSON object")
		}
		if err != nil {
			return preferenceFailure(dataDir, "Browser preferences are invalid JSON. Repair the profile's Default/Preferences file before retrying.", err, true)
		}
	}
	rtc := map[string]json.RawMessage{}
	if data := prefs["webrtc"]; data != nil {
		err = json.Unmarshal(data, &rtc)
		if err == nil && rtc == nil {
			err = errors.New("WebRTC preferences must be a JSON object")
		}
		if err != nil {
			return preferenceFailure(dataDir, "Browser WebRTC preferences must be a JSON object. Repair the profile's Default/Preferences file before retrying.", err, true)
		}
	}
	for key, value := range map[string]string{"ip_handling_policy": `"disable_non_proxied_udp"`, "multiple_routes_enabled": "false", "nonproxied_udp_enabled": "false"} {
		if proxied {
			rtc[key] = json.RawMessage(value)
		} else {
			delete(rtc, key)
		}
	}
	if proxied || prefs["webrtc"] != nil {
		prefs["webrtc"], err = json.Marshal(rtc)
		if err != nil {
			return preferenceFailure(dataDir, "Browser WebRTC preferences could not be encoded.", err, false)
		}
	}

	geoMode := resolveGeolocationMode(proxied, geo)
	if geoMode != "auto" || blockImagesNatively || prefs["profile"] != nil {
		prof := map[string]json.RawMessage{}
		if rawProf := prefs["profile"]; rawProf != nil {
			if e := json.Unmarshal(rawProf, &prof); e != nil || prof == nil {
				return preferenceFailure(dataDir, "Browser profile preferences must be a JSON object. Repair Default/Preferences before retrying.", errors.New("profile preferences invalid"), true)
			}
		}
		defs := map[string]json.RawMessage{}
		if rawDefs := prof["default_content_setting_values"]; rawDefs != nil {
			if e := json.Unmarshal(rawDefs, &defs); e != nil || defs == nil {
				defs = map[string]json.RawMessage{}
			}
		}
		if blockImagesNatively {
			defs["images"] = json.RawMessage("2")
		} else {
			delete(defs, "images")
		}
		switch geoMode {
		case "deny", "manual":
			// Default-deny before Chrome starts; manual grants live only after coordinator override succeeds.
			defs["geolocation"] = json.RawMessage("2")
		default:
			delete(defs, "geolocation")
		}
		if len(defs) > 0 || prof["default_content_setting_values"] != nil {
			prof["default_content_setting_values"], _ = json.Marshal(defs)
		}
		prefs["profile"], _ = json.Marshal(prof)
	}
	if err = privateJSON(path, prefs); err != nil {
		return preferenceFailure(dataDir, "Browser preferences could not be saved. Check the profile directory permissions.", err, false)
	}
	return nil
}

func (r *Runtime) noteExit(id string, l *launcher.Launcher) {
	if l.PID() > 1 {
		if exists, err := processExists(l.PID()); err == nil && !exists {
			r.markNoResources(id, true)
		}
	}
}

func (r *Runtime) spawn(ctx context.Context, in domain.RuntimeLaunch, policy nativeProfilePolicy, intent launchIntent, proxyServerURL string) (*running, error) {
	display := defaultDisplay()
	if in.Profile.Engine.IsNative() && in.Display == domain.DisplayHeadless {
		if r.hostDisplay != nil {
			display = r.hostDisplay(ctx)
		} else {
			display = hostMainDisplay(ctx)
		}
	}
	return r.spawnWithDisplay(ctx, in, policy, intent, proxyServerURL, display)
}

func (r *Runtime) spawnWithDisplay(ctx context.Context, in domain.RuntimeLaunch, policy nativeProfilePolicy, intent launchIntent, proxyServerURL string, display domain.DisplayConfiguration, displayEnv ...string) (*running, error) {
	var b *rod.Browser
	var l *launcher.Launcher
	var err error
	var transport *coordinatorTransport
	var androidFwd *androidForwardHandle
	if in.Profile.Engine == "fingerprint" {
		b, transport, err = launchWorker(ctx, in, func() { r.markNoResources(in.SessionID, false) })
	} else if in.Profile.Engine == domain.EngineAndroidDevice {
		var wsURL string
		var handle androidForwardHandle
		wsURL, _, handle, err = prepareAndroidDeviceConnection(ctx, in, proxyServerURL)
		if err == nil {
			androidFwd = &handle
			b, transport, err = connectCoordinatedBrowser(wsURL)
			if err != nil {
				handle.close(ctx)
				androidFwd = nil
			}
		}
	} else {
		var bridgeArgs []string
		if in.Profile.Persona != nil && in.Profile.Persona.GPU == domain.GPUBridge {
			bridgeArgs, err = BuildGPUBridgeSwitches(ctx, in)
			if err != nil {
				return nil, failureStage("GPU_BRIDGE_UNAVAILABLE", scrub(err, in.Proxy), "prepare")
			}
		}
		attempts := 1
		if in.Display != domain.DisplayHeadless {
			attempts = 3
		}
		for attempt := 0; attempt < attempts; attempt++ {
			l, err = nativeLauncher(ctx, policy, in, display, proxyServerURL, append(bridgeEnv(in.GPUBridgeToken), displayEnv...)...)
			if err != nil {
				break
			}
			if in.Profile.Engine == domain.EngineChromiumPersona {
				extraArgs, pDigest, pErr := compilePersonaChromiumArgs(r.dataDir, in, policy.LastVersion)
				if pErr != nil {
					err = pErr
					break
				}
				applyRawSwitches(l, extraArgs)
				policy.PersonaDigest = pDigest
			}
			if len(bridgeArgs) > 0 {
				applyRawSwitches(l, bridgeArgs)
			}
			l.Set("aperture-launch-id", intent.Nonce)
			var addr string
			addr, err = l.Launch()
			if l.PID() > 1 {
				r.markNoResources(in.SessionID, false)
			} else if err == nil {
				// Rod skips spawning when an external listener already answers on that port.
				err = errors.New("ephemeral debug port collided before launch")
			}
			if err == nil {
				b, transport, err = connectCoordinatedBrowser(addr)
			}
			if err == nil {
				break
			}
			if l.PID() > 1 {
				l.Kill()
				if runtime.GOOS == "windows" {
					r.retainForStop(&running{input: in, launcher: l})
				} else {
					r.noteExit(in.SessionID, l)
				}
				break
			}
			select {
			case <-ctx.Done():
				err = ctx.Err()
				attempt = attempts
			default:
			}
		}
	}
	if err != nil {
		if coded, ok := err.(*Error); ok && coded.Code != "" {
			return nil, failureStage(coded.Code, scrub(coded, in.Proxy), coded.Stage)
		}
		if coded := hostSpawnFailure(err); coded != nil {
			return nil, coded
		}
		return nil, failureStage("ENGINE_LAUNCH_FAILED", "Chromium could not start. "+scrub(err, in.Proxy), "spawn")
	}
	v, err := b.Version()
	if err != nil {
		if runtime.GOOS == "windows" && l != nil {
			r.retainForStop(&running{input: in, browser: b, launcher: l})
		}
		return nil, failureStage("ENGINE_LAUNCH_FAILED", "Chromium version could not be read.", "cdp_attach")
	}
	s := &running{input: in, browser: b, launcher: l, androidForward: androidFwd, version: v.Product, pages: map[string]*pageState{}, targets: map[proto.TargetTargetID]*coordinatedTarget{}, targetSessions: map[proto.TargetSessionID]*coordinatedTarget{}, classifications: map[proto.TargetTargetID]bool{}, identityReady: make(chan struct{}), bootstrapReady: make(chan struct{}), display: display, geometries: map[proto.TargetTargetID]domain.SessionGeometry{}, coverage: domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}}, metrics: domain.SessionMetrics{MemorySource: "Unavailable; not sampled"}, enginePolicy: policy}
	s.solver = newChallengeSolver(s)
	s.runtime = r
	s.cdpEndpoint = transport.endpoint
	s.sendCDP = transport.socket.send
	s.transportConsoleDrops = &transport.socket.droppedConsole
	transport.mu.Lock()
	transport.owner = s
	transport.mu.Unlock()
	if in.Profile.Engine.IsNative() && l != nil {
		if err = r.saveOwner(in.SessionID, in.DataDir, l.PID()); err != nil {
			return nil, failure("ENGINE_LAUNCH_FAILED", "Native browser ownership could not be recorded.")
		}
		s.ownerSaved = runtime.GOOS != "windows" && l.PID() > 1
		policy.LastVersion = v.Product
		if err = privateJSON(enginePolicyPath(in.DataDir), policy); err != nil {
			s.closeUnpublishedBrowser()
			return nil, failure("ENGINE_POLICY_INVALID", "The launched browser version could not be recorded; the profile is retained.")
		}
	}
	return s, nil
}

// Windows has no Unix ownership record. Retain the actual launcher for
// Launch's deferred Stop and any retry, without exposing an unfinished session.
func (r *Runtime) retainForStop(s *running) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pendingStops == nil {
		r.pendingStops = make(map[string]*running)
	}
	r.pendingStops[s.input.SessionID] = s
}

func (s *running) closeUnpublishedBrowser() {
	if runtime.GOOS == "windows" && s.launcher != nil {
		s.runtime.retainForStop(s)
		return
	}
	if !s.ownerSaved {
		return
	}
	s.terminateOnce.Do(func() {
		closing, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.browser.Context(closing).Close()
	})
}

func (s *running) prepare(ctx context.Context) error {
	in, b := s.input, s.browser
	s.dialogPolicy = in.Dialogs
	var e error
	if in.Purpose != domain.LaunchMaintenance && in.Profile.PageLoading != nil && !shouldUseNativeImageBlock(in.Profile.Engine, in.Profile.PageLoading) {
		var loading *loadingController
		loading, e = newLoadingControllerForSession(in.Profile.PageLoading, in.Proxy != nil, s.runtime.directStaticTransportForSession())
		if e != nil {
			return e
		}
		s.setLoading(loading)
	}
	if err := s.installCoordinator(ctx); err != nil {
		return failure("ENGINE_LAUNCH_FAILED", "Browser identity coordination could not be installed.")
	}
	identity, err := s.probeNativeIdentity(ctx)
	if err != nil {
		return failure("ENGINE_LAUNCH_FAILED", "The browser identity could not be read before configuration.")
	}
	probeInfo, err := (proto.TargetGetTargetInfo{TargetID: identity.probeTargetID}).Call(b.Context(ctx))
	if err != nil {
		return failure("ENGINE_LAUNCH_FAILED", "The profile browser context could not be identified.")
	}
	s.mu.Lock()
	s.browserContextID = probeInfo.TargetInfo.BrowserContextID
	s.mu.Unlock()
	if err = s.enableDownloads(ctx); err != nil {
		return failure("engine_launch_failed", "Private downloads could not be configured before navigation.")
	}
	if in.Display == domain.DisplayHeadless {
		identity.ua = strings.ReplaceAll(identity.ua, "HeadlessChrome/", "Chrome/")
		if identity.metadata != nil {
			for _, brands := range [][]*proto.EmulationUserAgentBrandVersion{identity.metadata.Brands, identity.metadata.FullVersionList} {
				for _, brand := range brands {
					brand.Brand = strings.TrimSpace(strings.ReplaceAll(brand.Brand, "Headless", ""))
				}
			}
		}
	}
	s.identity = identity
	close(s.identityReady)
	state, err := s.openPage(ctx)
	if err != nil {
		var coded *Error
		if errors.As(err, &coded) {
			return err
		}
		return failure("ENGINE_LAUNCH_FAILED", "The profile identity could not be configured before navigation. "+scrub(err, in.Proxy))
	}
	retainedTarget := state.page.TargetID
	closing, stop := context.WithTimeout(ctx, 2*time.Second)
	_, err = (proto.TargetCloseTarget{TargetID: identity.probeTargetID}).Call(b.Context(closing))
	stop()
	if err != nil {
		return failure("ENGINE_LAUNCH_FAILED", "The browser identity probe could not be closed.")
	}
	s.mu.Lock()
	s.active = state.id
	s.mu.Unlock()
	scopedRun := in.Run && len(in.AllowedOrigins) > 0
	if scopedRun || s.worker() {
		// The Docker worker starts with a blank tab even when a separate
		// session page will be opened. Scoped Runs also discard restored pages.
		if err := s.retireRestoredTargets(ctx, retainedTarget, !scopedRun); err != nil {
			var coded *Error
			if errors.As(err, &coded) {
				return err
			}
			message := "The worker's initial blank pages could not be closed. "
			if scopedRun {
				message = "The prior browser pages could not be closed before starting the scoped Run. "
			}
			return failure("ENGINE_LAUNCH_FAILED", message+scrub(err, in.Proxy))
		}
	}
	if len(in.AllowedOrigins) > 0 {
		if e = s.setScope(ctx, in.AllowedOrigins); e != nil {
			var coded interface{ CodeValue() string }
			if !errors.As(e, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") {
				return e
			}
		}
	}
	if in.Purpose == domain.LaunchMaintenance {
		return nil
	}
	if e = s.syncPages(ctx); e != nil {
		var coded *Error
		if errors.As(e, &coded) {
			return e
		}
		return failure("ENGINE_LAUNCH_FAILED", scrub(e, in.Proxy))
	}
	s.mu.Lock()
	empty := len(s.pages) == 0
	s.mu.Unlock()
	if empty {
		if _, err := s.openPage(ctx); err != nil {
			var coded *Error
			if errors.As(err, &coded) {
				return err
			}
			return failure("ENGINE_LAUNCH_FAILED", scrub(err, in.Proxy))
		}
	}
	if in.Profile.StartURL != "" && in.Profile.StartURL != "about:blank" {
		u, err := navigationURL(in.Profile.StartURL)
		if err == nil {
			u = s.browserURL(u)
			p, err := s.current("")
			if err == nil {
				err = s.allowsURL(u)
			}
			if err == nil {
				err = p.page.Context(ctx).Navigate(u)
			}
			if err == nil {
				err = s.waitStartupDocument(ctx, p)
			}
		}
		if err != nil {
			code := "ENGINE_LAUNCH_FAILED"
			if in.Proxy != nil {
				code = "PROXY_ERROR"
			}
			return failure(code, scrub(err, in.Proxy))
		}
	}
	if err := s.verifyScope(ctx); err != nil {
		var coded interface{ CodeValue() string }
		if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") {
			return err
		}
		if s.input.OnScopeViolation == nil {
			return err
		}
		var source interface{ ScopeDiagnosticValue() domain.ScopeDiagnostic }
		var diagnostic domain.ScopeDiagnostic
		if errors.As(err, &source) {
			diagnostic = source.ScopeDiagnosticValue()
		}
		if err := s.input.OnScopeViolation(diagnostic); err != nil {
			return err
		}
	}
	return nil
}

// hostSpawnFailure names the Linux setup problems that Chrome only reports on
// stderr. The output itself can contain private paths and stays unpublished.
func hostSpawnFailure(err error) error {
	output := err.Error()
	switch {
	case strings.Contains(output, "No usable sandbox"), strings.Contains(output, "without --no-sandbox"):
		return failureStage("SANDBOX_UNAVAILABLE", "This system blocks Chrome's sandbox. Install regular Google Chrome from its Linux package and run Aperture as an ordinary user.", "spawn")
	case strings.Contains(output, "error while loading shared libraries"):
		return failureStage("BROWSER_LIBRARIES_MISSING", "Chrome is missing system libraries. Install regular Google Chrome from its Linux package, which adds them.", "spawn")
	}
	return nil
}

func reserveFreeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if port <= 0 {
		return 0, errors.New("reserved ephemeral debug port is invalid")
	}
	return port, nil
}

// Start from an empty switch map. Rod's automation preset disables browser
// protections and substitutes the macOS keychain; it is not our launch policy.
func bridgeEnv(token string) []string {
	if token == "" {
		return nil
	}
	return []string{"APERTURE_CANVAS_BRIDGE_TOKEN=" + token}
}

func nativeLauncher(ctx context.Context, policy nativeProfilePolicy, in domain.RuntimeLaunch, hostDisplay domain.DisplayConfiguration, proxyServerURL string, extraEnv ...string) (*launcher.Launcher, error) {
	l := launcher.New().Context(ctx)
	l.Flags = map[flags.Flag][]string{}
	display := in.Display
	debugPort := 0
	if display != domain.DisplayHeadless {
		port, err := reserveFreeLoopbackPort()
		if err != nil {
			return nil, err
		}
		debugPort = port
	}
	l.Bin(policy.Executable).UserDataDir(in.DataDir).RemoteDebuggingPort(debugPort).Headless(display == domain.DisplayHeadless).
		Set("remote-debugging-address", "127.0.0.1").Set("no-first-run").Set("no-default-browser-check").Set("no-startup-window")
	macBackground := runtime.GOOS == "darwin" && display == domain.DisplayBackground
	if macBackground {
		// A covered Mac window can stop painting after navigation. Chrome
		// then acknowledges pointer commands without delivering the press.
		// Keep background windows rendering without bringing them forward.
		l.Set("disable-backgrounding-occluded-windows")
	}
	if in.Profile.Engine == "chromium" && (display == domain.DisplayHeadless || macBackground && policy.Family == "regular") {
		// The suggestions share an extra whole-page reader. Link prediction
		// adds per-link work after layout. Only regular Chrome was measured
		// in background mode. Keep testing and custom window settings intact.
		l.Set("disable-features", "ContextualCueing,GlicZeroStateSuggestions,NavigationPredictor")
	}
	if display == domain.DisplayHeadless {
		// Headless forces EnableAutomationControlled in Chromium; disable the
		// blink flag only here because headed windows display bad-flag infobars.
		l.Set("disable-blink-features", "AutomationControlled")
	}
	if in.Profile.Viewport.Width > 0 && in.Profile.Viewport.Height > 0 {
		l.Set("window-size", strconv.Itoa(in.Profile.Viewport.Width)+","+strconv.Itoa(in.Profile.Viewport.Height))
	}
	if display == domain.DisplayHeadless && !domain.EngineOwnsField(in.Profile.Engine, domain.FieldScreenMetrics) {
		l.Set("screen-info", screenInfo(hostDisplay))
	}
	applyHostSwitches(l, display)
	env := []string{}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "TZ=") {
			env = append(env, v)
		}
	}
	env = append(env, "TZ="+in.Profile.Timezone)
	env = append(env, extraEnv...)
	l.Env(env...)
	if policy.KeychainMode == "legacy-mock" {
		l.Set("use-mock-keychain")
	}
	if in.Profile.Locale != "" {
		l.Set("lang", in.Profile.Locale).Set("accept-lang", in.Profile.Locale)
	}
	if proxyServerURL != "" {
		l.Proxy(proxyServerURL).Set("proxy-bypass-list", "<-loopback>")
	}
	if len(in.ExtensionDirs) > 0 && in.Profile.Engine != domain.EngineAndroidDevice {
		joined := strings.Join(in.ExtensionDirs, ",")
		l.Set("disable-extensions-except", joined).Set("load-extension", joined)
	}
	return l, nil
}

func applyRawSwitches(l *launcher.Launcher, args []string) {
	for _, raw := range args {
		trimmed := strings.TrimPrefix(raw, "--")
		if trimmed == "" {
			continue
		}
		if key, val, ok := strings.Cut(trimmed, "="); ok {
			l.Set(flags.Flag(key), val)
		} else {
			l.Set(flags.Flag(trimmed))
		}
	}
}
