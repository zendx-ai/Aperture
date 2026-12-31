package workspace

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aperture/internal/domain"
	"aperture/internal/privatefs"
	"aperture/internal/store"
	"aperture/internal/uploads"

	"github.com/google/uuid"
)

type Error struct {
	Lease       *domain.Lease             `json:"lease,omitempty"`
	Stage       string                    `json:"stage,omitempty"`
	URL         string                    `json:"url,omitempty"`
	CanStart    bool                      `json:"canStart,omitempty"`
	Code        string                    `json:"code"`
	Message     string                    `json:"message"`
	StatusCode  int                       `json:"-"`
	OperationID string                    `json:"operationId,omitempty"`
	Details     *domain.ValidationDetails `json:"details,omitempty"`
	Batch       *domain.BatchResult       `json:"batch,omitempty"`
}

func (e *Error) LeaseValue() *domain.Lease       { return e.Lease }
func (e *Error) StageValue() string              { return e.Stage }
func (e *Error) BatchValue() *domain.BatchResult { return e.Batch }
func (e *Error) BlockersValue() []domain.Blocker {
	if e.Details == nil {
		return nil
	}
	return e.Details.Blockers
}

func (e *Error) CopyURLValue() string     { return e.URL }
func (e *Error) CanStartValue() bool      { return e.CanStart }
func (e *Error) OperationIDValue() string { return e.OperationID }
func (e *Error) Error() string            { return e.Message }
func (e *Error) CodeValue() string        { return e.Code }
func (e *Error) StatusValue() int         { return e.StatusCode }
func (e *Error) FieldPathValue() string {
	if e.Details == nil {
		return ""
	}
	return e.Details.Field
}
func (e *Error) ProxyIPMismatchValue() *domain.ProxyIPMismatch {
	if e.Details == nil {
		return nil
	}
	return e.Details.ProxyIPMismatch
}
func (e *Error) HealthValue() *domain.SessionHealth {
	if e.Details == nil {
		return nil
	}
	return e.Details.Health
}

func hasErrorCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}
func fail(code, message string, status int) *Error {
	return &Error{Code: code, Message: message, StatusCode: status}
}

var safeRuntimeMessages = map[string]string{
	"stale_target":                  "The target session, active page or document changed. Review the current window before retrying.",
	"target_ambiguous":              "The selector matched more than one element. Choose a unique selector or a current element reference before retrying.",
	"scope_violation":               "The browser reached a destination outside the allowed origins. Review the source and origin settings; wider scope requires a new Run.",
	"frame_out_of_scope":            "Choose a frame within allowedOrigins, or start a new session with the intended origins.",
	"source_mismatch":               "The current page does not match the configured source. Inspect the source address and readiness condition.",
	"engine_unavailable":            "The selected browser is unavailable. Install or qualify it, or choose a supported engine in the Profile.",
	"engine_launch_failed":          "The selected browser could not start. Check its installation and profile engine policy, then inspect cleanup status before retrying.",
	"engine_policy_invalid":         "The profile browser policy is invalid. Resolve its engine and keychain policy explicitly before launch.",
	"legacy_engine_review_required": "This profile requires an explicit browser and keychain compatibility choice. Use its engine-policy action, which preserves a checkpoint.",
	"engine_downgrade_blocked":      "The selected browser is older than the saved profile version. Choose a compatible browser before reopening it.",
	"engine_version_unavailable":    "The browser version could not be verified. Check the selected browser installation before retrying.",
	"worker_ownership_error":        "Worker ownership could not be verified. Inspect cleanup and stop the owned worker before reopening the profile.",
	"browser_timeout":               "The browser operation exceeded its deadline. Inspect the current page and engine status before retrying.",
}

type runtimeErrorPolicy struct {
	status         int
	beforeDispatch bool
}

var runtimeErrorPolicies = map[string]runtimeErrorPolicy{
	"stale_target":   {409, true},
	"stale_preview":  {409, true},
	"session_closed": {409, true}, "page_closed": {409, true}, "stale_observation": {409, false},
	"target_not_found": {409, true}, "target_ambiguous": {409, true}, "invalid_action": {400, true},
	"action_cancelled": {409, true}, "validation_error": {400, true}, "lease_required": {403, true},
	"stale_lease": {409, true}, "control_busy": {409, true}, "frame_out_of_scope": {403, true},
	"display_unsupported": {409, true},
	"display_unavailable": {409, true}, "sandbox_unavailable": {409, true},
	"browser_libraries_missing": {409, true},
	"not_implemented":           {501, true}, "wait_timeout": {408, true},
	"option_not_found": {409, true}, "dialog_open": {409, true},
	"stale_dialog":     {409, true},
	"evaluation_error": {400, false}, "serialization_error": {400, false},
	"externally_controlled": {409, true}, "replay_expired": {409, true},
	"request_conflict": {409, true}, "scope_violation": {403, false},
	"profile_stopped": {409, true}, "profile_deleted": {404, true},
	"invalid_file": {400, true}, "invalid_url": {400, true},
}

func preDispatchError(err error, cancelled bool) bool {
	var dispatched interface{ DispatchedValue() bool }
	if errors.As(err, &dispatched) {
		return !dispatched.DispatchedValue()
	}
	var coded interface{ CodeValue() string }
	code := ""
	if errors.As(err, &coded) {
		code = strings.ToLower(coded.CodeValue())
	}
	// A stale document can interrupt partially applied input; cancellation can
	// happen during target lookup or after input. The runtime must distinguish them.
	if code == "stale_observation" || code == "action_cancelled" && cancelled {
		return false
	}
	return runtimeErrorPolicies[code].beforeDispatch
}

var runtimeErrorCode = regexp.MustCompile(`^[a-z_]{1,80}$`)

func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fail("browser_timeout", safeRuntimeMessages["browser_timeout"], 504)
	}
	if errors.Is(err, context.Canceled) {
		return fail("action_cancelled", "Browser work was interrupted. Inspect the current page before retrying.", 409)
	}
	var coded interface {
		CodeValue() string
		MessageValue() string
	}
	if errors.As(err, &coded) {
		code := strings.ToLower(coded.CodeValue())
		if runtimeErrorCode.MatchString(code) {
			status := 400
			var withStatus interface{ StatusValue() int }
			if errors.As(err, &withStatus) && withStatus.StatusValue() >= 400 {
				status = withStatus.StatusValue()
			} else if policy, ok := runtimeErrorPolicies[code]; ok {
				status = policy.status
			}
			message := coded.MessageValue()
			if safe, ok := safeRuntimeMessages[code]; ok {
				if code == "engine_version_unavailable" {
					switch message {
					case domain.VersionProbeTimeout, domain.VersionProbeStart, domain.VersionProbeExit, domain.VersionProbeFormat:
						safe = message
					}
				}
				var repair interface{ PreferenceRepairValue() bool }
				if code != "engine_launch_failed" || !errors.As(err, &repair) || !repair.PreferenceRepairValue() {
					if code == "engine_launch_failed" && message != safe {
						// The public message stays general; the log names the cause.
						log.Printf("browser launch failed: %s", domain.RedactText(message))
					}
					message = safe
				}
				var scope interface{ ScopeDiagnosticValue() domain.ScopeDiagnostic }
				if errors.As(err, &scope) {
					if diagnostic := scope.ScopeDiagnosticValue().MessageFor(code); diagnostic != "" {
						message = diagnostic
					}
				}
			}
			problem := fail(code, message, status)
			var withStage interface{ StageValue() string }
			if errors.As(err, &withStage) {
				problem.Stage = withStage.StageValue()
			}
			var withBlockers interface{ BlockersValue() []domain.Blocker }
			if errors.As(err, &withBlockers) && len(withBlockers.BlockersValue()) > 0 {
				problem.Details = &domain.ValidationDetails{Blockers: withBlockers.BlockersValue()}
			}
			return problem
		}
	}
	log.Printf("workspace error: %s", domain.RedactText(err.Error()))
	return fail("internal_error", "An internal error occurred. Inspect the server log.", 500)
}

func newID() string        { return uuid.NewString() }
func now() string          { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
func hash(v []byte) string { sum := sha256.Sum256(v); return hex.EncodeToString(sum[:]) }

// canonicalJSON matches the legacy controller's sorted-key request and record hashes.
func canonicalJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	var decoded any
	_ = json.Unmarshal(raw, &decoded)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(decoded)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func defaultMetrics() domain.SessionMetrics {
	return domain.SessionMetrics{MemorySource: "unavailable"}
}
func reserved(s domain.Session) bool {
	return s.ReservesSlot()
}
func active(s domain.Session) bool { return s.Status == "starting" || s.Status == "running" }

// confirmedClean is a crashed session whose cleanup was already proven, or
// which never reached the runtime. Retrying Stop cannot add evidence and,
// without launch ownership records, would wrongly demand proof again.
func confirmedClean(s domain.Session) bool {
	return s.Status == "crashed" && !s.CleanupPending && s.StoppedAt != nil
}
func defaults() domain.WorkspaceSettings {
	return domain.WorkspaceSettings{
		DownloadMaxBytes:    domain.DownloadMaxBytes,
		MaxSessions:         0,
		SessionLimitVersion: 1,
		DefaultEngine:       "chromium",
		DefaultInteraction:  "instant",
		IdleTimeoutMinutes:  15,
		InputRules:          []domain.InputRule{},
		EchoURL:             "https://www.cloudflare.com/cdn-cgi/trace",
		EchoIPField:         "ip",
		EchoCountryField:    "loc",
		Retention:           domain.DefaultRetentionSettings(),
	}
}

// Optional scheduling barriers are installed only by the regression harness.
// They must not issue browser work or Workspace mutations inside a transition.
type authorityScheduling struct {
	runReviewed func()
	admission   func(domain.Command)
	commit      func()
	validated   func()
	control     func(domain.Command)
	exportStage func()
}

func (h *authorityScheduling) atAdmission(c domain.Command) {
	if h != nil && h.admission != nil {
		h.admission(c)
	}
}
func (h *authorityScheduling) atCommit() {
	if h != nil && h.commit != nil {
		h.commit()
	}
}
func (h *authorityScheduling) atValidated() {
	if h != nil && h.validated != nil {
		h.validated()
	}
}
func (h *authorityScheduling) atControl(c domain.Command) {
	if h != nil && h.control != nil {
		h.control(c)
	}
}
func (h *authorityScheduling) atExportStage() {
	if h != nil && h.exportStage != nil {
		h.exportStage()
	}
}

// When nested, locks follow a strict DAG:
//
//	sessionLock -> pruneMu -> runMu -> lifecycleMu -> (collectionMu | proxyLock) -> controlMu -> (screencastMu | repliesMu) -> mu
//
// runMu guards worker clocks/maps and serializes Run documents and task request
// replay/commit. Takeover releases controlMu before acquiring runMu; browser
// work and file streaming must not hold runMu.
type bulkWorker struct {
	credentialID string
	cancel       context.CancelFunc
	revoked      atomic.Bool
	done         chan struct{}
}

type Workspace struct {
	authorityScheduling *authorityScheduling
	repliesMu           sync.Mutex
	pruneMu             sync.Mutex
	screencastMu        sync.Mutex
	screencastViewers   map[string]*ScreencastSession
	clock               func() time.Time
	syncSleep           func(context.Context, time.Duration) error
	runMu               sync.Mutex
	runWorkers          map[string]*runWorker
	bulkWorkers         map[string]*bulkWorker
	workspaceID         string
	dataDir             string
	events              *eventBus
	runtime             domain.BrowserRuntime
	untrackUploads      func()
	downloadMu          sync.Mutex
	store               *store.Store
	key                 []byte
	mu                  sync.Mutex
	lifecycleMu         sync.Mutex
	controlMu           sync.Mutex
	recovering          map[string]*recoveryFence
	external            map[string]*externalLifetime
	collectionMu        sync.Mutex
	calls               sync.WaitGroup
	callContext         context.Context
	callCancel          context.CancelFunc
	closeOnce           sync.Once
	closeErr            error
	sessionLocks        map[string]*sync.Mutex
	proxyLocks          map[string]*sync.Mutex
	proxyBusy           map[string]chan struct{}
	rotationDial        func(context.Context, string, string) (net.Conn, error)
	legacyProxyMismatch map[string]bool
	inputs              map[string]context.CancelFunc
	actAttempts         map[string]bool
	batchObs            map[string]domain.Observation
	batchObsOrder       []string
	profileLocks        map[string]bool
	stopping            map[string]chan struct{}
	activity            map[string]time.Time
	idleCancel          context.CancelFunc
	idleDone            chan struct{}
	closing             bool
}

func New(dataDir string, runtime domain.BrowserRuntime) (*Workspace, error) {
	if runtime == nil {
		return nil, fail("validation_error", "Browser runtime is required.", 400)
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if goruntime.GOOS == "windows" {
		if err = privatefs.EnsureDir(abs); err != nil {
			if errors.Is(err, privatefs.ErrUnsafe) {
				return nil, fail("unsafe_workspace_permissions", "Use a real private directory on NTFS, accessible to this Windows account.", 500)
			}
			return nil, err
		}
	}
	if err = checkWorkspaceKeyBeforeCreate(abs); err != nil {
		return nil, err
	}
	for _, dir := range []string{"", "profiles", "artifacts", "uploads", "checkpoints"} {
		path := filepath.Join(abs, dir)
		if goruntime.GOOS == "windows" {
			err = privatefs.EnsureDir(path)
		} else {
			err = os.MkdirAll(path, 0700)
		}
		if err != nil {
			return nil, err
		}
	}
	if goruntime.GOOS != "windows" {
		_ = os.Chmod(abs, 0700)
	}
	keyPath := filepath.Join(abs, "workspace.key")
	key, err := privatefs.ReadFile(keyPath, 32, false)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		if err = privatefs.CreateFile(keyPath, key); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		key, err = privatefs.ReadFile(keyPath, 32, false)
	}
	if errors.Is(err, os.ErrInvalid) || errors.Is(err, privatefs.ErrUnsafe) || (err == nil && len(key) != 32) {
		return nil, fail("invalid_workspace_key", "Workspace key is invalid; preserve the data directory and recover the original key.", 500)
	}
	if err != nil {
		return nil, err
	}
	if goruntime.GOOS != "windows" {
		_ = os.Chmod(keyPath, 0600)
	}
	st, err := store.Open(filepath.Join(abs, "workspace.sqlite"))
	if err != nil {
		if errors.Is(err, store.ErrInUse) {
			return nil, fail("workspace_in_use", "This workspace is already open in another process. Close it or use a different data directory.", 409)
		}
		return nil, err
	}
	w := &Workspace{dataDir: abs, events: newEventBus(), runtime: runtime, store: st, key: key, sessionLocks: map[string]*sync.Mutex{}, proxyLocks: map[string]*sync.Mutex{}, proxyBusy: map[string]chan struct{}{}, legacyProxyMismatch: map[string]bool{}, inputs: map[string]context.CancelFunc{}, actAttempts: map[string]bool{}, profileLocks: map[string]bool{}, stopping: map[string]chan struct{}{}, activity: map[string]time.Time{}, bulkWorkers: map[string]*bulkWorker{}, screencastViewers: map[string]*ScreencastSession{}}
	var wsID string
	if ok, getErr := st.Get("workspace-meta", "id", &wsID); getErr != nil {
		st.Close()
		return nil, getErr
	} else if !ok || wsID == "" {
		wsID = newID()
		if err = st.Set("workspace-meta", "id", wsID, nil); err != nil {
			st.Close()
			return nil, err
		}
	}
	w.workspaceID = wsID
	if err = w.verifyWorkspaceKey(); err != nil {
		st.Close()
		return nil, err
	}
	w.verifyLegacyProxies()
	if err = w.expireSensitiveReplies(time.Now()); err != nil {
		st.Close()
		return nil, err
	}
	if err = w.pruneOpenRecords(time.Now()); err != nil {
		st.Close()
		return nil, err
	}
	w.runWorkers = map[string]*runWorker{}
	w.callContext, w.callCancel = context.WithCancel(context.Background())
	w.untrackUploads, err = uploads.TrackReferences(filepath.Join(abs, "uploads"), w.uploadReferences)
	if err != nil {
		st.Close()
		return nil, err
	}
	initialized := false
	defer func() {
		if !initialized {
			w.untrackUploads()
			w.callCancel()
		}
	}()
	if err = uploads.Sweep(filepath.Join(dataDir, "uploads"), time.Now()); err != nil {
		st.Close()
		return nil, err
	}
	if err = w.recover(context.Background()); err != nil {
		st.Close()
		return nil, err
	}
	if err = w.recoverRunExports(); err != nil {
		st.Close()
		return nil, err
	}
	if err = w.recoverRuns(); err != nil {
		st.Close()
		return nil, err
	}
	w.startRunLoop()
	idleCtx, cancel := context.WithCancel(context.Background())
	w.idleCancel = cancel
	w.idleDone = make(chan struct{})
	go func() {
		defer close(w.idleDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-idleCtx.Done():
				return
			case <-ticker.C:
				w.expireIdle(idleCtx)
				if err := uploads.Sweep(filepath.Join(w.dataDir, "uploads"), time.Now()); err != nil {
					log.Printf("upload expiry failed: %s", domain.RedactText(err.Error()))
				}
				if err := w.expireSensitiveReplies(time.Now()); err != nil {
					log.Printf("sensitive reply expiry failed: %s", domain.RedactText(err.Error()))
				}
				if err := w.pruneOpenRecords(time.Now()); err != nil {
					log.Print("open reply cleanup failed")
				}
				if err := w.pruneDownloadRecords(); err != nil {
					log.Print("download record cleanup failed")
				}
				go func() {
					schedCtx, done, callErr := w.beginCall(idleCtx)
					if callErr != nil {
						return
					}
					defer done()
					if err := w.runScheduledRetention(schedCtx, w.nowTime()); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("scheduled retention failed: %s", domain.RedactText(err.Error()))
					}
					if _, err := w.TickSchedules(schedCtx, w.nowTime()); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("schedule tick failed: %s", domain.RedactText(err.Error()))
					}
				}()
			}
		}
	}()
	initialized = true
	return w, nil
}
func (w *Workspace) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closing = true
		w.callCancel()
		if w.idleCancel != nil {
			w.idleCancel()
		}
		for _, cancel := range w.inputs {
			cancel()
		}
		for _, bw := range w.bulkWorkers {
			bw.cancel()
		}
		w.mu.Unlock()
		if w.idleDone != nil {
			<-w.idleDone
		}
		w.calls.Wait()
		w.closeAllScreencasts()
		sessions, _ := w.sessions()
		for _, s := range sessions {
			if reserved(s) {
				_, _ = w.stop(context.Background(), s.ID)
			}
		}
		runtimeErr := w.runtime.Close()
		if w.untrackUploads != nil {
			w.untrackUploads()
		}
		for i := range w.key {
			w.key[i] = 0
		}
		if w.events != nil {
			w.events.Close()
		}
		w.closeErr = errors.Join(runtimeErr, w.store.Close())
	})
	return w.closeErr
}

// beginCall prevents storage/key teardown while a public operation is active.
func (w *Workspace) beginCall(ctx context.Context) (context.Context, func(), error) {
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		return nil, nil, fail("workspace_closed", "The workspace is not open.", 503)
	}
	w.calls.Add(1)
	w.mu.Unlock()
	call, cancel := context.WithCancel(ctx)
	detach := context.AfterFunc(w.callContext, cancel)
	return call, func() { detach(); cancel(); w.calls.Done() }, nil
}
func (w *Workspace) lock(id string) *sync.Mutex {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.sessionLocks[id]
	if m == nil {
		m = &sync.Mutex{}
		w.sessionLocks[id] = m
	}
	return m
}
func (w *Workspace) proxyLock(id string) *sync.Mutex {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.proxyLocks[id]
	if m == nil {
		m = &sync.Mutex{}
		w.proxyLocks[id] = m
	}
	return m
}
func (w *Workspace) setInput(id string, cancel context.CancelFunc) {
	w.mu.Lock()
	w.inputs[id] = cancel
	w.mu.Unlock()
}
func (w *Workspace) clearInput(id string) { w.mu.Lock(); delete(w.inputs, id); w.mu.Unlock() }
func (w *Workspace) touch(id string)      { w.mu.Lock(); w.activity[id] = time.Now(); w.mu.Unlock() }
func normalizeWorkspaceSettings(settings domain.WorkspaceSettings) domain.WorkspaceSettings {
	if settings.InputRules == nil {
		settings.InputRules = []domain.InputRule{}
	}
	if settings.DownloadMaxBytes == 0 {
		settings.DownloadMaxBytes = domain.DownloadMaxBytes
	}
	if settings.EchoURL == "" {
		settings.EchoURL = "https://www.cloudflare.com/cdn-cgi/trace"
	}
	if settings.EchoIPField == "" {
		settings.EchoIPField = "ip"
	}
	if settings.EchoCountryField == "" {
		settings.EchoCountryField = "loc"
	}
	if settings.Retention.OperationsDays <= 0 {
		settings.Retention.OperationsDays = domain.DefaultRetentionSettings().OperationsDays
	} else if settings.Retention.OperationsDays > 3650 {
		settings.Retention.OperationsDays = 3650
	}
	if settings.Retention.RunsDays <= 0 {
		settings.Retention.RunsDays = domain.DefaultRetentionSettings().RunsDays
	} else if settings.Retention.RunsDays > 3650 {
		settings.Retention.RunsDays = 3650
	}
	if settings.Retention.ArtifactsDays <= 0 {
		settings.Retention.ArtifactsDays = domain.DefaultRetentionSettings().ArtifactsDays
	} else if settings.Retention.ArtifactsDays > 3650 {
		settings.Retention.ArtifactsDays = 3650
	}
	return settings
}
func (w *Workspace) settings() (domain.WorkspaceSettings, error) {
	var settings domain.WorkspaceSettings
	ok, err := w.store.Get("settings", "default", &settings)
	if err != nil {
		return settings, err
	}
	if !ok {
		return defaults(), nil
	}
	return normalizeWorkspaceSettings(settings), nil
}
func (w *Workspace) sessions() ([]domain.Session, error) {
	var v []domain.Session
	err := w.store.Sessions(&v)
	return v, err
}
func (w *Workspace) session(id string) (domain.Session, error) {
	var v domain.Session
	ok, _, err := w.store.Session(id, &v)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, fail("session_not_found", "Session not found.", 404)
	}
	return v, nil
}
func settleCleanSession(s *domain.Session) {
	if s.Status != "crashed" {
		return
	}
	if !s.CleanupPending && s.StoppedAt != nil {
		s.Status = "stopped"
		s.AttentionReason = nil
	}
}
func (w *Workspace) saveSession(s domain.Session, leaseHash *string) (err error) {
	defer func() {
		if err == nil {
			w.notifyControl(s)
		}
	}()
	settleCleanSession(&s)
	s.FailureReason = publicDiagnostic(s.FailureReason)
	if s.InputMode == "" || s.Owner == nil || !active(s) {
		s.InputMode = "rules"
	}
	s.Pacing = domain.InputPacing{}
	if s.Status == "stopped" {
		s.AgentResumeAvailable = false
		return w.store.Transaction(func(tx *store.Tx) error {
			if err := tx.Remove("agent-handoff", s.ID); err != nil {
				return err
			}
			return tx.SaveSession(s.ID, s.ProfileID, s.Status, s, leaseHash)
		})
	}
	return w.store.SaveSession(s.ID, s.ProfileID, s.Status, s, leaseHash)
}
func (w *Workspace) notifyControl(s domain.Session) {
	w.runtime.ControlChanged(s.ID, s.Control, s.Generation)
	w.syncScreencastControl(s)
	w.publishSession(s)
}
func get[T any](s *store.Store, kind, id, message string) (T, error) {
	var value T
	ok, err := s.Get(kind, id, &value)
	if err == nil && !ok {
		err = fail(kind+"_not_found", message, 404)
	}
	return value, err
}
func (w *Workspace) profile(id string) (domain.Profile, error) {
	return get[domain.Profile](w.store, "profile", id, "Profile not found.")
}
func (w *Workspace) proposal(id string) (domain.Proposal, error) {
	return get[domain.Proposal](w.store, "proposal", id, "Proposal not found.")
}
func (w *Workspace) collection(id string) (domain.Collection, error) {
	value, err := get[domain.Collection](w.store, "collection", id, "Collection not found.")
	if err != nil {
		return value, err
	}
	return normalizeCollection(value), nil
}
func (w *Workspace) running(id string) (domain.Session, error) {
	s, err := w.session(id)
	if err != nil {
		return s, err
	}
	if s.Purpose == domain.LaunchMaintenance {
		return s, fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
	}
	if s.Status != "running" || s.CleanupPending {
		return s, fail("session_not_running", "The browser session is not running.", 409)
	}
	return s, nil
}
func human(p domain.Principal) error {
	if p.Kind != "human" {
		return fail("human_required", "This action requires a person.", 403)
	}
	return nil
}
func (w *Workspace) inactive(id string) error {
	if _, err := w.profile(id); err != nil {
		return err
	}
	w.mu.Lock()
	busy := w.profileLocks[id]
	w.mu.Unlock()
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.ProfileID == id && reserved(s) {
			busy = true
		}
	}
	if busy {
		return fail("profile_busy", "Stop this profile before changing, copying, deleting, or checkpointing it.", 409)
	}
	return nil
}
func (w *Workspace) reserveProfile(id string) func() {
	w.mu.Lock()
	w.profileLocks[id] = true
	w.mu.Unlock()
	return func() { w.mu.Lock(); delete(w.profileLocks, id); w.mu.Unlock() }
}
func (w *Workspace) aead() (cipher.AEAD, error) {
	block, err := aes.NewCipher(w.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (w *Workspace) hmacHex(data []byte) string {
	mac := hmac.New(sha256.New, w.key)
	_, _ = mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}
func (w *Workspace) dupKeyFor(ep domain.ProxyEndpoint, username string) string {
	return w.hmacHex([]byte(ep.Canonical() + "\x00" + username))
}
func (w *Workspace) seal(v any) (string, error) {
	return w.sealWithAD(v, "")
}
func (w *Workspace) sealWithAD(v any, ad string) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	g, err := w.aead()
	if err != nil {
		return "", err
	}
	iv := make([]byte, 12)
	rand.Read(iv)
	var aad []byte
	if ad != "" {
		aad = []byte(ad)
	}
	sealed := g.Seal(nil, iv, raw, aad)
	tag := sealed[len(sealed)-16:]
	ciphertext := sealed[:len(sealed)-16]
	out := append(append(append([]byte{}, iv...), tag...), ciphertext...)
	return base64.StdEncoding.EncodeToString(out), nil
}
func (w *Workspace) unseal(s string, out any) error {
	return w.unsealWithAD(s, "", out)
}
func (w *Workspace) unsealWithAD(s, ad string, out any) error {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) < 28 {
		return errors.New("invalid encrypted value")
	}
	g, err := w.aead()
	if err != nil {
		return err
	}
	ct := append(append([]byte{}, raw[28:]...), raw[12:28]...)
	var aad []byte
	if ad != "" {
		aad = []byte(ad)
	}
	plain, err := g.Open(nil, raw[:12], ct, aad)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}
func (w *Workspace) verifyLegacyProxies() {
	var proxies []domain.Proxy
	if err := w.store.List("proxy", &proxies); err != nil {
		return
	}
	for _, p := range proxies {
		if !p.Legacy {
			continue
		}
		sec, err := w.store.Secret("proxy", p.ID)
		if err != nil || sec == "" {
			w.mu.Lock()
			w.legacyProxyMismatch[p.ID] = true
			w.mu.Unlock()
			continue
		}
		var ps domain.ProxySecret
		if err = w.unsealProxySecret(p.ID, sec, &ps); err != nil {
			w.mu.Lock()
			w.legacyProxyMismatch[p.ID] = true
			w.mu.Unlock()
			continue
		}
		if ps.Server != "" {
			ep, parseErr := domain.ParseProxyServer(ps.Server)
			if parseErr != nil || ep.Canonical() != p.ProxyEndpoint.Canonical() {
				w.mu.Lock()
				w.legacyProxyMismatch[p.ID] = true
				w.mu.Unlock()
			}
		}
	}
}
func (w *Workspace) unsealProxySecret(proxyID, s string, out *domain.ProxySecret) error {
	if w.unsealWithAD(s, "proxy:"+proxyID, out) == nil {
		return nil
	}
	return w.unseal(s, out)
}
func (w *Workspace) readProxySecret(proxyID string) (domain.Proxy, domain.ProxySecret, error) {
	proxy, err := get[domain.Proxy](w.store, "proxy", proxyID, "Proxy not found.")
	if err != nil {
		return domain.Proxy{}, domain.ProxySecret{}, err
	}
	w.mu.Lock()
	mismatch := w.legacyProxyMismatch[proxyID]
	w.mu.Unlock()
	if mismatch {
		return domain.Proxy{}, domain.ProxySecret{}, fail("invalid_proxy", "Migrated proxy metadata does not match its sealed configuration. Update or delete this proxy before using it.", 409)
	}
	s, err := w.store.Secret("proxy", proxyID)
	if err != nil {
		return domain.Proxy{}, domain.ProxySecret{}, err
	}
	if s == "" {
		return domain.Proxy{}, domain.ProxySecret{}, fail("invalid_proxy", "Proxy credentials payload is missing; update or reassign the proxy before use.", 409)
	}
	var ps domain.ProxySecret
	if err = w.unsealProxySecret(proxyID, s, &ps); err != nil {
		return domain.Proxy{}, domain.ProxySecret{}, err
	}
	if ps.Server != "" {
		ep, parseErr := domain.ParseProxyServer(ps.Server)
		if parseErr != nil || ep.Canonical() != proxy.ProxyEndpoint.Canonical() {
			return domain.Proxy{}, domain.ProxySecret{}, fail("invalid_proxy", "Migrated proxy metadata does not match its sealed configuration. Update or delete this proxy before using it.", 409)
		}
	}
	return proxy, ps, nil
}
func runtimeProxyFrom(proxy domain.Proxy, ps domain.ProxySecret) *domain.RuntimeProxy {
	return &domain.RuntimeProxy{
		ID:       proxy.ID,
		Revision: proxy.Revision,
		Scheme:   proxy.Scheme,
		Host:     proxy.Host,
		Port:     proxy.Port,
		Server:   proxy.String(),
		Username: ps.Username,
		Password: ps.Password,
	}
}
func (w *Workspace) resolveRuntimeProxyWithSecret(p domain.Profile) (*domain.Proxy, *domain.RuntimeProxy, domain.ProxySecret, error) {
	if p.ProxyID == nil || *p.ProxyID == "" {
		return nil, nil, domain.ProxySecret{}, nil
	}
	proxy, ps, err := w.readProxySecret(*p.ProxyID)
	if err != nil {
		return nil, nil, domain.ProxySecret{}, err
	}
	if err = p.Engine.AcceptsProxy(proxy.Scheme, ps.Username != "" || ps.Password != ""); err != nil {
		return nil, nil, domain.ProxySecret{}, asCodedWorkspaceError(err, "proxy_unsupported", 400)
	}
	return &proxy, runtimeProxyFrom(proxy, ps), ps, nil
}
func (w *Workspace) resolveRuntimeProxy(p domain.Profile) (*domain.Proxy, *domain.RuntimeProxy, error) {
	proxy, runtimeProxy, _, err := w.resolveRuntimeProxyWithSecret(p)
	return proxy, runtimeProxy, err
}
func (w *Workspace) stoppedActiveProfileLocked(id string) (domain.Profile, error) {
	profile, err := w.profile(id)
	if err != nil {
		return domain.Profile{}, err
	}
	if profile.Purging {
		return domain.Profile{}, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}
	if profile.TrashedAt != nil {
		return domain.Profile{}, fail("profile_trashed", "Restore this trashed profile before continuing.", 409)
	}
	if err = w.inactive(id); err != nil {
		return domain.Profile{}, err
	}
	return profile, nil
}
func validURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || u.User != nil || ((u.Scheme != "http" && u.Scheme != "https") && v != "about:blank") || ((u.Scheme == "http" || u.Scheme == "https") && u.Host == "") {
		return fail("invalid_url", "Use an HTTP(S) address or about:blank without embedded credentials.", 400)
	}
	return nil
}

func strict(raw json.RawMessage, out any) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fail("validation_error", "Command input is required.", 400)
	}
	var shape any
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fail("validation_error", "Command settings are invalid.", 400)
	}
	allowedNullPath := func(path string) bool {
		switch out.(type) {
		case *domain.ProfileInput:
			return path == "proxyId" || path == "proxyLine" || path == "expectedProxyIp" || path == "groupId" || path == "geolocation" || path == "identitySources" || path == "pageLoading" || path == "persona"
		case *domain.ProxyInput:
			return path == "line" || path == "server" || path == "changeIpUrl" || path == "username" || path == "password"
		case *domain.TemplateInput:
			return path == "settings.groupId" || path == "settings.geolocation" || path == "settings.pageLoading" || path == "settings.persona"
		case *domain.TemplateSettings:
			return path == "groupId" || path == "geolocation" || path == "pageLoading" || path == "persona"
		case *domain.BulkInput:
			return path == "params.groupId"
		case *map[string]json.RawMessage:
			return path == "echoUrl" || path == "echoIpField" || path == "echoCountryField" || path == "echoTimezoneField" || path == "gpuBridge"
		default:
			return false
		}
	}
	var validNulls func(any, string) bool
	validNulls = func(value any, path string) bool {
		if value == nil {
			return allowedNullPath(path)
		}
		switch v := value.(type) {
		case map[string]any:
			for key, child := range v {
				next := key
				if path != "" {
					next = path + "." + key
				}
				if !validNulls(child, next) {
					return false
				}
			}
		case []any:
			for _, child := range v {
				if !validNulls(child, path+"[]") {
					return false
				}
			}
		}
		return true
	}
	if !validNulls(shape, "") {
		return fail("validation_error", "Command settings cannot contain null values.", 400)
	}
	if err := domain.DecodeStrict(bytes.NewReader(raw), out); err != nil {
		return fail("validation_error", "Command settings are invalid.", 400)
	}
	if err := domain.CheckConfigFields(raw, out); err != nil {
		return fail("validation_error", "Use each setting once with its documented spelling.", 400)
	}
	return nil
}
func (w *Workspace) Preview(ctx context.Context, sessionID string, p domain.Principal) ([]byte, error) {
	frame, err := w.PreviewWithMeta(ctx, sessionID, p, domain.PreviewForPicker)
	if err != nil {
		return nil, err
	}
	return frame.Data, nil
}

func (w *Workspace) PreviewWithMeta(ctx context.Context, sessionID string, p domain.Principal, use domain.PreviewUse) (domain.PreviewFrame, error) {
	var empty domain.PreviewFrame
	ctx, done, err := w.beginCall(ctx)
	if err != nil {
		return empty, err
	}
	defer done()
	if (p.Kind != "human" && p.Kind != "agent") || p.ID == "" {
		return empty, fail("validation_error", "Authenticated principal is required.", 400)
	}
	if err := w.rejectExternalCommand(domain.Command{Type: "session.screenshot", SessionID: sessionID}); err != nil {
		return empty, err
	}
	session, err := w.running(sessionID)
	if err != nil {
		return empty, err
	}
	target, bound := domain.ExpectedTargetFromContext(ctx)
	if bound && session.Generation != target.Generation {
		return empty, fail("stale_target", "The browser controller changed. Refresh the preview.", 409)
	}
	runtimeCtx := ctx
	if p.Kind == "human" {
		runtimeCtx = domain.HumanInputContext(ctx)
	}
	var frame domain.PreviewFrame
	frame, err = w.runtime.PreviewWithMeta(runtimeCtx, sessionID, use)
	if !bound && errors.Is(err, domain.ErrNotImplemented) {
		var data []byte
		data, err = w.runtime.Preview(runtimeCtx, sessionID)
		if err == nil {
			frame = domain.PreviewFrame{Data: data, MIMEType: "image/jpeg"}
		} else if errors.Is(err, domain.ErrNotImplemented) {
			data, err = w.runtime.Screenshot(runtimeCtx, sessionID)
			frame = domain.PreviewFrame{Data: data, MIMEType: "image/png"}
		}
	}
	if err != nil {
		if scopeErr := w.attentionForScopeError(sessionID, err); scopeErr != nil {
			return empty, scopeErr
		}
		return empty, asError(err)
	}
	if bound {
		// The browser checks for navigation during capture. Also reject a poll
		// arriving after the UI's last known document or owner has changed.
		current, err := w.running(sessionID)
		if err != nil {
			return empty, err
		}
		if current.Generation != target.Generation || frame.PageID != target.PageID || frame.Revision != target.Revision || len(frame.Data) == 0 {
			return empty, fail("stale_target", "The page or controller changed. Refresh the preview.", 409)
		}
	}
	return frame, nil
}
func (w *Workspace) ArtifactFile(id string) (path, name, mime string, err error) {
	_, done, e := w.beginCall(context.Background())
	if e != nil {
		return "", "", "", e
	}
	defer done()
	var a domain.Artifact
	ok, e := w.store.Get("artifact", id, &a)
	if e != nil {
		return "", "", "", e
	}
	if !ok {
		return "", "", "", fail("artifact_not_found", "Artifact not found.", 404)
	}
	ok, e = w.store.Get("artifact-path", id, &path)
	if e != nil {
		return "", "", "", e
	}
	if !ok {
		return "", "", "", fail("artifact_not_found", "Artifact not found.", 404)
	}
	return path, a.Name, a.MIMEType, nil
}
func equalHash(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (w *Workspace) ArtifactAuthority(id string) (domain.Authority, error) {
	artifact, err := get[domain.Artifact](w.store, "artifact", id, "Artifact not found.")
	if err != nil {
		return "", err
	}
	return domain.ArtifactAuthority(artifact.Kind), nil
}
