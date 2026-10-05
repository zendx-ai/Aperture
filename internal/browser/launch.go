package browser

import (
	"aperture/internal/domain"
	"context"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/launcher/flags"
	"github.com/go-rod/rod/lib/proto"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func validateProxy(p *domain.ProxyConfig) error {
	if p == nil {
		return nil
	}
	u, e := url.Parse(p.Server)
	if e != nil || u.Hostname() == "" {
		return failure("PROXY_ERROR", "Proxy server must include http://, https://, or socks5:// and a valid host.")
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return failure("PROXY_ERROR", "Use a supported proxy URL; supply credentials separately.")
	}
	if u.Scheme == "socks5" && (p.Username != "" || p.Password != "") {
		return failure("PROXY_ERROR", "Authenticated SOCKS5 is unsupported.")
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
	policy, err := r.resolvePolicy(ctx, in)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	intent, err := r.beginLaunch(in.SessionID, string(in.Profile.Engine), in.DataDir, policy.Executable, in.UploadDir)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	ready := false
	defer func() {
		if !ready {
			cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = r.Stop(cleanup, in.SessionID)
		}
	}()
	s, err := r.spawn(ctx, in, policy, intent)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	if err = s.prepare(ctx); err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	r.mu.Lock()
	r.sessions[in.SessionID] = s
	delete(r.stopped, in.SessionID)
	if in.Profile.Engine == "chromium" {
		r.nativeVersion = s.version
	}
	r.mu.Unlock()
	info, err := r.Info(ctx, in.SessionID)
	ready = err == nil
	return info, err
}

func (r *Runtime) admitLaunch(in domain.RuntimeLaunch) (domain.RuntimeLaunch, error) {
	if !in.Profile.Engine.Valid() {
		return in, failure("ENGINE_UNAVAILABLE", "Select a supported browser engine.")
	}
	// Nothing is spawned for any engine until launch intent is journaled, so a
	// rejection before that point must not leave cleanup requiring ownership proof.
	r.markNoResources(in.SessionID, true)
	if e := validateProxy(in.Proxy); e != nil {
		return in, e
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
	if r.sessions[in.SessionID] != nil {
		r.mu.Unlock()
		return in, failure("SESSION_EXISTS", "This session is already running.")
	}
	for _, s := range r.sessions {
		if s.input.DataDir == in.DataDir {
			r.mu.Unlock()
			return in, failure("PROFILE_BUSY", "This profile has an owned browser or unresolved cleanup.")
		}
	}
	r.mu.Unlock()
	if e := os.MkdirAll(in.DataDir, 0700); e != nil {
		return in, e
	}
	return in, nil
}

func (r *Runtime) noteExit(id string, l *launcher.Launcher) {
	if l.PID() > 1 {
		if exists, err := processExists(l.PID()); err == nil && !exists {
			r.markNoResources(id, true)
		}
	}
}

func (r *Runtime) spawn(ctx context.Context, in domain.RuntimeLaunch, policy nativeProfilePolicy, intent launchIntent) (*running, error) {
	var b *rod.Browser
	var l *launcher.Launcher
	var err error
	if in.Profile.Engine == "fingerprint" {
		b, err = launchWorker(ctx, in, func() { r.markNoResources(in.SessionID, false) })
	} else {
		l = nativeLauncher(ctx, policy, in)
		l.Set("aperture-launch-id", intent.Nonce)
		var addr string
		addr, err = l.Launch()
		if l.PID() > 1 {
			r.markNoResources(in.SessionID, false)
		}
		if err == nil {
			b = rod.New().NoDefaultDevice().ControlURL(addr)
			err = b.Connect()
		}
		if err != nil {
			l.Kill()
			r.noteExit(in.SessionID, l)
		}
	}
	if err != nil {
		return nil, failure("ENGINE_LAUNCH_FAILED", "Chromium could not start. "+scrub(err, in.Proxy))
	}
	v, err := b.Version()
	if err != nil {
		return nil, failure("ENGINE_LAUNCH_FAILED", "Chromium version could not be read.")
	}
	s := &running{input: in, browser: b, launcher: l, version: v.Product, pages: map[string]*pageState{}, attaching: map[proto.TargetTargetID]*attachFlight{}, metrics: domain.SessionMetrics{MemorySource: "Unavailable; not sampled"}, enginePolicy: policy}
	if in.Profile.Engine.IsNative() {
		if err = r.saveOwner(in.SessionID, in.DataDir, l.PID()); err != nil {
			return nil, failure("ENGINE_LAUNCH_FAILED", "Native browser ownership could not be recorded.")
		}
		s.ownerSaved = runtime.GOOS != "windows" && l.PID() > 1
		policy.LastVersion = v.Product
		if err = privateJSON(enginePolicyPath(in.DataDir), policy); err != nil {
			return nil, failure("ENGINE_POLICY_INVALID", "The launched browser version could not be recorded; the profile is retained.")
		}
	}
	return s, nil
}

func (s *running) prepare(ctx context.Context) error {
	in, b := s.input, s.browser
	var e error
	var retainedTarget proto.TargetTargetID
	if len(in.AllowedOrigins) > 0 {
		// Keep the Run page alive before closing the locale probe or prior
		// pages. A headed browser must never lose its last page during setup.
		created, err := (proto.TargetCreateTarget{URL: "about:blank"}).Call(b.Context(ctx))
		if err != nil {
			return failure("ENGINE_LAUNCH_FAILED", "The scoped browser page could not be created. "+scrub(err, in.Proxy))
		}
		retainedTarget = created.TargetID
	}
	if in.Profile.Engine.IsNative() && in.Profile.Locale != "" {
		identity, probeErr := probeNativeIdentity(ctx, b)
		if probeErr != nil {
			return failure("ENGINE_LAUNCH_FAILED", "Native browser locale setup could not preserve its identity. "+scrub(probeErr, in.Proxy))
		}
		s.identity = identity
	}
	if len(in.AllowedOrigins) > 0 {
		// Restored tabs belong to a previous browsing context. A Run always
		// begins with a fresh target and accepts only its declared origins.
		if err := s.retireRestoredTargets(ctx, retainedTarget); err != nil {
			return failure("ENGINE_LAUNCH_FAILED", "The prior browser pages could not be closed before starting the scoped Run. "+scrub(err, in.Proxy))
		}
		if e = s.setScope(ctx, in.AllowedOrigins); e != nil {
			return e
		}
	}
	if e = s.syncPages(ctx); e != nil {
		return failure("ENGINE_LAUNCH_FAILED", scrub(e, in.Proxy))
	}
	s.mu.Lock()
	empty := len(s.pages) == 0
	s.mu.Unlock()
	if empty {
		if _, err := s.openPage(ctx); err != nil {
			return failure("ENGINE_LAUNCH_FAILED", scrub(err, in.Proxy))
		}
	}
	if in.Profile.StartURL != "" && in.Profile.StartURL != "about:blank" {
		u, err := navigationURL(in.Profile.StartURL)
		if err == nil {
			u = s.browserURL(u)
			p, _ := s.current("")
			err = s.allowsURL(u)
			if err == nil {
				err = p.page.Context(ctx).Navigate(u)
			}
			if err == nil {
				err = p.page.Context(ctx).Timeout(30 * time.Second).WaitLoad()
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
	return nil
}

// Start from an empty switch map. Rod's automation preset disables browser
// protections and substitutes the macOS keychain; it is not our launch policy.
func nativeLauncher(ctx context.Context, policy nativeProfilePolicy, in domain.RuntimeLaunch) *launcher.Launcher {
	l := launcher.New().Context(ctx)
	l.Flags = map[flags.Flag][]string{}
	l.Bin(policy.Executable).UserDataDir(in.DataDir).RemoteDebuggingPort(0).Headless(in.Headless).
		Set("remote-debugging-address", "127.0.0.1").Set("no-first-run").Set("no-default-browser-check").Set("no-startup-window")
	if policy.KeychainMode == "legacy-mock" {
		l.Set("use-mock-keychain")
	}
	if in.Profile.Locale != "" {
		l.Set("lang", in.Profile.Locale).Set("accept-lang", in.Profile.Locale)
	}
	if in.Proxy != nil {
		l.Proxy(in.Proxy.Server).Set("proxy-bypass-list", "<-loopback>")
	}
	if policy.Family == "native-fingerprint" {
		l.Set("aperture-canvas-text-seed", strconv.Itoa(in.Profile.Seed))
	}
	return l
}
