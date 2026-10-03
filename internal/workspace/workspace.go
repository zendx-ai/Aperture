package workspace

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type Error struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	StatusCode int    `json:"-"`
	Details    string `json:"details,omitempty"`
	Uncertain  bool   `json:"-"`
}

func (e *Error) Error() string        { return e.Message }
func (e *Error) CodeValue() string    { return e.Code }
func (e *Error) StatusValue() int     { return e.StatusCode }
func (e *Error) DetailsValue() string { return e.Details }
func fail(code, message string, status int) *Error {
	return &Error{Code: code, Message: message, StatusCode: status}
}
func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var coded interface {
		CodeValue() string
		MessageValue() string
	}
	if errors.As(err, &coded) {
		code := strings.ToLower(coded.CodeValue())
		if regexp.MustCompile(`^[a-z_]{1,80}$`).MatchString(code) {
			status := 502
			if code == "session_closed" || code == "page_closed" || code == "stale_observation" || code == "target_not_found" || code == "action_cancelled" {
				status = 409
			}
			return fail(code, coded.MessageValue(), status)
		}
	}
	return fail("browser_operation_failed", "Browser operation failed. Inspect the current page and configuration.", 502)
}

func id() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 0x40
	b[8] = b[8]&63 | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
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

func ptr[T any](v T) *T { return &v }
func textLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
func defaultMetrics() domain.SessionMetrics {
	return domain.SessionMetrics{MemorySource: "unavailable"}
}
func reserved(s domain.Session) bool {
	return s.Status == "starting" || s.Status == "running" || s.CleanupPending
}
func active(s domain.Session) bool { return s.Status == "starting" || s.Status == "running" }
func defaults() domain.WorkspaceSettings {
	return domain.WorkspaceSettings{MaxSessions: 3, DefaultEngine: "chromium", DefaultInteraction: "natural", IdleTimeoutMinutes: 15}
}

type Workspace struct {
	dataDir      string
	runtime      domain.BrowserRuntime
	store        *store.Store
	key          []byte
	mu           sync.Mutex
	lifecycleMu  sync.Mutex
	sessionLocks map[string]*sync.Mutex
	inputs       map[string]context.CancelFunc
	profileLocks map[string]bool
	stopping     map[string]chan struct{}
	activity     map[string]time.Time
	idleCancel   context.CancelFunc
	idleDone     chan struct{}
	closing      bool
}

func New(dataDir string, runtime domain.BrowserRuntime) (*Workspace, error) {
	if runtime == nil {
		return nil, fail("validation_error", "Browser runtime is required.", 400)
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"", "profiles", "artifacts", "uploads", "checkpoints"} {
		if err = os.MkdirAll(filepath.Join(abs, dir), 0700); err != nil {
			return nil, err
		}
	}
	os.Chmod(abs, 0700)
	keyPath := filepath.Join(abs, "workspace.key")
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.Write(key)
		f.Close()
		if err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	key, err = os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fail("invalid_workspace_key", "Workspace key is invalid; preserve the data directory and recover the original key.", 500)
	}
	os.Chmod(keyPath, 0600)
	st, err := store.Open(filepath.Join(abs, "workspace.sqlite"))
	if err != nil {
		if errors.Is(err, store.ErrInUse) {
			return nil, fail("workspace_in_use", "This workspace is already open in another process. Close it or use a different data directory.", 409)
		}
		return nil, err
	}
	w := &Workspace{dataDir: abs, runtime: runtime, store: st, key: key, sessionLocks: map[string]*sync.Mutex{}, inputs: map[string]context.CancelFunc{}, profileLocks: map[string]bool{}, stopping: map[string]chan struct{}{}, activity: map[string]time.Time{}}
	if err = w.recover(context.Background()); err != nil {
		st.Close()
		return nil, err
	}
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
			}
		}
	}()
	return w, nil
}
func (w *Workspace) Close() error {
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		return nil
	}
	w.closing = true
	if w.idleCancel != nil {
		w.idleCancel()
	}
	for _, cancel := range w.inputs {
		cancel()
	}
	w.mu.Unlock()
	if w.idleDone != nil {
		<-w.idleDone
	}
	sessions, _ := w.sessions()
	for _, s := range sessions {
		if reserved(s) {
			_, _ = w.stop(context.Background(), s.ID)
		}
	}
	err := w.runtime.Close()
	for i := range w.key {
		w.key[i] = 0
	}
	e := w.store.Close()
	if err != nil {
		return err
	}
	return e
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
func (w *Workspace) setInput(id string, cancel context.CancelFunc) {
	w.mu.Lock()
	w.inputs[id] = cancel
	w.mu.Unlock()
}
func (w *Workspace) clearInput(id string) { w.mu.Lock(); delete(w.inputs, id); w.mu.Unlock() }
func (w *Workspace) touch(id string)      { w.mu.Lock(); w.activity[id] = time.Now(); w.mu.Unlock() }
func (w *Workspace) settings() (domain.WorkspaceSettings, error) {
	var settings domain.WorkspaceSettings
	ok, err := w.store.Get("settings", "default", &settings)
	if err != nil {
		return settings, err
	}
	if !ok {
		return defaults(), nil
	}
	return settings, nil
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
func (w *Workspace) saveSession(s domain.Session, leaseHash *string) error {
	return w.store.SaveSession(s.ID, s.ProfileID, s.Status, s, leaseHash)
}
func (w *Workspace) profile(id string) (domain.Profile, error) {
	var v domain.Profile
	ok, err := w.store.Get("profile", id, &v)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, fail("profile_not_found", "Profile not found.", 404)
	}
	return v, nil
}
func (w *Workspace) proposal(id string) (domain.Proposal, error) {
	var v domain.Proposal
	ok, err := w.store.Get("proposal", id, &v)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, fail("proposal_not_found", "Proposal not found.", 404)
	}
	return v, nil
}
func (w *Workspace) collection(id string) (domain.Collection, error) {
	var v domain.Collection
	ok, err := w.store.Get("collection", id, &v)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, fail("collection_not_found", "Collection not found.", 404)
	}
	return normalizeCollection(v), nil
}
func (w *Workspace) running(id string) (domain.Session, error) {
	s, err := w.session(id)
	if err != nil {
		return s, err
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
	sessions, _ := w.sessions()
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
func (w *Workspace) seal(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(w.key)
	if err != nil {
		return "", err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, 12)
	rand.Read(iv)
	sealed := g.Seal(nil, iv, raw, nil)
	tag := sealed[len(sealed)-16:]
	ciphertext := sealed[:len(sealed)-16]
	out := append(append(append([]byte{}, iv...), tag...), ciphertext...)
	return base64.StdEncoding.EncodeToString(out), nil
}
func (w *Workspace) unseal(s string, out any) error {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) < 28 {
		return errors.New("invalid encrypted value")
	}
	block, err := aes.NewCipher(w.key)
	if err != nil {
		return err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	ct := append(append([]byte{}, raw[28:]...), raw[12:28]...)
	plain, err := g.Open(nil, raw[:12], ct, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}
func (w *Workspace) proxy(id string) (*domain.ProxyConfig, error) {
	s, err := w.store.Secret("profile", id)
	if err != nil || s == "" {
		return nil, err
	}
	var p domain.ProxyConfig
	if err = w.unseal(s, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
func validURL(v string) error {
	u, err := url.Parse(v)
	if err != nil || u.User != nil || ((u.Scheme != "http" && u.Scheme != "https") && v != "about:blank") || ((u.Scheme == "http" || u.Scheme == "https") && u.Host == "") {
		return fail("invalid_url", "Use an HTTP(S) address or about:blank without embedded credentials.", 400)
	}
	return nil
}
func normalizeProxy(p *domain.ProxyConfig) (*domain.ProxyConfig, error) {
	if p == nil || p.Server == "" {
		return nil, nil
	}
	u, err := url.Parse(p.Server)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, fail("invalid_proxy", "Use an HTTP, HTTPS, or SOCKS5 proxy host and port.", 400)
	}
	v := *p
	if v.Username == "" && u.User != nil {
		v.Username = u.User.Username()
	}
	if v.Password == "" && u.User != nil {
		v.Password, _ = u.User.Password()
	}
	v.Server = u.Scheme + "://" + u.Host
	return &v, nil
}
func strict(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return fail("validation_error", "Command input is required.", 400)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return fail("validation_error", "Command settings are invalid.", 400)
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fail("validation_error", "Command settings are invalid.", 400)
	}
	return nil
}
func (w *Workspace) Preview(ctx context.Context, sessionID string) ([]byte, error) {
	if _, err := w.running(sessionID); err != nil {
		return nil, err
	}
	return w.runtime.Screenshot(ctx, sessionID)
}
func (w *Workspace) ArtifactFile(id string) (path, name, mime string, err error) {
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
