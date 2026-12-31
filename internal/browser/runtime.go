package browser

import (
	"aperture/internal/domain"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Error keeps browser failures recognizable at the workspace command boundary.
type Error struct{ Code, Message, Stage string }

func (e *Error) StageValue() string { return e.Stage }
func failureStage(code, message, stage string) error {
	return &Error{Code: code, Message: message, Stage: stage}
}

func (e *Error) Error() string { return e.Message }

func (e *Error) CodeValue() string { return e.Code }

func (e *Error) MessageValue() string { return e.Message }

func failure(code, message string) error { return &Error{code, message, ""} }

type dispatchContextKey struct{}
type dispatchState struct {
	attempted bool
	stopPage  *pageState
	review    *controlReview
}
type dispatchError struct {
	error
	dispatched bool
}

func (e *dispatchError) Unwrap() error         { return e.error }
func (e *dispatchError) DispatchedValue() bool { return e.dispatched }

func (e *dispatchError) CodeValue() string {
	var coded interface{ CodeValue() string }
	if errors.As(e.error, &coded) {
		return coded.CodeValue()
	}
	return "BROWSER_ACTION_FAILED"
}

func (e *dispatchError) MessageValue() string {
	var coded interface{ MessageValue() string }
	if errors.As(e.error, &coded) {
		return coded.MessageValue()
	}
	return e.error.Error()
}

func markDispatch(ctx context.Context) error {
	if err := checkExpectedDispatch(ctx); err != nil {
		return err
	}
	if state, ok := ctx.Value(dispatchContextKey{}).(*dispatchState); ok {
		if state.review != nil {
			if err := state.review.check(ctx, true); err != nil {
				return err
			}
		}
		state.attempted = true
	}
	return nil
}

type Runtime struct {
	publicReads      publicCache
	downloadsMu      sync.Mutex
	downloads        map[string]*trackedDownload
	hostDisplay      func(context.Context) domain.DisplayConfiguration
	processInspector func(context.Context) ([]processCommand, error)
	mu               sync.Mutex
	controllers      map[string]string
	dialogTotals     map[string]int
	dialogFaults     map[string]bool
	sessions         map[string]*running
	// Failed launches with a live handle stay private to Stop and Close.
	pendingStops      map[string]*running
	stopped           map[string]bool
	launchNoResources map[string]bool
	ownerDir          string
	dataDir           string
	nativeVersion     string
	nativeVersionPath string
	availabilityMu    sync.Mutex
	availabilityAt    time.Time
	availability      availability
	availabilityKnown bool
	availabilityProbe chan struct{}
	androidProbe      cachedAvailabilityProbe
	runtimeCtx        context.Context
	runtimeCancel     context.CancelFunc
	nativeDiscoveryMu sync.Mutex
	nativeDiscovery   nativeDiscovery
	bundleVersion     bundleVersionCache
	// challengeTestOrigins lets loopback integration fixtures exercise the
	// same solver path without allowing arbitrary production origins.
	challengeTestOrigins  map[string]bool
	directStaticTransport *http.Transport
	// directStaticDial lets loopback integration tests intercept direct static
	// fetches without relaxing the public-IP-only production dialer.
	directStaticDial func(context.Context, string, string) (net.Conn, error)
}

func New(dataDir string) *Runtime {
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "aperture-runtime")
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &Runtime{sessions: map[string]*running{}, stopped: map[string]bool{}, launchNoResources: map[string]bool{}, ownerDir: filepath.Join(dataDir, "runtime-owners"), dataDir: dataDir, runtimeCtx: lifetime, runtimeCancel: cancel}
}

var _ domain.BrowserRuntime = (*Runtime)(nil)

func scrub(err error, p *domain.RuntimeProxy) string {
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

func inspectionError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return failure("ACTION_CANCELLED", "Browser inspection was cancelled.")
	}
	var coded *Error
	if errors.As(err, &coded) {
		return coded
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(strings.ToLower(err.Error()), "deadline") {
		return failure("BROWSER_INSPECTION_FAILED", "The browser did not respond to inspection in time. Retry while the session remains reserved.")
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return failure("SESSION_CLOSED", "The browser connection closed. Retry stop to confirm cleanup.")
	}
	return failure("BROWSER_INSPECTION_FAILED", "The browser could not be inspected. Retry while its session remains reserved.")
}

func (r *Runtime) Close() error {
	r.runtimeCancel()
	r.availabilityMu.Lock()
	probe := r.availabilityProbe
	r.availabilityMu.Unlock()
	if probe != nil {
		select {
		case <-probe:
		case <-time.After(2 * time.Second):
		}
	}
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id := range r.sessions {
		ids = append(ids, id)
	}
	for id := range r.pendingStops {
		ids = append(ids, id)
	}
	directTransport := r.directStaticTransport
	r.directStaticTransport = nil
	r.mu.Unlock()
	if directTransport != nil {
		directTransport.CloseIdleConnections()
	}
	var errs []error
	for _, id := range ids {
		if _, e := r.Stop(context.Background(), id); e != nil {
			errs = append(errs, e)
		}
	}
	if err := r.validateOwnership(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func checkContext(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return failure("ACTION_CANCELLED", "Browser input was cancelled. Inspect the page before retrying a consequential action.")
	}
	return checkExpectedDispatch(ctx)
}

func wrapAction(err error, p *domain.RuntimeProxy) error {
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

// Health probes the live browser connection without navigating or mutating the
// workspace record. Only affirmative evidence of browser/transport closure is
// classified as crashed; caller cancellation, timeouts, or transient page
// errors are reported as unresponsive (or returned directly on caller cancel)
// so a live browser is never destroyed prematurely.
func (r *Runtime) Health(ctx context.Context, id string) (domain.SessionHealth, error) {
	health := domain.SessionHealth{SessionID: id, CheckedAt: now()}
	if err := ctx.Err(); err != nil {
		return health, err
	}
	s := r.getSession(id)
	if s == nil {
		health.Status = "crashed"
		health.RuntimeReachable = false
		health.Reason = "session_closed: the browser runtime has no live session"
		return health, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, err := r.Info(probeCtx, id)
	if err != nil {
		if ctx.Err() != nil {
			return health, ctx.Err()
		}
		health.RuntimeReachable = false
		if r.getSession(id) == nil || isConfirmedBrowserClosed(err) {
			health.Status = "crashed"
			health.Reason = "session_closed: " + scrub(err, nil)
			return health, nil
		}
		health.Status = "unresponsive"
		health.Reason = "session_unresponsive: " + scrub(err, nil)
		return health, nil
	}
	health.Status = "running"
	health.RuntimeReachable = true
	health.Healthy = true
	for _, p := range info.Pages {
		if info.ActivePageID != nil && p.ID == *info.ActivePageID && p.URL != "" {
			health.LastGoodPage = &domain.HealthPage{PageID: p.ID, URL: p.URL, Title: p.Title}
		}
	}
	return health, nil
}

func isConfirmedBrowserClosed(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var coded interface{ CodeValue() string }
	if errors.As(err, &coded) {
		switch strings.ToLower(coded.CodeValue()) {
		case "session_closed", "browser_closed":
			return true
		case "scope_violation", "dialog_open", "browser_timeout", "action_cancelled":
			return false
		}
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"use of closed network connection",
		"websocket: close",
		"connection refused",
		"broken pipe",
		"connection reset by peer",
		"eof",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func (r *Runtime) getSession(id string) *running {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[id]
}
