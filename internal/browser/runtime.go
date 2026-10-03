package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// Error keeps browser failures recognizable at the workspace command boundary.
type Error struct{ Code, Message string }

func (e *Error) Error() string           { return e.Message }
func (e *Error) CodeValue() string       { return e.Code }
func (e *Error) MessageValue() string    { return e.Message }
func failure(code, message string) error { return &Error{code, message} }

type pageState struct {
	id        string
	page      *rod.Page
	revision  int
	refs      map[string]*rod.Element
	mu        sync.Mutex
	cursor    point
	configErr error
}
type running struct {
	input      domain.RuntimeLaunch
	browser    *rod.Browser
	launcher   *launcher.Launcher
	version    string
	pages      map[string]*pageState
	active     string
	metrics    domain.SessionMetrics
	lastMemory time.Time
	recorder   *recorder
	recorded   []domain.RuntimeArtifact
	ownerSaved bool
	stopping   bool
	mu         sync.Mutex
}
type Runtime struct {
	mu             sync.Mutex
	sessions       map[string]*running
	stopped        map[string]bool
	ownerDir       string
	dataDir        string
	nativeVersion  string
	availabilityMu sync.Mutex
	availabilityAt time.Time
	availability   availability
}

func New(dataDir string) *Runtime {
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "aperture-runtime")
	}
	return &Runtime{sessions: map[string]*running{}, stopped: map[string]bool{}, ownerDir: filepath.Join(dataDir, "runtime-owners"), dataDir: dataDir}
}
func NewRuntime(dataDir string) *Runtime { return New(dataDir) }

var _ domain.BrowserRuntime = (*Runtime)(nil)

func (r *Runtime) nativeExecutables() []string {
	paths := []string{os.Getenv("APERTURE_CHROMIUM_PATH"), nativeBrowserPath(r.dataDir), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium", "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"}
	if p, ok := launcher.LookPath(); ok {
		paths = append(paths, p)
	}
	seen := map[string]bool{}
	out := []string{}
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if s, e := os.Stat(p); e == nil && !s.IsDir() {
			out = append(out, p)
		}
	}
	return out
}
func (r *Runtime) Engines(ctx context.Context) ([]domain.EngineStatus, error) {
	native := r.nativeExecutables()
	worker := r.workerAvailability(ctx)
	capture := []string{"screenshots"}
	if recordingAvailable() {
		capture = append(capture, "recording")
	}
	capNative := append([]string{"persistent-profile", "native-host-identity", "proxy", "locale", "timezone"}, capture...)
	capWorker := append([]string{"persistent-profile", "seeded-identity", "linux-worker", "software-webgl", "canvas-spoofing-disabled", "proxy", "locale", "timezone"}, capture...)
	var nativeVersion *string
	if r.nativeVersion != "" {
		nativeVersion = &r.nativeVersion
	}
	workerVersion := "150.0.7871.186"
	var workerV *string
	if worker.available {
		workerV = &workerVersion
	}
	status := []domain.EngineStatus{{ID: "chromium", Name: "Native Chromium", Available: len(native) > 0, Version: nativeVersion, Description: "A native browser with persistent state and the host rendering identity. No seed-based fingerprint spoofing.", Capabilities: capNative}, {ID: "fingerprint", Name: "Fingerprint Chromium · Linux worker", Available: worker.available, Version: workerV, Description: "Experimental seed-based Linux browser. Canvas spoofing is disabled; WebGL uses fixed software rendering.", Reason: worker.reason, Capabilities: capWorker}}
	if len(native) == 0 {
		status[0].Reason = "Run aperture setup-browser, install Google Chrome, or set APERTURE_CHROMIUM_PATH."
	}
	return status, nil
}

func (r *Runtime) workerAvailability(ctx context.Context) availability {
	r.availabilityMu.Lock()
	defer r.availabilityMu.Unlock()
	if time.Since(r.availabilityAt) < 10*time.Second {
		return r.availability
	}
	result := fingerprintAvailability(ctx)
	if ctx.Err() == nil {
		r.availability = result
		r.availabilityAt = time.Now()
	}
	return result
}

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
func publicURL(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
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
		u.Host = "host.docker.internal" + portSuffix(u)
	}
	return u.String()
}
func portSuffix(u *url.URL) string {
	if p := u.Port(); p != "" {
		return ":" + p
	}
	return ""
}
func scrub(err error, p *domain.ProxyConfig) string {
	if err == nil {
		return ""
	}
	msg := strings.Split(err.Error(), "\n")[0]
	if p != nil {
		for _, s := range []string{p.Username, p.Password} {
			if s != "" {
				msg = strings.ReplaceAll(msg, s, "[redacted]")
			}
		}
	}
	if len(msg) > 220 {
		msg = msg[:220]
	}
	return msg
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (r *Runtime) get(id string) (*running, error) {
	r.mu.Lock()
	s := r.sessions[id]
	r.mu.Unlock()
	if s == nil {
		return nil, failure("SESSION_CLOSED", "This browser session has closed. Start the saved profile again.")
	}
	return s, nil
}
func (s *running) current(id string) (*pageState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		id = s.active
	}
	p := s.pages[id]
	if p == nil {
		return nil, failure("PAGE_CLOSED", "The selected page is no longer open. Select another page.")
	}
	return p, nil
}
func (s *running) addPage(p *rod.Page) *pageState {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.pages {
		if v.page.TargetID == p.TargetID {
			return v
		}
	}
	state := &pageState{id: randomID(), page: p, revision: 1, refs: map[string]*rod.Element{}}
	state.configErr = configurePage(p, s.input)
	s.pages[state.id] = state
	if s.active == "" {
		s.active = state.id
	}
	waitPage := p.EachEvent(func(e *proto.PageFrameNavigated) {
		if e.Frame.ParentID == "" {
			state.mu.Lock()
			state.revision++
			for _, v := range state.refs {
				_ = v.Release()
			}
			state.refs = map[string]*rod.Element{}
			state.mu.Unlock()
		}
	}, func(e *proto.NetworkRequestWillBeSent) { s.mu.Lock(); s.metrics.Requests++; s.mu.Unlock() }, func(e *proto.NetworkLoadingFailed) { s.mu.Lock(); s.metrics.FailedRequests++; s.mu.Unlock() }, func(e *proto.NetworkLoadingFinished) {
		s.mu.Lock()
		s.metrics.ResponseBytes += int64(e.EncodedDataLength)
		s.mu.Unlock()
	})
	go waitPage()
	if proxy := s.input.Proxy; proxy != nil && (proxy.Username != "" || proxy.Password != "") {
		attempts := map[proto.FetchRequestID]bool{}
		waitAuth := p.EachEvent(func(e *proto.FetchRequestPaused) { _ = (proto.FetchContinueRequest{RequestID: e.RequestID}).Call(p) }, func(e *proto.FetchAuthRequired) {
			response := proto.FetchAuthChallengeResponseResponseDefault
			if e.AuthChallenge != nil && e.AuthChallenge.Source == proto.FetchAuthChallengeSourceProxy {
				if attempts[e.RequestID] {
					response = proto.FetchAuthChallengeResponseResponseCancelAuth
				} else {
					response = proto.FetchAuthChallengeResponseResponseProvideCredentials
					attempts[e.RequestID] = true
				}
			}
			_ = (proto.FetchContinueWithAuth{RequestID: e.RequestID, AuthChallengeResponse: &proto.FetchAuthChallengeResponse{Response: response, Username: proxy.Username, Password: proxy.Password}}).Call(p)
		})
		go waitAuth()
	}
	return state
}
func (s *running) syncPages() error {
	pages, e := s.browser.Pages()
	if e != nil {
		return e
	}
	seen := map[proto.TargetTargetID]bool{}
	for _, p := range pages {
		seen[p.TargetID] = true
		state := s.addPage(p)
		if state.configErr != nil {
			return state.configErr
		}
	}
	s.mu.Lock()
	for id, p := range s.pages {
		if !seen[p.page.TargetID] {
			delete(s.pages, id)
			if s.active == id {
				s.active = ""
			}
		}
	}
	if s.active == "" {
		for id := range s.pages {
			s.active = id
			break
		}
	}
	s.mu.Unlock()
	return nil
}

func (r *Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	if e := validateProxy(in.Proxy); e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	for _, dir := range []string{in.DataDir, in.ArtifactDir, in.UploadDir} {
		if dir == "" {
			return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", "A private browser directory is required.")
		}
	}
	abs, e := filepath.Abs(in.DataDir)
	if e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	in.DataDir = abs
	r.mu.Lock()
	if r.sessions[in.SessionID] != nil {
		r.mu.Unlock()
		return domain.RuntimeSessionInfo{}, failure("SESSION_EXISTS", "This session is already running.")
	}
	for _, s := range r.sessions {
		if s.input.DataDir == in.DataDir {
			r.mu.Unlock()
			return domain.RuntimeSessionInfo{}, failure("PROFILE_BUSY", "This profile has an owned browser or unresolved cleanup.")
		}
	}
	r.mu.Unlock()
	if e := os.MkdirAll(in.DataDir, 0700); e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	var b *rod.Browser
	var l *launcher.Launcher
	if in.Profile.Engine == "fingerprint" {
		b, e = launchWorker(ctx, in)
	} else {
		paths := r.nativeExecutables()
		if len(paths) == 0 {
			return domain.RuntimeSessionInfo{}, failure("ENGINE_UNAVAILABLE", "Run aperture setup-browser or install Google Chrome.")
		}
		var last error
		for _, path := range paths {
			l = launcher.New().Bin(path).UserDataDir(in.DataDir).Headless(in.Headless).Leakless(false).Set("no-default-browser-check").Set("disable-background-networking").Delete("enable-automation")
			if in.Proxy != nil {
				l.Proxy(strings.TrimSuffix(in.Proxy.Server, "/"))
				l.Set("proxy-bypass-list", "<-loopback>")
			}
			var addr string
			addr, last = l.Launch()
			if last == nil {
				b = rod.New().ControlURL(addr)
				last = b.Connect()
				if last == nil {
					break
				}
			}
			if l != nil {
				l.Kill()
			}
		}
		e = last
	}
	if e != nil {
		return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", "Chromium could not start. "+scrub(e, in.Proxy))
	}
	v, e := b.Version()
	if e != nil {
		_ = b.Close()
		return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", "Chromium version could not be read.")
	}
	s := &running{input: in, browser: b, launcher: l, version: v.Product, pages: map[string]*pageState{}, metrics: domain.SessionMetrics{MemorySource: "Unavailable; not sampled"}}
	r.mu.Lock()
	r.sessions[in.SessionID] = s
	delete(r.stopped, in.SessionID)
	if in.Profile.Engine == "chromium" {
		r.nativeVersion = s.version
	}
	r.mu.Unlock()
	if in.Profile.Engine == "chromium" && l != nil {
		if e = r.saveOwner(in.SessionID, in.DataDir, l.PID()); e != nil {
			_ = b.Close()
			r.mu.Lock()
			delete(r.sessions, in.SessionID)
			r.mu.Unlock()
			return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", "Native browser ownership could not be recorded.")
		}
		s.ownerSaved = runtime.GOOS != "windows" && l.PID() > 1
	}
	if e = s.syncPages(); e != nil {
		_, _ = r.Stop(ctx, in.SessionID)
		return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", scrub(e, in.Proxy))
	}
	s.mu.Lock()
	empty := len(s.pages) == 0
	s.mu.Unlock()
	if empty {
		p, err := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
		if err != nil {
			_, _ = r.Stop(ctx, in.SessionID)
			return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", scrub(err, in.Proxy))
		}
		state := s.addPage(p)
		if state.configErr != nil {
			_, _ = r.Stop(ctx, in.SessionID)
			return domain.RuntimeSessionInfo{}, failure("ENGINE_LAUNCH_FAILED", scrub(state.configErr, in.Proxy))
		}
	}
	if in.Profile.StartURL != "" && in.Profile.StartURL != "about:blank" {
		u, err := navigationURL(in.Profile.StartURL)
		if err == nil {
			if in.Profile.Engine == "fingerprint" {
				u = workerURL(u)
			}
			p, _ := s.current("")
			err = p.page.Context(ctx).Navigate(u)
			if err == nil {
				err = p.page.Context(ctx).Timeout(30 * time.Second).WaitLoad()
			}
		}
		if err != nil {
			_, _ = r.Stop(ctx, in.SessionID)
			code := "ENGINE_LAUNCH_FAILED"
			if in.Proxy != nil {
				code = "PROXY_ERROR"
			}
			return domain.RuntimeSessionInfo{}, failure(code, scrub(err, in.Proxy))
		}
	}
	return r.Info(ctx, in.SessionID)
}

func (r *Runtime) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	if e = s.syncPages(); e != nil {
		return domain.RuntimeSessionInfo{}, failure("SESSION_CLOSED", "The browser is unavailable. Retry stop to confirm cleanup.")
	}
	s.mu.Lock()
	list := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		list = append(list, p)
	}
	active := s.active
	metrics := s.metrics
	recording := s.recorder != nil && s.recorder.active.Load()
	sample := time.Since(s.lastMemory) > 5*time.Second
	if sample {
		s.lastMemory = time.Now()
	}
	s.mu.Unlock()
	pages := make([]domain.PageInfo, 0, len(list))
	for _, p := range list {
		info, err := p.page.Context(ctx).Info()
		if err == nil {
			pages = append(pages, domain.PageInfo{ID: p.id, URL: publicURL(info.URL), Title: info.Title})
		}
	}
	if sample {
		if s.input.Profile.Engine == "fingerprint" {
			metrics.MemoryMB = workerMemory(ctx, id)
			metrics.MemorySource = "Docker container memory; includes browser and display helpers"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Docker memory unavailable"
			}
		} else {
			metrics.MemoryMB = nativeMemory(s.browser)
			metrics.MemorySource = "Browser process RSS sum; shared pages may be counted more than once"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Native browser memory unavailable"
			}
		}
		s.mu.Lock()
		s.metrics.MemoryMB = metrics.MemoryMB
		s.metrics.MemorySource = metrics.MemorySource
		s.mu.Unlock()
	}
	var pageID *string
	if active != "" {
		pageID = &active
	}
	return domain.RuntimeSessionInfo{Version: s.version, Pages: pages, ActivePageID: pageID, Metrics: metrics, Recording: recording}, nil
}
func nativeMemory(b *rod.Browser) *float64 {
	if b == nil || runtime.GOOS == "windows" {
		return nil
	}
	info, e := (proto.SystemInfoGetProcessInfo{}).Call(b)
	if e != nil {
		return nil
	}
	pids := []string{}
	for _, process := range info.ProcessInfo {
		if process.ID > 1 {
			pids = append(pids, strconv.Itoa(process.ID))
		}
	}
	if len(pids) == 0 {
		return nil
	}
	out, e := exec.Command("ps", "-o", "rss=", "-p", strings.Join(pids, ",")).Output()
	if e != nil {
		return nil
	}
	n := 0.0
	for _, value := range strings.Fields(string(out)) {
		parsed, err := strconv.ParseFloat(value, 64)
		if err == nil {
			n += parsed
		}
	}
	if n <= 0 {
		return nil
	}
	v := math.Round(n/1024*100) / 100
	return &v
}

func (r *Runtime) Stop(ctx context.Context, id string) ([]domain.RuntimeArtifact, error) {
	r.mu.Lock()
	s := r.sessions[id]
	stopped := r.stopped[id]
	r.mu.Unlock()
	if s == nil {
		if stopped {
			return []domain.RuntimeArtifact{}, nil
		}
		if e := r.cleanupOwner(id); e != nil {
			return nil, e
		}
		if e := cleanupWorker(ctx, id); e != nil {
			return nil, e
		}
		r.mu.Lock()
		r.stopped[id] = true
		r.mu.Unlock()
		return []domain.RuntimeArtifact{}, nil
	}
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return nil, failure("CLEANUP_UNCONFIRMED", "Browser cleanup is in progress; retry stop.")
	}
	s.stopping = true
	rec := s.recorder
	s.mu.Unlock()
	if rec != nil {
		if artifact, err := rec.stop(); err == nil && artifact != nil {
			s.mu.Lock()
			s.recorded = append(s.recorded, *artifact)
			s.recorder = nil
			s.mu.Unlock()
		}
	}
	var e error
	if s.input.Profile.Engine == "fingerprint" {
		_ = s.browser.Close()
		e = cleanupWorker(ctx, id)
	} else {
		e = s.browser.Close()
		if s.ownerSaved {
			if ownerErr := r.cleanupOwner(id); ownerErr == nil {
				e = nil
			} else {
				e = ownerErr
			}
		}
	}
	if e != nil {
		s.mu.Lock()
		s.stopping = false
		s.mu.Unlock()
		var coded *Error
		if errors.As(e, &coded) {
			return nil, coded
		}
		return nil, failure("CLEANUP_UNCONFIRMED", "Browser termination could not be confirmed. Ownership is retained; retry stop.")
	}
	r.mu.Lock()
	delete(r.sessions, id)
	r.stopped[id] = true
	r.mu.Unlock()
	s.mu.Lock()
	artifacts := append([]domain.RuntimeArtifact{}, s.recorded...)
	s.mu.Unlock()
	return artifacts, nil
}
func (r *Runtime) Close() error {
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id := range r.sessions {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	var errs []error
	for _, id := range ids {
		if _, e := r.Stop(context.Background(), id); e != nil {
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}

func evalJSON(ctx context.Context, p *rod.Page, script string, args []any, out any) error {
	v, e := p.Context(ctx).Eval(script, args...)
	if e != nil {
		return e
	}
	return v.Value.Unmarshal(out)
}
func hashString(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func decodeJSON(v any) string    { b, _ := json.Marshal(v); return string(b) }
func checkContext(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return failure("ACTION_CANCELLED", "Browser input was cancelled. Inspect the page before retrying a consequential action.")
	}
	return nil
}
func wrapAction(err error, p *domain.ProxyConfig) error {
	if err == nil {
		return nil
	}
	var coded *Error
	if errors.As(err, &coded) {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return failure("ACTION_CANCELLED", "Browser input was cancelled.")
	}
	code := "BROWSER_ACTION_FAILED"
	if strings.Contains(strings.ToUpper(err.Error()), "PROXY") || strings.Contains(err.Error(), "407") {
		code = "PROXY_ERROR"
	}
	return failure(code, scrub(err, p))
}
func bounded(n, min, max int) int {
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}
func (r *Runtime) saveOwner(id, dir string, pid int) error {
	if pid <= 1 || runtime.GOOS == "windows" {
		return nil
	}
	if e := os.MkdirAll(r.ownerDir, 0700); e != nil {
		return e
	}
	started, command, e := processIdentity(pid)
	if e != nil || !strings.Contains(command, "--user-data-dir="+dir) {
		return failure("CLEANUP_UNCONFIRMED", "Native browser process identity could not be confirmed.")
	}
	data := map[string]any{"sessionId": id, "profileDirectory": dir, "pid": pid, "started": started}
	b, _ := json.Marshal(data)
	return os.WriteFile(filepath.Join(r.ownerDir, hashString(id)+".json"), b, 0600)
}
func (r *Runtime) cleanupOwner(id string) error {
	path := filepath.Join(r.ownerDir, hashString(id)+".json")
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return failure("CLEANUP_UNCONFIRMED", "Native ownership record could not be read.")
	}
	var owner struct {
		SessionID        string `json:"sessionId"`
		ProfileDirectory string `json:"profileDirectory"`
		PID              int    `json:"pid"`
		Started          string `json:"started"`
	}
	if json.Unmarshal(b, &owner) != nil || owner.SessionID != id || owner.PID <= 1 || owner.Started == "" {
		return failure("CLEANUP_UNCONFIRMED", "Native ownership record is invalid.")
	}
	started, command, e := processIdentity(owner.PID)
	if e == nil && started == owner.Started && strings.Contains(command, "--user-data-dir="+owner.ProfileDirectory) {
		_ = exec.Command("kill", "-TERM", strconv.Itoa(owner.PID)).Run()
		for i := 0; i < 30; i++ {
			if current, _, err := processIdentity(owner.PID); err != nil || current != owner.Started {
				e = err
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if current, _, err := processIdentity(owner.PID); err == nil && current == owner.Started {
			return failure("CLEANUP_UNCONFIRMED", "Native browser still exists after termination.")
		}
	}
	return os.Remove(path)
}
func processIdentity(pid int) (string, string, error) {
	started, e := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=").Output()
	if e != nil {
		return "", "", e
	}
	command, e := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if e != nil {
		return "", "", e
	}
	return strings.TrimSpace(string(started)), strings.TrimSpace(string(command)), nil
}
func randomID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	v := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", v[:8], v[8:12], v[12:16], v[16:20], v[20:])
}
