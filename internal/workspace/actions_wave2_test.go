package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type action11Error struct{ code string }

func (e action11Error) Error() string         { return e.code }
func (e action11Error) CodeValue() string     { return e.code }
func (e action11Error) MessageValue() string  { return e.code }
func (e action11Error) DispatchedValue() bool { return false }

type action11Runtime struct {
	*fakeBrowser
	failure error
}

func TestWave2DownloadArtifactsSurviveQuickSessionStop(t *testing.T) {
	dir := t.TempDir()
	b := newFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	if b.launches[0].RegisterDownload == nil {
		t.Fatal("download registration not wired")
	}
	payload := []byte("completed download")
	sum := sha256.Sum256(payload)
	id := "download-output"
	path := filepath.Join(dir, "artifacts", id)
	if err = os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	d := domain.Download{ID: id, PageID: "page-1", SuggestedName: "report.txt", Status: "completed", Bytes: int64(len(payload)), SHA256: hex.EncodeToString(sum[:]), ArtifactID: id}
	sub := w.SubscribeEvents("", human, nil)
	defer sub.Close()
	if err = b.launches[0].RegisterDownload(d, domain.RuntimeArtifact{Path: path, Name: "report.txt", MIMEType: "text/plain", Bytes: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-sub.Events():
		if event.Type != "state" {
			t.Fatalf("expected download invalidation, got %s", event.Type)
		}
		if _, _, _, err = w.ArtifactFile(id); err != nil {
			t.Fatal("download unavailable on notification", err)
		}
	case <-time.After(time.Second):
		t.Fatal("download persisted without notifying live clients")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, human)
	listed := run(t, w, domain.Command{Type: "session.downloads", SessionID: started.Data.Session.ID}, agent)
	if len(listed.Data.Downloads) != 1 || listed.Data.Downloads[0].SHA256 != d.SHA256 || len(listed.State.Profiles) != 0 {
		t.Fatalf("download lifecycle: %#v", listed)
	}
	if _, _, _, err = w.ArtifactFile(id); err != nil {
		t.Fatalf("completed artifact unavailable: %v", err)
	}
}

func TestWave2StartupSweepsExpiredAndConsumedUploads(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "uploads")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	ids := []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"}
	for _, id := range ids {
		if err := os.WriteFile(filepath.Join(root, id), []byte("file"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(root, ids[0]), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ids[1]+".consumed"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, id := range ids[:2] {
		if _, err = os.Stat(filepath.Join(root, id)); !os.IsNotExist(err) {
			t.Fatalf("old/consumed upload retained: %s %v", id, err)
		}
	}
	if _, err = os.Stat(filepath.Join(root, ids[2])); err != nil {
		t.Fatalf("fresh upload removed: %v", err)
	}
}

func TestWave2AdHocScopedStartPreservesStartURL(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	origins := []string{"https://example.test"}
	run(t, w, domain.Command{Type: "session.quick", URL: "https://example.test/start", AllowedOrigins: &origins}, agent)
	if b.launches[0].Profile.StartURL != "https://example.test/start" {
		t.Fatalf("ad hoc StartURL was discarded: %q", b.launches[0].Profile.StartURL)
	}
}

func TestWave2BadWaitStateHasFieldPath(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: "session", Action: &domain.BrowserAction{Type: "wait", TimeoutMS: new(100), Condition: &domain.WaitCondition{Selector: "#ready", State: "bogus"}}}, agent)
	if code(err) != "validation_error" {
		t.Fatalf("code: %v", err)
	}
	b, e := json.Marshal(err)
	if e != nil {
		t.Fatal(e)
	}
	var problem struct {
		Details struct {
			Field string `json:"field"`
		} `json:"details"`
	}
	if e = json.Unmarshal(b, &problem); e != nil {
		t.Fatal(e)
	}
	if problem.Details.Field != "action.condition.state" {
		t.Fatalf("missing field path: %s", b)
	}
}

func (b *action11Runtime) Act(ctx context.Context, sid string, a domain.BrowserAction, p ...domain.InputPolicy) error {
	if b.failure != nil {
		return b.failure
	}
	if err := b.fakeBrowser.Act(ctx, sid, a, p...); err != nil {
		return action11Error{"action_cancelled"}
	}
	return nil
}

func TestWave2ActionsAndScopedStart(t *testing.T) {
	b := &action11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	origins := []string{"https://example.test"}
	started := run(t, w, domain.Command{Type: "session.quick", AllowedOrigins: &origins}, agent)
	if len(b.launches) != 1 || len(b.launches[0].AllowedOrigins) != 1 {
		t.Fatal("allowedOrigins did not reach the browser")
	}
	sid := started.Data.Session.ID
	for _, a := range []domain.BrowserAction{
		{Type: "wait", Condition: &domain.WaitCondition{Selector: "#ready", State: "visible"}, TimeoutMS: new(300)},
		{Type: "hover", Selector: "#menu"},
		{Type: "select", Selector: "#choice", Labels: new([]string{"Two"})},
		{Type: "dialog", Policy: domain.DialogAttention},
	} {
		run(t, w, domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, Action: &a}, agent)
	}
	b.failure = action11Error{"wait_timeout"}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, RequestID: "wait-timeout", Action: &domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Selector: "#missing", State: "visible"}, TimeoutMS: new(300)}}, agent)
	if code(err) != "wait_timeout" {
		t.Fatalf("timeout: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range state.Operations {
		if op.Status == "uncertain" {
			t.Fatalf("wait was uncertain: %#v", op)
		}
	}
}

func TestWave2WaitStopCancelsBeforeDispatch(t *testing.T) {
	b := &action11Runtime{fakeBrowser: newFake()}
	b.wait = true
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	done := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "ready", State: "visible"}, TimeoutMS: new(60000)}}, agent)
		done <- e
	}()
	select {
	case <-b.entered:
	case err := <-done:
		t.Fatalf("wait rejected: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not start")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, human)
	select {
	case e := <-done:
		if code(e) != "action_cancelled" {
			t.Fatalf("cancellation: %v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel wait")
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range state.Operations {
		if op.Type == "session.act" && op.Status != "failed" {
			t.Fatalf("wait outcome: %#v", op)
		}
	}
}

type dialog11Runtime struct {
	*fakeBrowser
	dialog        *domain.Dialog
	afterResponse func()
}

func (b *dialog11Runtime) RespondDialog(_ context.Context, _ string, response domain.DialogResponse) error {
	if b.dialog == nil || b.dialog.ID != response.DialogID {
		return action11Error{"stale_dialog"}
	}
	b.dialog = nil
	if b.afterResponse != nil {
		b.afterResponse()
	}
	return nil
}
func (b *dialog11Runtime) Observe(_ context.Context, sid, _ string, _ ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{SessionID: sid, Dialog: b.dialog}, nil
}

func TestWave2DialogAttentionRequiresHumanAndDoesNotResume(t *testing.T) {
	b := &dialog11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick", Dialogs: domain.DialogAttention}, agent)
	if b.launches[0].Dialogs != domain.DialogAttention || b.launches[0].OnDialog == nil {
		t.Fatal("dialog policy and event handler did not reach runtime")
	}
	d := domain.Dialog{ID: "dialog-1", PageID: "page-1", DocumentID: "doc-1", Type: "prompt", Message: "Your answer"}
	b.dialog = &d
	if err = b.launches[0].OnDialog(d); err != nil {
		t.Fatal(err)
	}
	observed := run(t, w, domain.Command{Type: "session.observe", SessionID: started.Data.Session.ID}, agent)
	if observed.Data.Observation.Dialog == nil || observed.State.Sessions[0].Control != "attention" || *observed.State.Sessions[0].AttentionReason != "dialog_open" {
		t.Fatalf("dialog did not revoke control: %#v", observed)
	}
	answer := domain.Command{Type: "session.dialog", SessionID: started.Data.Session.ID, DialogID: "dialog-1", Accept: new(true), PromptText: new("answer")}
	_, err = w.Execute(context.Background(), answer, agent)
	if code(err) != "human_required" {
		t.Fatalf("agent could answer: %v", err)
	}
	answer.DialogID = "old-dialog"
	_, err = w.Execute(context.Background(), answer, human)
	if code(err) != "stale_dialog" {
		t.Fatalf("stale answer: %v", err)
	}
	answer.DialogID = "dialog-1"
	answered := run(t, w, answer, human)
	if answered.Data.Session.Control != "attention" || answered.Data.Session.Dialog != nil || answered.Data.Lease != nil {
		t.Fatalf("answer resumed control: %#v", answered.Data)
	}
}

func TestWave2AnswerPreservesSuccessorDialog(t *testing.T) {
	b := &dialog11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick", Dialogs: domain.DialogAttention}, agent)
	first := domain.Dialog{ID: "first", Type: "prompt"}
	next := domain.Dialog{ID: "next", Type: "prompt"}
	b.dialog = &first
	if err = b.launches[0].OnDialog(first); err != nil {
		t.Fatal(err)
	}
	b.afterResponse = func() {
		b.dialog = &next
		if err := b.launches[0].OnDialog(next); err != nil {
			t.Error(err)
		}
	}
	answered := run(t, w, domain.Command{Type: "session.dialog", SessionID: started.Data.Session.ID, DialogID: first.ID, Accept: new(true)}, human)
	if answered.Data.Session.Dialog == nil || answered.Data.Session.Dialog.ID != next.ID {
		t.Fatalf("successor dialog was lost: %#v", answered.Data.Session)
	}
	b.afterResponse = nil
	run(t, w, domain.Command{Type: "session.dialog", SessionID: started.Data.Session.ID, DialogID: next.ID, Accept: new(false)}, human)
}

func TestWave2DialogClosurePreservesAttention(t *testing.T) {
	b := &dialog11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick", Dialogs: domain.DialogAttention}, agent)
	d := domain.Dialog{ID: "native-dialog", Type: "confirm"}
	b.dialog = &d
	if err = b.launches[0].OnDialog(d); err != nil {
		t.Fatal(err)
	}
	if b.launches[0].OnDialogClosed == nil {
		t.Fatal("native dialog closure not wired")
	}
	b.dialog = nil
	if err = b.launches[0].OnDialogClosed(d.ID, nil); err != nil {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].ID != started.Data.Session.ID || state.Sessions[0].Dialog != nil || state.Sessions[0].Control != "attention" {
		t.Fatalf("native closure restored control or kept dialog: %#v", state.Sessions[0])
	}
}

type launchDialog11Runtime struct{ *fakeBrowser }

func (b *launchDialog11Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Launch(ctx, in)
	if err != nil {
		return info, err
	}
	err = in.OnDialog(domain.Dialog{ID: "startup-dialog", Type: "alert", PageID: "page-1"})
	return info, err
}
func TestWave2LaunchDialogDoesNotReturnRevokedLease(t *testing.T) {
	b := &launchDialog11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick", Dialogs: domain.DialogAttention}, agent)
	if started.Data.Session.Control != "attention" || started.Data.Lease != nil {
		t.Fatalf("start returned revoked control: %#v", started.Data)
	}
}

type dialogEvidence11Runtime struct {
	*fakeBrowser
	event func(domain.DialogEvent) error
}

func (b *dialogEvidence11Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.event = in.OnDialogEvent
	return b.fakeBrowser.Launch(ctx, in)
}
func (b *dialogEvidence11Runtime) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	if b.event == nil {
		return action11Error{"not_implemented"}
	}
	if err := b.event(domain.DialogEvent{Type: "confirm", Message: "Proceed?", Origin: "https://example.test", Action: "dismiss", At: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		return err
	}
	return dialogEvidence11Error{}
}

type dialogEvidence11Error struct{}

func (dialogEvidence11Error) Error() string { return "Input was dispatched without confirmation." }
func (dialogEvidence11Error) MessageValue() string {
	return "Input was dispatched without confirmation."
}
func (dialogEvidence11Error) CodeValue() string     { return "browser_action_failed" }
func (dialogEvidence11Error) DispatchedValue() bool { return true }

func TestWave2UncertainOperationRetainsDialogEvidence(t *testing.T) {
	b := &dialogEvidence11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#submit"}}, agent)
	if code(err) != "browser_action_failed" {
		t.Fatalf("dispatch outcome: %v", err)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, human)
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Operations) != 1 || state.Operations[0].Status != "uncertain" || state.Operations[0].DialogEvents == nil || len(*state.Operations[0].DialogEvents) != 1 || (*state.Operations[0].DialogEvents)[0].Action != "dismiss" {
		t.Fatalf("unresolved dialog evidence lost: %#v", state.Operations)
	}
}

type delayedDialogEvidence11Runtime struct{ *dialogEvidence11Runtime }

func (b *delayedDialogEvidence11Runtime) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return dialogEvidence11Error{}
}

func TestWave2DelayedDialogEvidenceUsesOperationClockPrecision(t *testing.T) {
	b := &delayedDialogEvidence11Runtime{dialogEvidence11Runtime: &dialogEvidence11Runtime{fakeBrowser: newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#submit"}}, agent)
	if code(err) != "browser_action_failed" {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil || len(state.Operations) != 1 || state.Operations[0].CompletedAt == nil {
		t.Fatalf("operation: %v %#v", err, state.Operations)
	}
	completed, err := time.Parse(time.RFC3339Nano, *state.Operations[0].CompletedAt)
	if err != nil {
		t.Fatal(err)
	}
	event := domain.DialogEvent{Type: "confirm", Action: "dismiss", At: completed.Add(500 * time.Microsecond).Format(time.RFC3339Nano)}
	if err = b.event(event); err != nil {
		t.Fatal(err)
	}
	state, err = w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Operations[0].DialogEvents == nil || len(*state.Operations[0].DialogEvents) != 1 {
		t.Fatal("delayed evidence from the completion millisecond was discarded")
	}
}
