package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func taskConfig(profileID string) domain.TaskConfig {
	return domain.TaskConfig{Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profileID, Parameters: map[string]string{"query": "000123中文"}, Source: domain.SourceSpec{URL: "https://example.test/research"}, Collection: domain.CollectionSpec{Rows: "[data-record]", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"}, {Name: "title", Type: "string", Source: domain.FieldSource{Selector: "h2", Read: "text"}, Required: true, Normalize: "none"}}, Next: domain.PaginationSpec{Kind: "none"}}, Limits: domain.DefaultRunLimits(), AllowedOrigins: []string{"https://example.test"}, InputMode: "rules", Formats: []string{"json"}}
}
func TestTaskSaveIsIdempotentStrictAndDurable(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portal"})}, human).Data.Profile
	c := domain.Command{Type: "task.save", RequestID: "save-task", Input: raw(map[string]any{"name": "Invoices", "config": taskConfig(profile.ID)})}
	first := run(t, w, c, human).Data.Task
	if first == nil || first.Revision != 1 || first.Config.Parameters["query"] != "000123中文" {
		t.Fatalf("saved task: %+v", first)
	}
	second := run(t, w, c, human).Data.Task
	if second.ID != first.ID {
		t.Fatal("retry created another task")
	}
	c.Input = raw(map[string]any{"name": "Changed", "config": taskConfig(profile.ID)})
	if _, e = w.Execute(context.Background(), c, human); code(e) != "idempotency_conflict" {
		t.Fatalf("changed retry: %v", e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	w, e = workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	got := run(t, w, domain.Command{Type: "task.get", TaskID: first.ID}, human).Data.Task
	if got.Name != "Invoices" || got.Config.Parameters["query"] != "000123中文" {
		t.Fatalf("lost task: %+v", got)
	}
}

type collectingBrowser struct {
	*fakeBrowser
	captures int
}

func (b *collectingBrowser) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{Value: "", PageID: "page-1", Revision: 1, Kind: "text"}, nil
}
func (b *collectingBrowser) CapturePage(ctx context.Context, sid string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	b.captures++
	n := b.captures
	b.mu.Unlock()
	value := "000012345678901234567890"
	title := "中文 invoice"
	capture := domain.PageCapture{URL: "https://example.test/research", PageID: "page-1", Revision: 1, CapturedAt: "2026-10-03T00:00:00Z", SchemaMatched: true, Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {Value: &value}, "title": {Value: &title}}}}}
	if n == 1 {
		capture.NextAvailable = true
		capture.NextURL = "https://example.test/research?page=2"
	} else {
		capture.URL = "https://example.test/research?page=2"
		value = "second"
		capture.Records[0].Fields["id"] = domain.CapturedField{Value: &value}
	}
	return capture, nil
}
func waitRun(t *testing.T, w *workspace.Workspace, id string, want string) *domain.Run {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		r := run(t, w, domain.Command{Type: "run.get", RunID: id}, human).Data.Run
		if r.Status == domain.RunStatus(want) {
			return r
		}
		if r.Status == "failed" {
			t.Fatalf("run failed: %+v", r)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run did not reach %s", want)
	return nil
}
func TestRunCollectsPagesDurablyAndStartRetryDoesNotRepeat(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portal"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: "a.next"}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Invoices", "config": config})}, human).Data.Task
	start := domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}
	first := run(t, w, start, human).Data.Run
	if first == nil {
		t.Fatal("missing run")
	}
	again := run(t, w, start, human).Data.Run
	if first.ID != again.ID {
		t.Fatal("duplicate run")
	}
	finished := waitRun(t, w, first.ID, "completed")
	if finished.Progress.Pages != 2 || finished.Progress.Records != 2 || finished.Result.Completeness != "complete-within-scope" {
		t.Fatalf("wrong result: %+v", finished)
	}
	rows := run(t, w, domain.Command{Type: "run.records", RunID: first.ID, Input: raw(map[string]any{"limit": 1})}, human).Data.Records
	if rows.Total != 2 || len(rows.Items) != 1 || rows.NextCursor == "" || *rows.Items[0].Fields["id"].Value != "000012345678901234567890" {
		t.Fatalf("bad page: %+v", rows)
	}
	next := run(t, w, domain.Command{Type: "run.records", RunID: first.ID, Input: raw(map[string]any{"limit": 1, "cursor": rows.NextCursor})}, human).Data.Records
	if len(next.Items) != 1 || *next.Items[0].Fields["id"].Value != "second" {
		t.Fatalf("bad next page: %+v", next)
	}
}

type lateCaptureBrowser struct {
	*collectingBrowser
	entered   chan struct{}
	cancelled chan struct{}
	release   chan struct{}
}

func (b *lateCaptureBrowser) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	close(b.entered)
	<-ctx.Done()
	close(b.cancelled)
	<-b.release
	v := "late"
	return domain.PageCapture{URL: "https://example.test/research", SchemaMatched: true, Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {Value: &v}, "title": {Value: &v}}}}}, nil
}
func TestPauseFencesLateCaptureAndExplicitResumeSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	b := &lateCaptureBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, entered: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{})}
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Pause"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Pause", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	select {
	case <-b.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("capture did not start")
	}
	result := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "pause"}, human)
		result <- e
	}()
	select {
	case <-b.cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("pause did not cancel browser input")
	}
	close(b.release)
	if e := <-result; e != nil {
		t.Fatal(e)
	}
	paused := waitRun(t, w, r.ID, "paused")
	if paused.Progress.Records != 0 {
		t.Fatal("late capture committed")
	}
	if paused.Epoch <= r.Epoch {
		t.Fatal("pause did not revoke worker epoch")
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	w, e = workspace.New(dir, &collectingBrowser{fakeBrowser: newFake()})
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	got := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
	if got.Status != "paused" || got.Progress.Records != 0 {
		t.Fatalf("bad recovery: %+v", got)
	}
	if _, e = w.Execute(context.Background(), domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "stale", Input: raw(map[string]any{"expectedEpoch": paused.Epoch})}, human); code(e) != "run_state_conflict" {
		t.Fatalf("old resume accepted: %v", e)
	}
	run(t, w, domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "resume", Input: raw(map[string]any{"expectedEpoch": got.Epoch})}, human)
	waitRun(t, w, r.ID, "completed")
}

func TestPreviewDoesNotActAndPartialComparisonNeverClaimsRemoval(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Preview"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	session := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session
	preview := run(t, w, domain.Command{Type: "task.preview", SessionID: session.ID, Input: raw(map[string]any{"config": config})}, human).Data.Preview
	if preview == nil || len(preview.Records) != 1 {
		t.Fatal("missing preview")
	}
	b.mu.Lock()
	actions := len(b.actions)
	b.mu.Unlock()
	if actions != 0 {
		t.Fatal("preview issued browser input")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Results", "config": config})}, human).Data.Task
	first := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	done := waitRun(t, w, first.ID, "completed")
	run(t, w, domain.Command{Type: "run.accept", RunID: first.ID, RequestID: "accept", Input: raw(map[string]any{"expectedResultRevision": done.Result.Revision, "acknowledgePartial": true})}, human)
	second := run(t, w, domain.Command{Type: "run.repeat", RunID: first.ID, RequestID: "repeat"}, human).Data.Run
	waitRun(t, w, second.ID, "completed")
	comparison := run(t, w, domain.Command{Type: "run.compare", RunID: second.ID}, human).Data.Comparison
	if comparison == nil || !comparison.Compatible || comparison.Counts["removed"] != 0 {
		t.Fatalf("unsafe comparison: %+v", comparison)
	}
	artifact := run(t, w, domain.Command{Type: "run.export", RunID: second.ID, Format: "json", RequestID: "export"}, human).Data.Artifact
	if artifact == nil || artifact.Bytes == 0 {
		t.Fatal("missing result packet")
	}
}

func TestExistingWorkspaceMissingOrWrongKeyFailsClosedAndCanRecover(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Private", "proxy": map[string]any{"server": "http://proxy.test:8080", "password": "private-value"}})}, human)
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	keyPath := filepath.Join(dir, "workspace.key")
	key, e := os.ReadFile(keyPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(keyPath); e != nil {
		t.Fatal(e)
	}
	if opened, e := workspace.New(dir, newFake()); code(e) != "workspace_key_missing" {
		if opened != nil {
			opened.Close()
		}
		t.Fatalf("missing key did not fail closed: %v", e)
	}
	if _, e = os.Stat(keyPath); !os.IsNotExist(e) {
		t.Fatal("missing key was replaced")
	}
	wrong := make([]byte, 32)
	if e = os.WriteFile(keyPath, wrong, 0600); e != nil {
		t.Fatal(e)
	}
	if opened, e := workspace.New(dir, newFake()); code(e) != "invalid_workspace_key" {
		if opened != nil {
			opened.Close()
		}
		t.Fatalf("wrong key accepted: %v", e)
	}
	if e = os.WriteFile(keyPath, key, 0600); e != nil {
		t.Fatal(e)
	}
	w, e = workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	state, e := w.State(context.Background())
	if e != nil || len(state.Profiles) != 1 {
		t.Fatal("original data not recoverable", e)
	}
}
func TestSessionExtractionEnforcesAgentLease(t *testing.T) {
	b := newFake()
	b.records = []domain.ResearchRecord{{Text: "owned"}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Lease"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent).Data
	c := domain.Command{Type: "session.extract", SessionID: started.Session.ID, Input: raw(map[string]any{})}
	if _, e = w.Execute(context.Background(), c, agent); code(e) != "lease_required" {
		t.Fatalf("lease-less capture: %v", e)
	}
	c.Lease = started.Lease
	if got := run(t, w, c, agent).Data.Collection; len(got.Records) != 1 {
		t.Fatal("valid lease failed")
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Session.ID}, human)
	if _, e = w.Execute(context.Background(), c, agent); code(e) != "stale_lease" {
		t.Fatalf("revoked lease capture: %v", e)
	}
}

type bindingBrowser struct {
	*collectingBrowser
	value   string
	rewrite bool
}

func (b *bindingBrowser) ReadBindingTarget(_ context.Context, _ string, target domain.BindingTarget) (domain.BindingValue, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return domain.BindingValue{Value: b.value, PageID: "page-1", Revision: 1, Kind: "text"}, nil
}
func (b *bindingBrowser) Act(ctx context.Context, id string, a domain.BrowserAction, p ...domain.InputPolicy) error {
	b.mu.Lock()
	if a.Type == "fill" {
		b.value = a.Text
		if b.rewrite {
			b.value = "altered"
		}
	}
	b.mu.Unlock()
	return b.fakeBrowser.Act(ctx, id, a, p...)
}
func TestExactBindingsRetainUnicodeAndJournalMismatchWithoutReplay(t *testing.T) {
	b := &bindingBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Exact"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session
	value := "00012345678901234567890\n中文 é 👩‍🚀"
	c := domain.Command{Type: "session.bind", SessionID: s.ID, RequestID: "binding", Input: raw(domain.FieldBinding{Selector: "#filter", Value: domain.ValueRef{Kind: "text", Text: &value}})}
	receipt := run(t, w, c, human).Data.Binding
	if receipt == nil || !receipt.Verified || receipt.OperationID == "" {
		t.Fatalf("no verified binding receipt: %+v", receipt)
	}
	run(t, w, c, human)
	b.mu.Lock()
	count := len(b.actions)
	b.rewrite = true
	b.mu.Unlock()
	if count != 1 {
		t.Fatal("binding retried browser input")
	}
	c.RequestID = "mismatch"
	if _, e = w.Execute(context.Background(), c, human); code(e) != "binding_mismatch" {
		t.Fatalf("rewrite not caught: %v", e)
	}
	result := run(t, w, c, human).Data.Binding
	if result.Verified {
		t.Fatal("mismatched binding retry claimed success")
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	data := string(raw(state.Operations))
	if strings.Contains(data, "000123456789") || strings.Contains(data, "altered") {
		t.Fatal("exact data leaked into operation log")
	}
}

type scriptedCaptureBrowser struct {
	*collectingBrowser
	pages []domain.PageCapture
}

func (b *scriptedCaptureBrowser) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	index := min(b.captures, len(b.pages)-1)
	b.captures++
	return b.pages[index], nil
}
func capturedPage(key, title, next string) domain.PageCapture {
	return domain.PageCapture{URL: "https://example.test/research", PageID: "page", Revision: 1, CapturedAt: time.Now().Format(time.RFC3339Nano), SchemaMatched: true, NextAvailable: next != "", NextURL: next, Records: []domain.CapturedRecord{{ID: "fresh-runtime-id", Fields: map[string]domain.CapturedField{"id": {Value: &key}, "title": {Value: &title}}}}}
}
func TestRunPreservesConflictsBoundsAndDetectsRepeatedContent(t *testing.T) {
	for _, scenario := range []struct {
		name               string
		pages              []domain.PageCapture
		limit              int
		status, reason     string
		records, conflicts int
	}{
		{"conflict", []domain.PageCapture{capturedPage("same", "first", "https://example.test/research?page=2"), capturedPage("same", "changed", "")}, 20, "completed", "source_exhausted", 2, 1},
		{"page cap", []domain.PageCapture{capturedPage("same", "first", "https://example.test/research?page=2")}, 1, "completed", "page_limit", 1, 0},
		{"repeated content", []domain.PageCapture{capturedPage("same", "first", "https://example.test/research?page=2"), capturedPage("same", "first", "https://example.test/research?page=3")}, 20, "waiting-human", "pagination_loop", 1, 0},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			b := &scriptedCaptureBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, pages: scenario.pages}
			w, e := workspace.New(t.TempDir(), b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": scenario.name})}, human).Data.Profile
			config := taskConfig(profile.ID)
			config.Collection.Next = domain.PaginationSpec{Kind: "next-link", Selector: ".next"}
			config.Limits.MaxPages = scenario.limit
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": scenario.name, "config": config})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			done := waitRun(t, w, r.ID, scenario.status)
			if done.Result.StopReason != scenario.reason || done.Result.Completeness != "partial" || done.Progress.Records != scenario.records || done.Progress.Conflicts != scenario.conflicts {
				t.Fatalf("incorrect bounded/conflict result: %+v", done)
			}
			records := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
			if len(records.Items) != scenario.records {
				t.Fatal("committed result lost")
			}
		})
	}
}

type taskAttentionError struct{}

func (taskAttentionError) Error() string        { return "sign in" }
func (taskAttentionError) CodeValue() string    { return "AUTH_ATTENTION" }
func (taskAttentionError) MessageValue() string { return "Sign in to continue." }

type attentionBrowser struct {
	*collectingBrowser
	needsHuman bool
}

func (b *attentionBrowser) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	needs := b.needsHuman
	b.needsHuman = false
	b.mu.Unlock()
	if needs {
		return domain.PageCapture{}, taskAttentionError{}
	}
	return b.collectingBrowser.CapturePage(ctx, id, in)
}
func TestHumanAttentionRequiresCurrentNoteAndResumesSameSession(t *testing.T) {
	b := &attentionBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, needsHuman: true}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Attention"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Attention", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	waiting := waitRun(t, w, r.ID, "waiting-human")
	if waiting.Attention == nil || waiting.SessionID == "" {
		t.Fatal("missing actionable attention")
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: waiting.SessionID}, human)
	c := domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "resume", Input: raw(map[string]any{"expectedEpoch": waiting.Epoch, "attentionId": waiting.Attention.ID})}
	if _, e = w.Execute(context.Background(), c, human); code(e) != "attention_required" {
		t.Fatalf("missing note accepted: %v", e)
	}
	c.Input = raw(map[string]any{"expectedEpoch": waiting.Epoch, "attentionId": waiting.Attention.ID, "note": "Signed in and checked the source."})
	run(t, w, c, human)
	done := waitRun(t, w, r.ID, "completed")
	if done.SessionID != waiting.SessionID || done.Attention.ResolvedBy != human.ID || done.Attention.Note == "" {
		t.Fatalf("handoff context lost: %+v", done)
	}
}

type safeLaunchError struct{}

func (safeLaunchError) Error() string {
	return "scope violation at https://user:credential@example.test /private/browser ws://127.0.0.1:1234/devtools"
}
func (safeLaunchError) CodeValue() string      { return "SCOPE_VIOLATION" }
func (e safeLaunchError) MessageValue() string { return e.Error() }

type failingTaskLaunch struct{ *collectingBrowser }

func (b *failingTaskLaunch) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, safeLaunchError{}
}
func TestRunStartupPreservesActionableCategoryWithoutRawDiagnostics(t *testing.T) {
	b := &failingTaskLaunch{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Scoped source"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Scoped source", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	waiting := waitRun(t, w, r.ID, "waiting-human")
	if waiting.Result.StopReason != "scope_violation" || waiting.Attention == nil || waiting.Attention.Code != "scope_violation" || waiting.SessionID == "" {
		t.Fatalf("actionable startup identity lost: %+v", waiting)
	}
	for _, secret := range []string{"credential", "/private/browser", "devtools"} {
		if strings.Contains(waiting.LastError, secret) || strings.Contains(waiting.Attention.Message, secret) {
			t.Fatalf("raw diagnostic leaked: %+v", waiting)
		}
	}
	if !strings.Contains(strings.ToLower(waiting.LastError), "allowed origins") {
		t.Fatalf("no recovery instruction: %s", waiting.LastError)
	}
}

type readinessBrowser struct {
	*bindingBrowser
	ready bool
	login bool
}

func (b *readinessBrowser) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	ready, login := b.ready, b.login
	b.mu.Unlock()
	if !ready {
		if login {
			return domain.PageCapture{}, taskAttentionError{}
		}
		select {
		case <-ctx.Done():
			return domain.PageCapture{}, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		b.mu.Lock()
		b.ready = true
		b.mu.Unlock()
		return domain.PageCapture{URL: "https://example.test/research", PageID: "page-1", Revision: 1, Records: []domain.CapturedRecord{}, Issues: []string{"unsaved_pre_filter_schema"}}, nil
	}
	return b.collectingBrowser.CapturePage(ctx, id, in)
}
func (b *readinessBrowser) ReadBindingTarget(ctx context.Context, id string, target domain.BindingTarget) (domain.BindingValue, error) {
	b.mu.Lock()
	ready := b.ready
	b.mu.Unlock()
	if !ready {
		return domain.BindingValue{}, errors.New("the delayed form is not ready")
	}
	return b.bindingBrowser.ReadBindingTarget(ctx, id, target)
}
func TestRunChecksReadinessAndLoginBeforeBindingWithoutSavingPreFilterRows(t *testing.T) {
	for _, login := range []bool{false, true} {
		t.Run(fmt.Sprint(login), func(t *testing.T) {
			b := &readinessBrowser{bindingBrowser: &bindingBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}, login: login}
			w, e := workspace.New(t.TempDir(), b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Delayed form"})}, human).Data.Profile
			config := taskConfig(profile.ID)
			config.Source.Ready = &domain.PageCondition{Selector: "#form", State: "visible"}
			config.Source.AuthAttention = &domain.PageCondition{Selector: "#login", State: "visible"}
			config.Source.Bindings = []domain.FieldBinding{{Selector: "#query", Value: domain.ValueRef{Kind: "parameter", Name: "query"}}}
			config.Source.ApplyFilter = &domain.FilterAction{Selector: "#search", Ready: &domain.PageCondition{Selector: "[data-record]", State: "visible"}}
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Ready", "config": config})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			status := "completed"
			if login {
				status = "waiting-human"
			}
			result := waitRun(t, w, r.ID, status)
			b.mu.Lock()
			fills := 0
			for _, a := range b.actions {
				if a.Type == "fill" {
					fills++
				}
			}
			b.mu.Unlock()
			if login {
				if result.Result.StopReason != "auth_attention" || fills != 0 || result.Progress.Records != 0 {
					t.Fatalf("login was not gated: %+v", result)
				}
			} else if fills != 1 || result.Progress.Pages != 1 || result.Progress.Records != 1 || len(result.Result.Issues) != 0 {
				t.Fatalf("pre-filter data was committed or binding ran too soon: %+v", result)
			}
		})
	}
}
func TestHumanWaitClockProjectsLiveWithoutDoubleCounting(t *testing.T) {
	b := &attentionBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, needsHuman: true}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Clock"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Clock", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	waiting := waitRun(t, w, r.ID, "waiting-human")
	time.Sleep(230 * time.Millisecond)
	live := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
	if live.Clocks.HumanWaitMS < 200 {
		t.Fatalf("human wait clock is frozen: %d", live.Clocks.HumanWaitMS)
	}
	run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human)
	run(t, w, domain.Command{Type: "run.resume", RunID: r.ID, RequestID: "resume", Input: raw(map[string]any{"expectedEpoch": waiting.Epoch, "attentionId": waiting.Attention.ID, "note": "Signed in."})}, human)
	done := waitRun(t, w, r.ID, "completed")
	begin, e := time.Parse(time.RFC3339Nano, done.Attention.CreatedAt)
	if e != nil {
		t.Fatal(e)
	}
	end, e := time.Parse(time.RFC3339Nano, done.Attention.ResolvedAt)
	if e != nil {
		t.Fatal(e)
	}
	if done.Clocks.HumanWaitMS != end.Sub(begin).Milliseconds() {
		t.Fatalf("wait clock double counted: %d versus %d", done.Clocks.HumanWaitMS, end.Sub(begin).Milliseconds())
	}
}

func TestQueuedRunIgnoresProfileRenameAndProxyCiphertextNonce(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	busyProfile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Busy"})}, human).Data.Profile
	busy := run(t, w, domain.Command{Type: "session.start", ProfileID: busyProfile.ID}, human).Data.Session
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Portal", "proxy": map[string]any{"server": "http://proxy.test:8080", "password": "private-value"}})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Stable identity", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	run(t, w, domain.Command{Type: "profile.update", ProfileID: profile.ID, Input: raw(map[string]any{"name": "Renamed portal"})}, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: busy.ID}, human)
	done := waitRun(t, w, r.ID, "completed")
	if done.Progress.Records != 1 {
		t.Fatalf("unchanged semantic identity was rejected: %+v", done)
	}
}

type redirectedSourceBrowser struct{ *bindingBrowser }

func (b *redirectedSourceBrowser) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{URL: b.url, SchemaMatched: true, Records: []domain.CapturedRecord{}}, nil
}
func TestUnexpectedSourceIsRejectedBeforeInputWithoutOptionalConditions(t *testing.T) {
	b := &redirectedSourceBrowser{bindingBrowser: &bindingBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}}
	b.url = "https://example.test/login"
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Redirect"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Source.Bindings = []domain.FieldBinding{{Selector: "#query", Value: domain.ValueRef{Kind: "parameter", Name: "query"}}}
	config.Source.ApplyFilter = &domain.FilterAction{Selector: "#search"}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Redirect", "config": config})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	waiting := waitRun(t, w, r.ID, "waiting-human")
	if waiting.Result.StopReason != "source_mismatch" {
		t.Fatalf("source mismatch lost: %+v", waiting)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.actions {
		if a.Type == "fill" || a.Type == "click" {
			t.Fatalf("unexpected source received input: %s", a.Type)
		}
	}
}

type cumulativeBrowser struct{ *collectingBrowser }

func (b *cumulativeBrowser) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	b.captures++
	page := b.captures
	b.mu.Unlock()
	keys := []string{"A", "B", "C"}
	if page > 1 {
		keys = append(keys, "D", "E")
	}
	capture := domain.PageCapture{URL: "https://example.test/research", PageID: "page-1", Revision: 1, SchemaMatched: true, CapturedAt: time.Now().Format(time.RFC3339Nano), NextAvailable: page == 1, Records: []domain.CapturedRecord{}}
	if len(keys) > in.Limit {
		capture.Truncated = true
		keys = keys[:in.Limit]
	}
	for _, key := range keys {
		v := key
		capture.Records = append(capture.Records, domain.CapturedRecord{Fields: map[string]domain.CapturedField{"id": {Value: &v}, "title": {Value: &v}}})
	}
	return capture, nil
}
func TestLoadMoreDeduplicatesBeforeApplyingRemainingRecordBudget(t *testing.T) {
	b := &cumulativeBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cumulative"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Limits.MaxRecords = 5
	config.Collection.Next = domain.PaginationSpec{Kind: "load-more", Selector: "#more"}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Cumulative", "config": config})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	done := waitRun(t, w, r.ID, "completed")
	if done.Progress.Records != 5 || done.Progress.Duplicates != 3 || done.Result.Completeness != "complete-within-scope" {
		t.Fatalf("fitting cumulative rows were dropped: %+v", done)
	}
	rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
	got := ""
	for _, row := range rows.Items {
		got += *row.Fields["id"].Value
	}
	if got != "ABCDE" {
		t.Fatalf("lost rows: %s", got)
	}
}

func TestPauseFinishesAfterRequestClientDisconnects(t *testing.T) {
	for _, operation := range []string{"pause", "cancel"} {
		t.Run(operation, func(t *testing.T) {
			target := "paused"
			if operation == "cancel" {
				target = "cancelled"
			}

			b := &lateCaptureBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, entered: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{})}
			w, e := workspace.New(t.TempDir(), b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Disconnect"})}, human).Data.Profile
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Disconnect", "config": taskConfig(profile.ID)})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			select {
			case <-b.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("capture did not start")
			}
			ctx, cancel := context.WithCancel(context.Background())
			c := domain.Command{Type: "run." + operation, RunID: r.ID, RequestID: "control"}
			response := make(chan error, 1)
			go func() { _, e := w.Execute(ctx, c, human); response <- e }()
			select {
			case <-b.cancelled:
			case <-time.After(3 * time.Second):
				t.Fatal("pause did not cancel input")
			}
			cancel()
			if e := <-response; !errors.Is(e, context.Canceled) {
				t.Fatalf("request did not disconnect: %v", e)
			}
			if operation == "cancel" {
				if _, err := w.Execute(context.Background(), domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "undo-cancel"}, human); code(err) != "run_state_conflict" {
					t.Fatalf("cancellation was undone by pause: %v", err)
				}
			}
			close(b.release)
			paused := waitRun(t, w, r.ID, target)
			if paused.Progress.Records != 0 {
				t.Fatal("late rows committed")
			}
			retried := run(t, w, c, human).Data.Run
			if retried.Status != domain.RunStatus(target) || retried.Epoch != paused.Epoch {
				t.Fatalf("idempotent retry returned stuck transition: %+v", retried)
			}

		})
	}
}

func TestTaskOriginsUseBrowserCanonicalPortsHostnamesAndAddresses(t *testing.T) {
	cases := []struct{ raw, want string }{{"https://EXAMPLE.test:443", "https://example.test"}, {"http://EXAMPLE.test:080", "http://example.test"}, {"https://bücher.test:443", "https://xn--bcher-kva.test"}, {"http://[2001:0db8::1]:80", "http://[2001:db8::1]"}, {"https://EXAMPLE.test.:443", "https://example.test."}}
	for index, example := range cases {
		t.Run(example.raw, func(t *testing.T) {
			b := &collectingBrowser{fakeBrowser: newFake()}
			w, e := workspace.New(t.TempDir(), b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Origins"})}, human).Data.Profile
			config := taskConfig(profile.ID)
			config.Source.URL = example.raw + "/research"
			config.AllowedOrigins = []string{example.raw}
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Origins", "config": config})}, human).Data.Task
			if task.Config.AllowedOrigins[0] != example.want {
				t.Fatalf("origin differs from browser serialization: %q, want %q", task.Config.AllowedOrigins[0], example.want)
			}
			if index == 0 {
				r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
				done := waitRun(t, w, r.ID, "completed")
				if done.Progress.Records != 1 {
					t.Fatal("canonical destination rejected")
				}
			}
		})
	}
}

func TestCleanupLeaseCannotCrossCredentialIdentity(t *testing.T) {
	b := newFake()
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cleanup identity"})}, human).Data.Profile
	first := domain.Principal{Kind: "agent", ID: "same-client-name", CredentialID: "original-credential"}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, first).Data
	b.stopFailure = true
	c := domain.Command{Type: "session.stop", SessionID: started.Session.ID, Lease: started.Lease}
	if _, e = w.Execute(context.Background(), c, first); code(e) != "browser_stop_failed" {
		t.Fatalf("cleanup was not pending: %v", e)
	}
	b.stopFailure = false
	replacement := first
	replacement.CredentialID = "replacement-credential"
	if _, e = w.Execute(context.Background(), c, replacement); code(e) != "stale_lease" {
		t.Fatalf("old cleanup lease crossed credential identity: %v", e)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Session.ID}, human)
}

func TestCredentialRotationRevokesFailedStopCleanupGrant(t *testing.T) {
	b := newFake()
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Rotated cleanup"})}, human).Data.Profile
	principal := domain.Principal{Kind: "agent", ID: "client", CredentialID: "stable-registry-record"}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, principal).Data
	b.stopFailure = true
	c := domain.Command{Type: "session.stop", SessionID: started.Session.ID, Lease: started.Lease}
	if _, e = w.Execute(context.Background(), c, principal); code(e) != "browser_stop_failed" {
		t.Fatalf("cleanup was not pending: %v", e)
	}
	if e = w.RevokeCredential(context.Background(), principal.CredentialID); e != nil {
		t.Fatal(e)
	}
	b.stopFailure = false
	replacement := principal // API rotation retains the registry ID but replaces its secret.
	if _, e = w.Execute(context.Background(), c, replacement); code(e) != "stale_lease" {
		t.Fatalf("rotation retained the old cleanup capability: %v", e)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Session.ID}, human)
}
