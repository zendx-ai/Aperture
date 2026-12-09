package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type evaluate12Runtime struct {
	*fakeBrowser
	calls   int
	input   domain.EvaluateInput
	err     error
	secrets []string
	value   json.RawMessage
	during  func()
}

func (b *evaluate12Runtime) Evaluate(ctx context.Context, _ string, in domain.EvaluateInput) (domain.EvaluationResult, error) {
	b.calls++
	b.input = in
	if b.during != nil {
		b.during()
	}
	value := b.value
	if value == nil {
		value = json.RawMessage(`"Research"`)
	}
	return domain.EvaluationResult{Type: "json", Value: value, Bytes: len(value)}, b.err
}
func TestEvaluate12ReturnsValueAndOperation(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "document.title", World: domain.WorldIsolated, RequestID: "title"}
	result := run(t, w, c, agent)
	if result.Data.Evaluation == nil || string(result.Data.Evaluation.Value) != `"Research"` || result.Data.OperationID == "" {
		t.Fatalf("evaluation: %#v", result.Data)
	}
	if b.input.TimeoutMS != 5000 {
		t.Fatalf("default deadline: %#v", b.input)
	}
	for _, op := range result.State.Operations {
		if op.ID == result.Data.OperationID && op.Status == "succeeded" {
			return
		}
	}
	t.Fatal("successful evaluation receipt missing")
}

func TestEvaluate12SuccessAfterTakeoverRemainsUncertain(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	dir := t.TempDir()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	b.during = func() {
		db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
		if e != nil {
			t.Fatal(e)
		}
		defer db.Close()
		_, e = db.Exec("UPDATE sessions SET data=json_set(data,'$.generation',json_extract(data,'$.generation')+1) WHERE id=?", start.Data.Session.ID)
		if e != nil {
			t.Fatal(e)
		}
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "sideEffect()", RequestID: "takeover-result"}, agent)
	if err == nil {
		t.Fatal("takeover was not reported")
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range state.Operations {
		if op.ID == err.(*workspace.Error).OperationID {
			if op.Status != "uncertain" {
				t.Fatalf("dispatched evaluation: %s", op.Status)
			}
			return
		}
	}
	t.Fatal("receipt missing")
}

func TestEvaluate12DefaultsAndReplaysWithoutDispatch(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "document.title", RequestID: "default"}
	first := run(t, w, c, agent)
	second := run(t, w, c, agent)
	if b.calls != 1 || first.Data.OperationID != second.Data.OperationID || b.input.World != domain.WorldIsolated {
		t.Fatalf("replay/defaults: %d %#v", b.calls, b.input)
	}
	c.Expression = "different"
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "request_conflict" {
		t.Fatalf("conflict: %v", err)
	}
	c.RequestID = "page"
	c.World = "page"
	run(t, w, c, agent)
	c.RequestID = "invalid-world"
	c.World = "main"
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "validation_error" {
		t.Fatalf("invalid world: %v", err)
	}
}

type evaluate12Error struct {
	code       string
	dispatched bool
}

func (e evaluate12Error) Error() string         { return e.code }
func (e evaluate12Error) CodeValue() string     { return e.code }
func (e evaluate12Error) MessageValue() string  { return e.code }
func (e evaluate12Error) DispatchedValue() bool { return e.dispatched }
func TestEvaluate12LeaseGenerationAndFailureClassification(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Expression: "document.title", RequestID: "no-lease"}
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "lease_required" || b.calls != 0 {
		t.Fatalf("lease: %v %d", err, b.calls)
	}
	c.Lease = start.Data.Lease
	for _, test := range []struct {
		code, status string
		dispatched   bool
	}{{"frame_out_of_scope", "failed", false}, {"evaluation_error", "uncertain", true}, {"browser_timeout", "uncertain", true}, {"serialization_error", "uncertain", true}} {
		t.Run(test.code, func(t *testing.T) {
			b.err = evaluate12Error{test.code, test.dispatched}
			c.RequestID = test.code
			_, err := w.Execute(context.Background(), c, agent)
			if code(err) != test.code {
				t.Fatalf("error: %v", err)
			}
			state, e := w.State(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			for _, op := range state.Operations {
				if op.ID == err.(*workspace.Error).OperationID {
					if op.Status != test.status {
						t.Fatalf("status: %#v", op)
					}
					return
				}
			}
			t.Fatal("receipt missing")
		})
	}
	before := b.calls
	run(t, w, domain.Command{Type: "session.takeover", SessionID: c.SessionID}, human)
	c.RequestID = "stale"
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "stale_lease" || b.calls != before {
		t.Fatalf("generation: %v", err)
	}
	c.RequestID = "evaluation_error"
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "stale_lease" {
		t.Fatalf("revoked replay: %v", err)
	}
}

func TestEvaluate12ExternalRefusalAndPrivateReplay(t *testing.T) {
	dir := t.TempDir()
	b := &evaluate12Runtime{fakeBrowser: newFake(), value: json.RawMessage(`"private-evaluation-only-7ad25c"`)}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "document.title", RequestID: "private"}
	run(t, w, c, agent)
	for _, name := range []string{"workspace.sqlite", "workspace.sqlite-wal"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `private-evaluation-only-7ad25c`) {
			t.Fatal("evaluation reply persisted as plaintext")
		}
	}
	setEvaluate12External(t, dir, *start.Data.Session)
	before := b.calls
	c.RequestID = "external"
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "externally_controlled" || b.calls != before {
		t.Fatalf("external evaluation: %v %d", err, b.calls)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range state.Operations {
		if op.Type == "session.evaluate" && op.Status == "failed" {
			return
		}
	}
	t.Fatal("external rejection lacks failed receipt")
}

func (b *evaluate12Runtime) RememberDiagnosticSecrets(_ string, values ...string) {
	b.secrets = append(b.secrets, values...)
}
func TestEvaluate12TracksInjectedSecretsBeforeInput(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	run(t, w, domain.Command{Type: "session.act", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Action: &domain.BrowserAction{Type: "fill", Selector: "#input", Text: "known injected value"}}, agent)
	foundValue, foundToken := false, false
	for _, value := range b.secrets {
		foundValue = foundValue || value == "known injected value"
		foundToken = foundToken || value == start.Data.Lease.Token
	}
	if !foundValue || !foundToken {
		t.Fatalf("injected values not registered: %#v", b.secrets)
	}
}

func (b *evaluate12Runtime) Console(_ context.Context, _ string, query domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Enabled: true, Items: []domain.DiagnosticEntry{{ID: 12, PageID: query.PageID, Text: "token=[redacted]"}}, NextCursor: "console-next", DroppedBefore: 3}, nil
}
func (b *evaluate12Runtime) Network(_ context.Context, _ string, query domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{Enabled: true, Items: []domain.DiagnosticEntry{{ID: 13, PageID: query.PageID, URL: "https://x.test/a"}}, NextCursor: "network-next", DroppedBefore: 4}, nil
}
func TestEvaluate12DiagnosticReadsWithoutLeaseAndDuringExternalControl(t *testing.T) {
	dir := t.TempDir()
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick", ConsoleCapture: true}, agent)
	session := *start.Data.Session
	setEvaluate12External(t, dir, session)
	reader := domain.Principal{Kind: "agent", ID: "reader", CredentialID: "read-credential"}
	for _, kind := range []string{"console", "network"} {
		c := domain.Command{Type: "session." + kind, SessionID: session.ID, PageID: "page-1"}
		result := run(t, w, c, reader)
		page := result.Data.Console
		if kind == "network" {
			page = result.Data.Network
		}
		if page == nil || len(page.Items) != 1 || page.Items[0].PageID != "page-1" || page.DroppedBefore == 0 || page.NextCursor == "" {
			t.Fatalf("read: %#v", result.Data)
		}
		c.Limit = new(201)
		_, err = w.Execute(context.Background(), c, reader)
		if code(err) != "validation_error" {
			t.Fatalf("limit: %v", err)
		}
	}
}

func setEvaluate12External(t *testing.T, dir string, session domain.Session) {
	t.Helper()
	// Ticket 13 owns the public attach transition; seed its persisted state in the real store.
	session.External = &domain.ExternalControl{Connected: true}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE sessions SET data=? WHERE id=?", string(raw), session.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEvaluate12RejectedRequestCannotBecomeFreshSuccess(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Expression: "document.title", RequestID: "original-rejection"}
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "lease_required" {
		t.Fatal(err)
	}
	original := err.(*workspace.Error).OperationID
	c.Lease = start.Data.Lease
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "lease_required" || b.calls != 0 || err.(*workspace.Error).OperationID != original {
		t.Fatalf("rejected request became fresh work: %v %d", err, b.calls)
	}
}

func TestEvaluate12ExpiredEnvelopeNeverRedispatches(t *testing.T) {
	dir := t.TempDir()
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "document.title", RequestID: "expired"}
	original := run(t, w, c, agent)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("DELETE FROM documents WHERE kind='sensitive-reply'"); err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), c, agent)
	if code(err) != "replay_expired" || b.calls != 1 || err.(*workspace.Error).OperationID != original.Data.OperationID {
		t.Fatalf("expired request dispatched: %v %d", err, b.calls)
	}
}

func TestEvaluate12PreservesDialogEvidenceOnReceipt(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	b.during = func() {
		if err := b.launches[0].OnDialogEvent(domain.DialogEvent{Type: "confirm", Message: "Proceed?", Action: "dismiss", At: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	c := domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "confirm('Proceed?')", RequestID: "dialog"}
	result := run(t, w, c, agent)
	for _, op := range result.State.Operations {
		if op.ID == result.Data.OperationID {
			if op.DialogEvents == nil || len(*op.DialogEvents) != 1 || (*op.DialogEvents)[0].Action != "dismiss" {
				t.Fatalf("dialog evidence lost: %#v", op)
			}
			return
		}
	}
	t.Fatal("receipt missing")
}

type interruptedEvaluate12Runtime struct{ *fakeBrowser }

func (b *interruptedEvaluate12Runtime) Evaluate(ctx context.Context, _ string, _ domain.EvaluateInput) (domain.EvaluationResult, error) {
	close(b.entered)
	<-ctx.Done()
	return domain.EvaluationResult{}, evaluate12Error{"action_cancelled", true}
}
func TestEvaluate12TakeoverCancelsInflightEvaluation(t *testing.T) {
	b := &interruptedEvaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	done := make(chan error, 1)
	go func() {
		_, err := w.Execute(context.Background(), domain.Command{Type: "session.evaluate", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Expression: "pending side effect", RequestID: "in-flight"}, agent)
		done <- err
	}()
	select {
	case <-b.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("evaluation did not dispatch")
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: start.Data.Session.ID}, human)
	select {
	case err = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("takeover did not cancel evaluation")
	}
	if code(err) != "action_cancelled" {
		t.Fatalf("cancellation: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range state.Operations {
		if op.Type == "session.evaluate" {
			if op.Status != "uncertain" {
				t.Fatalf("in-flight status: %#v", op)
			}
			return
		}
	}
	t.Fatal("in-flight receipt missing")
}

func TestEvaluate12ConsoleCaptureIsExplicit(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, enabled := range []bool{false, true} {
		started := run(t, w, domain.Command{Type: "session.quick", ConsoleCapture: enabled}, agent)
		if started.Data.Session.ConsoleCapture != enabled || b.launches[len(b.launches)-1].ConsoleCapture != enabled {
			t.Fatalf("console opt-in was not carried to launch: %v", enabled)
		}
		page := run(t, w, domain.Command{Type: "session.console", SessionID: started.Data.Session.ID}, agent).Data.Console
		if page.Enabled != enabled || !enabled && len(page.Items) != 0 {
			t.Fatalf("console disabled response: %#v", page)
		}
		run(t, w, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID, Lease: started.Data.Lease}, agent)
	}
}

func TestEvaluate12RegistrationSkipsShortInputAndLargeOrBinaryUploads(t *testing.T) {
	dir := t.TempDir()
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent)
	run(t, w, domain.Command{Type: "session.act", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Action: &domain.BrowserAction{Type: "fill", Selector: "#quantity", Text: "1"}}, agent)
	for _, value := range b.secrets {
		if value == "1" {
			t.Fatal("short quantity registered as a secret")
		}
	}
	cases := []struct {
		id, content string
		remember    bool
	}{{"00000000-0000-4000-8000-000000000100", "abcde", true}, {"00000000-0000-4000-8000-000000000101", "small-sensitive-text", true}, {"00000000-0000-4000-8000-000000000102", strings.Repeat("x", 2<<20), false}, {"00000000-0000-4000-8000-000000000103", string([]byte{0xff, 0xd8, 0xff, 0, 1, 2, 3, 4, 5}), false}}
	for _, test := range cases {
		if err := os.WriteFile(filepath.Join(dir, "uploads", test.id), []byte(test.content), 0600); err != nil {
			t.Fatal(err)
		}
		run(t, w, domain.Command{Type: "session.act", SessionID: start.Data.Session.ID, Lease: start.Data.Lease, Action: &domain.BrowserAction{Type: "upload", Selector: "#file", FileID: test.id}}, agent)
		found := false
		for _, value := range b.secrets {
			found = found || value == test.content
			if len(value) > 4096 {
				t.Fatal("large upload registered")
			}
		}
		if found != test.remember {
			t.Fatalf("upload registration: %s remembered=%v", test.id, found)
		}
	}
}

func TestEvaluate12ReopenDoesNotImplicitlyEnableConsole(t *testing.T) {
	b := &evaluate12Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	initial := run(t, w, domain.Command{Type: "session.quick", Display: domain.DisplayHeadless, ConsoleCapture: true}, human)
	reopened := run(t, w, domain.Command{Type: "session.reopen", SessionID: initial.Data.Session.ID, Display: domain.DisplayBackground}, human)
	if reopened.Data.Session.ConsoleCapture || b.launches[len(b.launches)-1].ConsoleCapture {
		t.Fatal("reopen enabled console without explicit creation opt-in")
	}
}

type concurrentEvaluateAttachRuntime struct{ *fakeBrowser }

type runtimeEnabledInfoRuntime struct{ *fakeBrowser }

func (b *runtimeEnabledInfoRuntime) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Info(ctx, id)
	info.RuntimeEnabled = true
	info.RuntimeEnabledReason = domain.RuntimePageEvaluation
	return info, err
}

func TestEvaluate12StateExposesRuntimeEnabledReason(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &runtimeEnabledInfoRuntime{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	for _, session := range started.State.Sessions {
		if session.ID == started.Data.Session.ID && session.RuntimeEnabled && session.RuntimeEnabledReason == domain.RuntimePageEvaluation {
			return
		}
	}
	t.Fatal("session state omitted the runtime enabling reason")
}

func (b *concurrentEvaluateAttachRuntime) CDPEndpoint(context.Context, string) (string, error) {
	return "ws://127.0.0.1:9222/devtools/browser/private", nil
}
func (b *concurrentEvaluateAttachRuntime) Evaluate(_ context.Context, _ string, input domain.EvaluateInput) (domain.EvaluationResult, error) {
	if err := input.BeforeDispatch(); err != nil {
		return domain.EvaluationResult{}, evaluate12Error{"stale_lease", false}
	}
	return domain.EvaluationResult{Type: "json", Value: json.RawMessage(`1`), Bytes: 1}, nil
}

func TestEvaluate12ConcurrentAttachCompletesAndFencesInput(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &concurrentEvaluateAttachRuntime{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	principal := domain.Principal{Kind: "agent", ID: "concurrent-client", CredentialID: "concurrent-credential"}
	start := run(t, w, domain.Command{Type: "session.quick"}, principal)
	id := start.Data.Session.ID
	other := run(t, w, domain.Command{Type: "session.quick"}, principal).Data.Session.ID
	gate := make(chan struct{})
	var pending sync.WaitGroup
	errors := make(chan error, 128)
	for i := range 64 {
		pending.Add(1)
		go func() {
			defer pending.Done()
			<-gate
			_, err := w.Execute(t.Context(), domain.Command{Type: "session.evaluate", SessionID: id, Lease: start.Data.Lease, Expression: "1", RequestID: fmt.Sprintf("parallel-%d", i)}, principal)
			if err != nil && code(err) != "externally_controlled" && code(err) != "stale_lease" {
				errors <- err
			}
		}()
	}
	for range 64 {
		pending.Add(1)
		go func() {
			defer pending.Done()
			<-gate
			_, err := w.Execute(t.Context(), domain.Command{Type: "session.attach", SessionID: other, RequestID: "parallel-attach"}, principal)
			if err != nil {
				errors <- err
			}
		}()
	}
	close(gate)
	pending.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	run(t, w, domain.Command{Type: "session.attach", SessionID: id, RequestID: "fence-evaluation"}, principal)
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.evaluate", SessionID: id, Lease: start.Data.Lease, Expression: "1", RequestID: "after-attach"}, principal)
	if code(err) != "externally_controlled" {
		t.Fatalf("attachment did not fence evaluation: %v", err)
	}
}
