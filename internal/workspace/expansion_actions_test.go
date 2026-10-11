package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type outcomeBrowser struct {
	*fakeBrowser
	mu               sync.Mutex
	calls            int
	failure          error
	entered, release chan struct{}
}

func (b *outcomeBrowser) Act(ctx context.Context, _ string, _ domain.BrowserAction, _ ...domain.InputPolicy) error {
	b.mu.Lock()
	b.calls++
	b.mu.Unlock()
	if b.entered != nil {
		close(b.entered)
		select {
		case <-b.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return b.failure
}
func TestActReplayReturnsOriginalOutcome(t *testing.T) {
	for _, failure := range []error{nil, &workspace.Error{Code: "target_not_found", Message: "Choose a present target.", StatusCode: 409}} {
		b := &outcomeBrowser{fakeBrowser: newFake(), failure: failure}
		w, e := workspace.New(t.TempDir(), b)
		if e != nil {
			t.Fatal(e)
		}
		q := run(t, w, domain.Command{Type: "session.quick"}, human)
		c := domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, RequestID: "same", Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}
		first, e1 := w.Execute(context.Background(), c, human)
		second, e2 := w.Execute(context.Background(), c, human)
		if failure != nil {
			var a, z *workspace.Error
			if !errors.As(e1, &a) || !errors.As(e2, &z) || *a != *z {
				t.Fatalf("replayed failure changed: %v / %v", e1, e2)
			}
		} else {
			if e1 != nil || e2 != nil {
				t.Fatalf("success replay: %v / %v", e1, e2)
			}
			one, _ := json.Marshal(first.Data)
			two, _ := json.Marshal(second.Data)
			if string(one) != string(two) {
				t.Fatalf("success data changed: %s / %s", one, two)
			}
			var fields map[string]any
			json.Unmarshal(one, &fields)
			if fields["operationId"] == nil {
				t.Fatal("operationId missing")
			}
		}
		b.mu.Lock()
		calls := b.calls
		b.mu.Unlock()
		if calls != 1 {
			t.Fatalf("replay dispatched %d times", calls)
		}
		w.Close()
	}
}
func TestActReplayWhileRunningReturnsConflict(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), entered: make(chan struct{}), release: make(chan struct{})}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	c := domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, RequestID: "running", Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}
	done := make(chan error, 1)
	go func() { _, e := w.Execute(context.Background(), c, human); done <- e }()
	<-b.entered
	_, e = w.Execute(context.Background(), c, human)
	close(b.release)
	if first := <-done; first != nil {
		t.Fatal(first)
	}
	var problem *workspace.Error
	if !errors.As(e, &problem) || problem.Code != "request_in_progress" || problem.StatusCode != 409 {
		t.Fatalf("in-flight replay: %v", e)
	}
}

func TestPreDispatchFailuresDoNotBecomeUncertain(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: &workspace.Error{Code: "target_not_found", Message: "Target is absent.", StatusCode: 409}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	for n := 0; n < 50; n++ {
		_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, RequestID: fmt.Sprint(n), Action: &domain.BrowserAction{Type: "click", Selector: "#missing"}}, human)
		if code(e) != "target_not_found" {
			t.Fatal(e)
		}
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	failed, uncertain := 0, 0
	for _, op := range state.Operations {
		if op.Status == "failed" {
			failed++
		}
		if op.Status == "uncertain" {
			uncertain++
		}
	}
	if failed != 50 || uncertain != 0 {
		t.Fatalf("failed=%d uncertain=%d", failed, uncertain)
	}
}
func TestPostDispatchFailureStaysUncertain(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: &workspace.Error{Code: "browser_action_failed", Message: "Input result unavailable.", StatusCode: 502}}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}, human)
	if e == nil {
		t.Fatal("missing failure")
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(state.Operations) != 1 || state.Operations[0].Status != "uncertain" {
		t.Fatalf("post-dispatch receipt: %+v", state.Operations)
	}
}

func TestEveryKnownPredispatchRuntimeFailureIsFailed(t *testing.T) {
	for _, failureCode := range []string{"session_closed", "page_closed", "target_not_found", "target_ambiguous", "invalid_action", "action_cancelled", "invalid_file", "invalid_url"} {
		t.Run(failureCode, func(t *testing.T) {
			b := &outcomeBrowser{fakeBrowser: newFake(), failure: &browser.Error{Code: failureCode, Message: "Rejected before dispatch."}}
			w, e := workspace.New(t.TempDir(), b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			q := run(t, w, domain.Command{Type: "session.quick"}, human)
			action := &domain.BrowserAction{Type: "click", Selector: "#target"}
			if failureCode == "invalid_file" {
				action.Type = "upload"
				action.FileID = "19e4337f-d9c3-454c-91cb-a8652d6423d4"
			}
			if failureCode == "invalid_url" {
				action = &domain.BrowserAction{Type: "navigate", URL: "https://example.test/"}
			}
			_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, Action: action}, human)
			if code(e) != failureCode {
				t.Fatal(e)
			}
			state, e := w.State(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			if len(state.Operations) != 1 || state.Operations[0].Status != "failed" {
				t.Fatalf("wrong outcome: %+v", state.Operations)
			}
		})
	}
}
func TestActReplayRetainsOriginalDataAfterStopAndRestart(t *testing.T) {
	dir := t.TempDir()
	b := &outcomeBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	c := domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, RequestID: "durable", Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}
	first := run(t, w, c, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: q.Data.Session.ID}, human)
	w.Close()
	w, e = workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	again := run(t, w, c, human)
	one, _ := json.Marshal(first.Data)
	two, _ := json.Marshal(again.Data)
	if string(one) != string(two) {
		t.Fatalf("durable replay changed: %s / %s", one, two)
	}
	b.mu.Lock()
	calls := b.calls
	b.mu.Unlock()
	if calls != 1 {
		t.Fatalf("durable replay dispatched %d times", calls)
	}
}

type dispatchFailure struct {
	error
	dispatched bool
}

func (e dispatchFailure) Unwrap() error         { return e.error }
func (e dispatchFailure) DispatchedValue() bool { return e.dispatched }
func TestPartialInputWithStaleDocumentStaysUncertain(t *testing.T) {
	for _, failure := range []error{&workspace.Error{Code: "stale_observation", Message: "Document changed while typing.", StatusCode: 409}, dispatchFailure{error: &workspace.Error{Code: "stale_observation", Message: "Document changed while typing.", StatusCode: 409}, dispatched: true}} {
		b := &outcomeBrowser{fakeBrowser: newFake(), failure: failure}
		w, e := workspace.New(t.TempDir(), b)
		if e != nil {
			t.Fatal(e)
		}
		q := run(t, w, domain.Command{Type: "session.quick"}, human)
		_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, Action: &domain.BrowserAction{Type: "type", Selector: "#input", Text: "partially typed"}}, human)
		if e == nil {
			t.Fatal("expected stale document")
		}
		state, e := w.State(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		if state.Operations[0].Status != "uncertain" {
			t.Fatalf("partial type was called failed: %+v", state.Operations[0])
		}
		w.Close()
	}
}

func TestWorkspaceClassifiesRealBrowserDispatchError(t *testing.T) {
	runtime := browser.New(t.TempDir())
	defer runtime.Close()
	failure := runtime.Act(context.Background(), "never-launched", domain.BrowserAction{Type: "click", Selector: "#target"})
	var marker interface{ DispatchedValue() bool }
	if !errors.As(failure, &marker) || marker.DispatchedValue() {
		t.Fatalf("real runtime did not mark pre-dispatch failure: %v", failure)
	}
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: failure}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: session.ID, Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}, human)
	if code(e) != "session_closed" {
		t.Fatal(e)
	}
	state, e := w.State(context.Background())
	if e != nil || state.Operations[0].Status != "failed" {
		t.Fatalf("real dispatch error misclassified: %+v %v", state.Operations, e)
	}
}

func TestActWithoutRequestIDDoesNotStoreReplaySnapshot(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	for _, id := range []string{"", "replayable"} {
		run(t, w, domain.Command{Type: "session.act", SessionID: session.ID, RequestID: id, Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}, human)
	}
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var count int
	if e = db.QueryRow(`SELECT count(*) FROM documents WHERE kind='act-outcome'`).Scan(&count); e != nil {
		t.Fatal(e)
	}
	if count != 1 {
		t.Fatalf("stored %d snapshots for one replayable action", count)
	}
	state, e := w.State(context.Background())
	if e != nil || state.OperationCount != 2 {
		t.Fatalf("operation history lost: %+v %v", state, e)
	}
}

func TestActReplayAfterReceiptFailureIsUncertain(t *testing.T) {
	dir := t.TempDir()
	b := &outcomeBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`CREATE TRIGGER fail_act_receipt BEFORE INSERT ON documents WHEN NEW.kind='act-outcome' BEGIN SELECT RAISE(ABORT,'receipt write failed'); END;`)
	if e != nil {
		t.Fatal(e)
	}
	c := domain.Command{Type: "session.act", SessionID: session.ID, RequestID: "failed-receipt", Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}
	_, e = w.Execute(context.Background(), c, human)
	if code(e) != "receipt_failed" {
		t.Fatal(e)
	}
	_, e = w.Execute(context.Background(), c, human)
	if code(e) != "operation_uncertain" {
		t.Fatalf("completed attempt reported running: %v", e)
	}
	var problem *workspace.Error
	if !errors.As(e, &problem) || problem.OperationID == "" {
		t.Fatalf("missing operation ID: %v", e)
	}
	if b.calls != 1 {
		t.Fatalf("receipt failure replayed input %d times", b.calls)
	}
}
