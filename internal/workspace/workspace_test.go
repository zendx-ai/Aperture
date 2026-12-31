package workspace_test

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	_ "modernc.org/sqlite"
)

type fakeBrowser struct {
	domain.UnimplementedWave3Runtime
	mu          sync.Mutex
	actions     []domain.BrowserAction
	records     []domain.ResearchRecord
	confirmed   bool
	url         string
	draft       string
	wait        bool
	entered     chan struct{}
	stopFailure bool
	closed      bool
	launches    []domain.RuntimeLaunch
}

func newFake() *fakeBrowser {
	return &fakeBrowser{url: "https://example.test/research", draft: "draft", entered: make(chan struct{})}
}
func (f *fakeBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	v := "test"
	return []domain.EngineStatus{{ID: "chromium", Name: "Chromium", Available: true, Version: &v, Capabilities: []string{}}}, nil
}
func (f *fakeBrowser) Launch(ctx context.Context, input domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	f.mu.Lock()
	f.launches = append(f.launches, input)
	f.mu.Unlock()
	return f.Info(ctx, input.SessionID)
}
func (f *fakeBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	if f.stopFailure {
		return nil, errors.New("cleanup failed")
	}
	return []domain.RuntimeArtifact{}, nil
}
func (f *fakeBrowser) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	if f.closed {
		return domain.RuntimeSessionInfo{}, fakeCodeError{}
	}
	v := "page-1"
	return domain.RuntimeSessionInfo{Version: "test", Pages: []domain.PageInfo{{ID: "page-1", URL: f.url, Title: "Research"}}, ActivePageID: &v, Metrics: domain.SessionMetrics{MemorySource: "unavailable"}}, nil
}
func (f *fakeBrowser) Observe(_ context.Context, sessionID, pageID string, options ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{SessionID: sessionID, PageID: "page-1", Revision: 1, URL: f.url, Title: "Research", CapturedAt: "2026-10-03T00:00:00.000Z", Text: "Research", Elements: []domain.ElementReference{}}, nil
}
func (f *fakeBrowser) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return f.draft, nil
}
func (f *fakeBrowser) Act(ctx context.Context, _ string, a domain.BrowserAction, _ ...domain.InputPolicy) error {
	f.mu.Lock()
	f.actions = append(f.actions, a)
	wait := f.wait
	entered := f.entered
	f.mu.Unlock()
	if wait {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}
func (f *fakeBrowser) Extract(context.Context, string, domain.ExtractInput) (domain.Extraction, error) {
	return domain.Extraction{Records: f.records}, nil
}
func (f *fakeBrowser) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{Confirmed: f.confirmed, Evidence: "receipt state"}, nil
}
func (f *fakeBrowser) Screenshot(context.Context, string) ([]byte, error) {
	return []byte("real browser image"), nil
}
func (f *fakeBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, nil
}
func (f *fakeBrowser) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{}, nil
}
func (f *fakeBrowser) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{}, nil
}
func (f *fakeBrowser) SetRunScope(context.Context, string, []string) error { return nil }
func (f *fakeBrowser) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (f *fakeBrowser) ConfigureProfileEngine(context.Context, string, domain.ProfileEnginePolicy) error {
	return nil
}
func (f *fakeBrowser) Close() error { return nil }
func raw(v any) json.RawMessage     { b, _ := json.Marshal(v); return b }
func run(t *testing.T, w *workspace.Workspace, c domain.Command, p domain.Principal) domain.CommandResult {
	t.Helper()
	r, e := w.Execute(context.Background(), c, p)
	if e != nil {
		t.Fatalf("%s: %v", c.Type, e)
	}
	return r
}
func code(err error) string {
	var e *workspace.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

var human = domain.Principal{Kind: "human", ID: "local-user"}
var agent = domain.Principal{Kind: "agent", ID: "research-agent"}

func TestProfileLeaseAndEncryptedRestart(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, e := workspace.New(dir, browser)
	if e != nil {
		t.Fatal(e)
	}
	password := "secret-value-789"
	r := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "研究账号", "proxyLine": "http://private-user:" + password + "@proxy.test:8080"})}, human)
	profile := r.Data.Profile
	if profile == nil || profile.ProxyID == nil || *profile.ProxyID == "" || len(r.State.Proxies) != 1 || !r.State.Proxies[0].HasPassword {
		t.Fatalf("missing redacted proxy: profile=%+v proxies=%+v", profile, r.State.Proxies)
	}
	b, _ := json.Marshal(r.State)
	if strings.Contains(string(b), password) {
		t.Fatal("public state leaked secret")
	}
	db, _ := os.ReadFile(filepath.Join(dir, "workspace.sqlite"))
	if strings.Contains(string(db), password) {
		t.Fatal("database leaked plaintext secret")
	}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	sessionID := started.Data.Session.ID
	lease := started.Data.Lease
	if lease == nil {
		t.Fatal("agent lease missing")
	}
	if len(browser.launches) != 1 || browser.launches[0].Proxy.Password != password {
		t.Fatal("proxy not restored for runtime")
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sessionID}, human)
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sessionID, Lease: lease, Action: &domain.BrowserAction{Type: "click", Selector: "#button"}}, agent)
	if code(e) != "stale_lease" {
		t.Fatalf("expected stale lease, got %v", e)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sessionID}, human)
	w.Close()
	reopened, e := workspace.New(dir, browser)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	state, e := reopened.State(context.Background())
	if e != nil || len(state.Profiles) != 1 || state.Profiles[0].Name != "研究账号" {
		t.Fatalf("restart state: %+v %v", state.Profiles, e)
	}
}
func TestProposalDedupResearchExportAndCheckpoint(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, e := workspace.New(dir, browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Publisher"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	sid, lease := started.Data.Session.ID, started.Data.Lease
	action := &domain.BrowserAction{Type: "click", Selector: "#publish"}
	proposalCmd := domain.Command{Type: "proposal.create", SessionID: sid, Lease: lease, RequestID: "publish-123", Title: "Publish reviewed draft", Action: action, Verification: &domain.Verification{Selector: "#receipt"}}
	first := run(t, w, proposalCmd, agent).Data.Proposal
	second := run(t, w, proposalCmd, agent).Data.Proposal
	if first.ID != second.ID {
		t.Fatal("duplicate proposal created")
	}
	changed := proposalCmd
	changed.Title = "different"
	_, e = w.Execute(context.Background(), changed, agent)
	if code(e) != "request_conflict" {
		t.Fatalf("expected conflict, got %v", e)
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	approved := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: first.ID}, human).Data.Proposal
	if approved.Status != "uncertain" || len(browser.actions) != 1 {
		t.Fatalf("approval: %+v actions=%d", approved, len(browser.actions))
	}
	run(t, w, domain.Command{Type: "proposal.approve", ProposalID: first.ID}, human)
	if len(browser.actions) != 1 {
		t.Fatal("proposal replayed")
	}
	browser.confirmed = true
	verified := run(t, w, domain.Command{Type: "proposal.verify", ProposalID: first.ID}, human).Data.Proposal
	if verified.Status != "confirmed" {
		t.Fatal("reconciliation failed")
	}
	href := "https://example.test/article"
	browser.records = []domain.ResearchRecord{{Text: "中文研究 🧭", Href: &href, SourceURL: browser.url}, {Text: "=HYPERLINK(\"https://evil.test\")", SourceURL: browser.url}}
	captured := run(t, w, domain.Command{Type: "session.extract", SessionID: sid, Input: raw(map[string]any{"name": "Research", "expectedCount": 2})}, human).Data
	collection := captured.Collection
	if captured.Added == nil || *captured.Added != 2 || captured.Duplicates == nil || *captured.Duplicates != 0 {
		t.Fatalf("capture counts: %+v", captured)
	}
	if collection.RecordCount != 2 || collection.Completeness != "partial" {
		t.Fatalf("collection: %+v", collection)
	}
	browser.records = append(browser.records, browser.records[0])
	appended := run(t, w, domain.Command{Type: "session.extract", SessionID: sid, Input: raw(map[string]any{"collectionId": collection.ID})}, human).Data
	updated := appended.Collection
	if appended.Added == nil || *appended.Added != 0 || appended.Duplicates == nil || *appended.Duplicates != 3 {
		t.Fatalf("append counts: %+v", appended)
	}
	if updated.RecordCount != 2 {
		t.Fatalf("dedup failed: %d", updated.RecordCount)
	}
	artifact := run(t, w, domain.Command{Type: "collection.export", CollectionID: collection.ID, Format: "csv"}, human).Data.Artifact
	path, _, mime, e := w.ArtifactFile(artifact.ID)
	if e != nil || !strings.Contains(mime, "csv") {
		t.Fatal(e)
	}
	export, _ := os.ReadFile(path)
	if !strings.Contains(string(export), "'=HYPERLINK") {
		t.Fatal("CSV formula not escaped")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sid}, human)
	os.WriteFile(filepath.Join(dir, "profiles", profile.ID, "website-state"), []byte("saved"), 0600)
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: profile.ID}, human).Data.Checkpoint
	restored := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID, Name: "Restored profile"}, human).Data.Profile
	if restored.ID == profile.ID || restored.Name == profile.Name {
		t.Fatal("restore did not clone identity")
	}
	file, _ := os.ReadFile(filepath.Join(dir, "profiles", restored.ID, "website-state"))
	if string(file) != "saved" {
		t.Fatal("restore lost state")
	}
	os.WriteFile(filepath.Join(dir, "checkpoints", checkpoint.ID, "profile", "website-state"), []byte("corrupt"), 0600)
	_, e = w.Execute(context.Background(), domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID, Name: "Restored profile"}, human)
	if code(e) != "checkpoint_corrupt" {
		t.Fatalf("expected corruption rejection, got %v", e)
	}
	original, _ := os.ReadFile(filepath.Join(dir, "profiles", profile.ID, "website-state"))
	if string(original) != "saved" {
		t.Fatal("corrupt restore changed original")
	}
}
func TestSQLiteExclusiveLock(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, e := workspace.New(dir, browser)
	if e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite.lock"))
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	_, e = db.Exec("PRAGMA busy_timeout=0; BEGIN EXCLUSIVE;")
	if e == nil {
		t.Fatal("second SQLite owner acquired held workspace lock")
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("PRAGMA busy_timeout=0; BEGIN EXCLUSIVE;"); e != nil {
		t.Fatalf("cannot hold legacy SQLite lock: %v", e)
	}
	_, e = workspace.New(dir, newFake())
	if code(e) != "workspace_in_use" {
		t.Fatalf("workspace opened under legacy SQLite lock: %v", e)
	}
	_, _ = db.Exec("ROLLBACK")
}
func TestTakeoverCancelsInFlightAndStaleQueuedInput(t *testing.T) {
	browser := newFake()
	browser.wait = true
	w, e := workspace.New(t.TempDir(), browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Shared"})}, human).Data.Profile
	start := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	sid, lease := start.Data.Session.ID, start.Data.Lease
	results := make(chan error, 2)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: lease, Action: &domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "private"}}, agent)
		results <- e
	}()
	<-browser.entered
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: lease, Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}}, agent)
		results <- e
	}()
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	first, second := <-results, <-results
	if code(first) != "action_interrupted" && code(second) != "action_interrupted" {
		t.Fatalf("inflight was not interrupted: %v %v", first, second)
	}
	if len(browser.actions) != 1 {
		t.Fatalf("queued stale action dispatched: %d", len(browser.actions))
	}
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: lease, Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}}, agent)
	if code(e) != "stale_lease" {
		t.Fatalf("stale lease accepted: %v", e)
	}
}
func TestCleanupReservationAndQuickDisposal(t *testing.T) {
	browser := newFake()
	w, e := workspace.New(t.TempDir(), browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	quick := run(t, w, domain.Command{Type: "session.quick", URL: "https://example.test", Engine: "chromium"}, agent)
	sid, lease := quick.Data.Session.ID, quick.Data.Lease
	browser.stopFailure = true
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: sid, Lease: lease}, agent)
	if code(e) != "browser_stop_failed" {
		t.Fatalf("expected cleanup failure: %v", e)
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(state.Profiles) != 1 || !state.Sessions[0].CleanupPending {
		t.Fatal("failed cleanup did not reserve quick state")
	}
	browser.stopFailure = false
	run(t, w, domain.Command{Type: "session.stop", SessionID: sid, Lease: lease}, agent)
	state, e = w.State(context.Background())
	if e != nil || len(state.Profiles) != 0 {
		t.Fatalf("quick data retained after cleanup: %+v %v", state.Profiles, e)
	}
}

func TestReadsLegacySQLiteAndProxyKeyLayout(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	secretKey := make([]byte, 32)
	if _, e := rand.Read(secretKey); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "workspace.key"), secretKey, 0600); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE documents (kind TEXT NOT NULL,id TEXT NOT NULL,data TEXT NOT NULL,secret TEXT,PRIMARY KEY(kind,id));`)
	if e != nil {
		t.Fatal(e)
	}
	profileID := "11111111-1111-4111-8111-111111111111"
	profile := map[string]any{"id": profileID, "name": "Legacy profile", "notes": "", "tags": []string{}, "color": "#4f8a70", "engine": "chromium", "locale": "en-US", "timezone": "UTC", "viewport": domain.Viewport{Width: 1365, Height: 900}, "seed": 123, "interaction": "natural", "proxy": map[string]any{"server": "http://proxy.test:8080", "hasPassword": true}, "startUrl": "about:blank", "createdAt": "2026-10-01T00:00:00.000Z", "updatedAt": "2026-10-01T00:00:00.000Z"}
	body, _ := json.Marshal(profile)
	plain := []byte(`{"server":"http://proxy.test:8080","password":"legacy-secret"}`)
	block, e := aes.NewCipher(secretKey)
	if e != nil {
		t.Fatal(e)
	}
	g, e := cipher.NewGCM(block)
	if e != nil {
		t.Fatal(e)
	}
	iv := make([]byte, 12)
	rand.Read(iv)
	sealed := g.Seal(nil, iv, plain, nil)
	legacyBytes := append(append(append([]byte{}, iv...), sealed[len(sealed)-16:]...), sealed[:len(sealed)-16]...)
	encrypted := base64.StdEncoding.EncodeToString(legacyBytes)
	_, e = db.Exec("INSERT INTO documents(kind,id,data,secret) VALUES(?,?,?,?)", "profile", profileID, string(body), encrypted)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	if e = os.MkdirAll(filepath.Join(dir, "profiles", profileID), 0700); e != nil {
		t.Fatal(e)
	}
	browser := newFake()
	w, e := workspace.New(dir, browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	state, e := w.State(context.Background())
	if e != nil || len(state.Profiles) != 1 || state.Profiles[0].Name != "Legacy profile" {
		t.Fatalf("legacy state: %+v %v", state.Profiles, e)
	}
	run(t, w, domain.Command{Type: "session.start", ProfileID: profileID}, human)
	if len(browser.launches) != 1 || browser.launches[0].Proxy == nil || browser.launches[0].Proxy.Password != "legacy-secret" {
		t.Fatal("legacy AES-GCM proxy could not be decrypted")
	}
}

type fakeCodeError struct{}

func (fakeCodeError) Error() string        { return "Session closed" }
func (fakeCodeError) CodeValue() string    { return "SESSION_CLOSED" }
func (fakeCodeError) MessageValue() string { return "Session closed" }
func TestLostBrowserAndConcurrentApproval(t *testing.T) {
	browser := newFake()
	w, e := workspace.New(t.TempDir(), browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Publish"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	sid, lease := started.Data.Session.ID, started.Data.Lease
	proposal := run(t, w, domain.Command{Type: "proposal.create", SessionID: sid, Lease: lease, Title: "Publish", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}, Verification: &domain.Verification{Selector: "#receipt"}}, agent).Data.Proposal
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			_, _ = w.Execute(context.Background(), domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}, human)
		}()
	}
	wg.Wait()
	if len(browser.actions) != 1 {
		t.Fatalf("concurrent approval dispatched %d actions", len(browser.actions))
	}
	browser.closed = true
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if state.Sessions[0].Status != "stopped" || state.Sessions[0].Control != "attention" {
		t.Fatalf("browser loss not reflected: %+v", state.Sessions[0])
	}
}

func TestProposalReceiptCrashRecovery(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Crash recovery"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	prepared := make([]string, 2)
	for index := range prepared {
		proposal := run(t, w, domain.Command{
			Type: "proposal.create", SessionID: started.Data.Session.ID, Lease: started.Data.Lease,
			Title: "Review before dispatch", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"},
			Verification: &domain.Verification{Selector: "#receipt"},
		}, agent).Data.Proposal
		prepared[index] = proposal.ID
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	setStatus := func(kind, id, status string) {
		t.Helper()
		var encoded string
		query, args := "SELECT data FROM documents WHERE kind=? AND id=?", []any{kind, id}
		if kind == "operation" {
			query, args = "SELECT data FROM operations WHERE id=?", []any{id}
		}
		if err := db.QueryRow(query, args...).Scan(&encoded); err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(encoded), &value); err != nil {
			t.Fatal(err)
		}
		value["status"] = status
		updated, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		query, args = "UPDATE documents SET data=? WHERE kind=? AND id=?", []any{string(updated), kind, id}
		if kind == "operation" {
			query, args = "UPDATE operations SET data=?,status=? WHERE id=?", []any{string(updated), status, id}
		}
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// These are the two half-written states possible with the old independent
	// updates. Neither may be reported as a confirmed website write.
	setStatus("proposal", prepared[0], "executing")
	setStatus("operation", prepared[1], "running")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	state, err := restarted.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range prepared {
		var proposalStatus, operationStatus string
		for _, proposal := range state.Proposals {
			if proposal.ID == id {
				proposalStatus = proposal.Status
			}
		}
		for _, operation := range state.Operations {
			if operation.ID == id {
				operationStatus = operation.Status
			}
		}
		if proposalStatus != "uncertain" || operationStatus != "uncertain" {
			t.Fatalf("partial proposal state %s recovered as proposal=%s operation=%s", id, proposalStatus, operationStatus)
		}
	}
}

func TestConcurrentApprovalAndRejectionKeepReceiptConsistent(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Competing decisions"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	proposal := run(t, w, domain.Command{
		Type: "proposal.create", SessionID: started.Data.Session.ID, Lease: started.Data.Lease,
		Title: "Submit", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"},
		Verification: &domain.Verification{Selector: "#receipt"},
	}, agent).Data.Proposal
	run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
	var group sync.WaitGroup
	group.Add(2)
	for _, action := range []string{"proposal.approve", "proposal.reject"} {
		go func() {
			defer group.Done()
			_, _ = w.Execute(context.Background(), domain.Command{Type: action, ProposalID: proposal.ID}, human)
		}()
	}
	group.Wait()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var proposalStatus, operationStatus string
	for _, value := range state.Proposals {
		if value.ID == proposal.ID {
			proposalStatus = value.Status
		}
	}
	for _, value := range state.Operations {
		if value.ID == proposal.ID {
			operationStatus = value.Status
		}
	}
	browser.mu.Lock()
	actions := len(browser.actions)
	browser.mu.Unlock()
	if proposalStatus == "rejected" && operationStatus == "failed" && actions == 0 {
		return
	}
	if proposalStatus == "uncertain" && operationStatus == "uncertain" && actions == 1 {
		return
	}
	t.Fatalf("inconsistent concurrent decision: proposal=%s operation=%s actions=%d", proposalStatus, operationStatus, actions)
}

func TestConcurrentFleetReservation(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	a := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "A"})}, human).Data.Profile
	b := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "B"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, profile := range []*domain.Profile{a, b} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: id}, human)
			results <- err
		}(profile.ID)
	}
	wg.Wait()
	close(results)
	success, busy := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if code(err) == "capacity_exceeded" {
			busy++
		} else {
			t.Fatalf("unexpected start error: %v", err)
		}
	}
	if success != 1 || busy != 1 {
		t.Fatalf("fleet cap race: success=%d busy=%d", success, busy)
	}
}

func TestMaximumUnicodeProfileNameCopyAndRestore(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	name := strings.Repeat("🙂", 50)
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": name})}, human).Data.Profile
	duplicate := run(t, w, domain.Command{Type: "profile.duplicate", ProfileID: profile.ID}, human).Data.Profile
	if duplicate == nil || duplicate.Name == "" {
		t.Fatal("failed Unicode duplicate")
	}
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: profile.ID}, human).Data.Checkpoint
	restored := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID, Name: "Restored profile"}, human).Data.Profile
	if restored == nil || restored.Name == "" {
		t.Fatal("failed Unicode restore")
	}
}

func TestCollectionPublicURLsPreserveProvenanceWithoutCredentials(t *testing.T) {
	browser := newFake()
	source := "https://user:secret@example.test/Path%2fCase?q=%2F#Here"
	href := "//person:pass@example.test/article?x=1"
	browser.records = []domain.ResearchRecord{{Text: "source", SourceURL: source, Href: &href}}
	w, e := workspace.New(t.TempDir(), browser)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Research"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	collection := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(map[string]any{})}, human).Data.Collection
	r := run(t, w, domain.Command{Type: "collection.records", CollectionID: collection.ID}, human).Data.CollectionRecords.Items[0]
	if r.SourceURL != "https://example.test/Path%2fCase?q=%2F#Here" || r.Href == nil || *r.Href != "//example.test/article?x=1" {
		t.Fatalf("URL redaction changed provenance: %+v", r)
	}
	b, _ := json.Marshal(collection)
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), "pass@") {
		t.Fatal("credentials leaked")
	}
}

func (f *fakeBrowser) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "page-1", Revision: 1, URL: f.url, Title: "Research"}, nil
}
func (*fakeBrowser) Evaluate(context.Context, string, domain.EvaluateInput) (domain.EvaluationResult, error) {
	return domain.EvaluationResult{}, wave2NotImplemented()
}
func (*fakeBrowser) Console(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, wave2NotImplemented()
}
func (*fakeBrowser) Network(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, wave2NotImplemented()
}
func (*fakeBrowser) Downloads(context.Context, string) ([]domain.Download, error) {
	return nil, wave2NotImplemented()
}
func (*fakeBrowser) RespondDialog(context.Context, string, domain.DialogResponse) error {
	return wave2NotImplemented()
}
func (*fakeBrowser) CDPEndpoint(context.Context, string) (string, error) {
	return "", wave2NotImplemented()
}
func wave2NotImplemented() error {
	return &workspace.Error{Code: "not_implemented", Message: "Wave 2 runtime is not implemented.", StatusCode: 501}
}
