package workspace_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type externalBrowser struct{ *fakeBrowser }

func (externalBrowser) CDPEndpoint(context.Context, string) (string, error) {
	return "ws://127.0.0.1:9222/devtools/browser/private", nil
}

func TestExternalAttachReservesControlAndReplaysOnlyLiveTicket(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "external-client", CredentialID: "admin-credential"}
	started := run(t, w, domain.Command{Type: "session.quick"}, p)
	id := started.Data.Session.ID
	c := domain.Command{Type: "session.attach", SessionID: id, RequestID: "attach-one"}
	attached := run(t, w, c, p)
	if attached.Data.Attachment == nil || attached.Data.Attachment.Ticket == "" || attached.Data.Session.Control != "external" {
		t.Fatalf("missing exclusive attachment: %+v", attached.Data)
	}
	if strings.Contains(attached.Data.Attachment.WSURL, "9222") {
		t.Fatal("upstream endpoint exposed")
	}
	replayed := run(t, w, c, p)
	if replayed.Data.Attachment.Ticket != attached.Data.Attachment.Ticket {
		t.Fatal("replay renewed ticket")
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: id, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "reload"}}, p)
	if problem, ok := err.(*workspace.Error); !ok || problem.Code != "externally_controlled" {
		t.Fatalf("old input was admitted: %v", err)
	}
	run(t, w, domain.Command{Type: "session.detach", SessionID: id}, p)
	_, err = w.Execute(context.Background(), c, p)
	if problem, ok := err.(*workspace.Error); !ok || problem.Code != "replay_expired" {
		t.Fatalf("ended attachment replay: %v", err)
	}
}

func TestExternalAttachmentEndsOnCredentialRevocationAndTakeover(t *testing.T) {
	for _, ending := range []string{"revoke", "takeover"} {
		t.Run(ending, func(t *testing.T) {
			w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
			s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
			run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p)
			if ending == "revoke" {
				if err := w.RevokeCredential(context.Background(), p.CredentialID); err != nil {
					t.Fatal(err)
				}
			} else {
				run(t, w, domain.Command{Type: "session.takeover", SessionID: s.ID}, domain.Principal{Kind: "human", ID: "person"})
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			ended := state.Sessions[0]
			if ended.External != nil || ended.AttentionReason == nil || *ended.AttentionReason != "external_control_ended" || ended.Control == "external" {
				t.Fatalf("attachment survived %s: %+v", ending, ended)
			}
		})
	}
}

func TestExternalTakeoverRequiresInspectionBeforeInput(t *testing.T) {
	b := &notifiedExternalBrowser{externalBrowser: externalBrowser{newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p)
	ended := run(t, w, domain.Command{Type: "session.takeover", SessionID: s.ID}, human).Data.Session
	if b.takeovers != 0 {
		t.Errorf("external takeover disabled geometry correction: %d", b.takeovers)
	}
	if ended.Control != "attention" {
		t.Fatalf("takeover resumed mediated input before inspection: %+v", ended)
	}
}

func TestExternalTicketURLIsRedactedFromPublicState(t *testing.T) {
	b := externalBrowser{newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	a := run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p).Data.Attachment
	b.fakeBrowser.mu.Lock()
	b.fakeBrowser.url = "http://127.0.0.1" + a.WSURL
	b.fakeBrowser.mu.Unlock()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw(state)), a.Ticket) {
		t.Fatal("ticket URL appeared in public state")
	}
}

func TestExternalAttachFencesActiveRun(t *testing.T) {
	b := externalBrowser{newFake()}
	b.wait = true
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "External Run"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Collect", "config": taskConfig(profile.ID)})}, human).Data.Task
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "run"}, human).Data.Run
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not begin input")
	}
	current := run(t, w, domain.Command{Type: "run.get", RunID: started.ID}, human).Data.Run
	if current.SessionID == "" {
		t.Fatal("Run has no session")
	}
	p := domain.Principal{Kind: "agent", ID: "external", CredentialID: "credential"}
	attached := run(t, w, domain.Command{Type: "session.attach", SessionID: current.SessionID, RequestID: "attach"}, p)
	if attached.Data.Session.Control != "external" {
		t.Fatal("Run retained control")
	}
	paused := run(t, w, domain.Command{Type: "run.get", RunID: current.ID}, human).Data.Run
	if paused.Result.StopReason != "external_control" {
		t.Errorf("external attach recorded wrong pause reason: %s", paused.Result.StopReason)
	}
	if paused.Epoch <= current.Epoch || paused.Status != "waiting-human" {
		t.Fatalf("Run was not fenced: %+v", paused)
	}
	run(t, w, domain.Command{Type: "session.detach", SessionID: current.SessionID}, p)
	after := run(t, w, domain.Command{Type: "run.get", RunID: current.ID}, human).Data.Run
	if after.Status != "waiting-human" {
		t.Fatal("detach resumed the Run")
	}
}

func TestExternalControlBlocksMediatedCommandsAndPreview(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "external", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p)
	commands := []domain.Command{
		{Type: "session.observe"}, {Type: "session.screenshot"}, {Type: "session.record", Enabled: new(true)},
		{Type: "session.evaluate", Expression: "1", RequestID: "eval"}, {Type: "session.bind", RequestID: "bind", Input: raw(map[string]any{})},
		{Type: "session.rows", Input: raw(map[string]any{"selector": "article"})}, {Type: "session.extract", Input: raw(map[string]any{})}, {Type: "task.preview", Input: raw(map[string]any{})},
		{Type: "profile.open", ProfileID: s.ProfileID, URL: "https://example.test", RequestID: "open"},
	}
	for _, c := range commands {
		c.SessionID = s.ID
		if c.Type == "profile.open" {
			c.SessionID = ""
		}
		_, err := w.Execute(context.Background(), c, human)
		if code(err) != "externally_controlled" {
			t.Errorf("%s: %v", c.Type, err)
		}
	}
	if _, err := w.Preview(context.Background(), s.ID, human); code(err) != "externally_controlled" {
		t.Fatalf("preview admitted: %v", err)
	}
}

type failedExternalInspection struct{ externalBrowser }

func (failedExternalInspection) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, &workspace.Error{Code: "browser_timeout", Message: "Inspection failed.", StatusCode: 504}
}
func TestExternalDetachPreservesAttentionWhenInspectionFails(t *testing.T) {
	w, err := workspace.New(t.TempDir(), failedExternalInspection{externalBrowser{newFake()}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "external", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p)
	ended := run(t, w, domain.Command{Type: "session.detach", SessionID: s.ID}, p).Data.Session
	if ended.Control != "attention" || ended.AttentionReason == nil || *ended.AttentionReason != "external_control_ended" {
		t.Fatalf("inspection failure resumed control: %+v", ended)
	}
}

func TestExternalInvalidTicketDoesNotWaitForControlTransition(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	a := run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p).Data.Attachment
	entered, release := make(chan struct{}), make(chan struct{})
	validated := make(chan error, 1)
	go func() {
		_, e := w.ExternalTicket(context.Background(), a.Ticket, false, time.Now(), func(string) bool { close(entered); <-release; return true })
		validated <- e
	}()
	<-entered
	probed := make(chan error, 1)
	go func() {
		_, e := w.ExternalTicket(context.Background(), strings.Repeat("x", 43), false, time.Now(), func(string) bool { return true })
		probed <- e
	}()
	select {
	case e := <-probed:
		if code(e) != "invalid_ticket" {
			t.Errorf("invalid ticket: %v", e)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("unauthenticated ticket probe waited for a control transition")
	}
	close(release)
	if e := <-validated; e != nil {
		t.Fatal(e)
	}
}

type notifiedExternalBrowser struct {
	externalBrowser
	controls  []string
	takeovers int
}

func (b *notifiedExternalBrowser) ControlChanged(_ string, kind string, _ int) {
	b.controls = append(b.controls, kind)
}
func (b *notifiedExternalBrowser) WindowTakenOver(string) { b.takeovers++ }
func TestExternalControlNotifiesRuntimeAtReservationAndAdmission(t *testing.T) {
	b := &notifiedExternalBrowser{externalBrowser: externalBrowser{newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	a := run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p).Data.Attachment
	if len(b.controls) == 0 || b.controls[len(b.controls)-1] != "external" {
		t.Fatalf("runtime retained mediated dialog policy: %v", b.controls)
	}
	count := len(b.controls)
	access, err := w.ExternalTicket(context.Background(), a.Ticket, true, time.Now(), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	close(access.Closed)
	if len(b.controls) != count+1 || b.controls[len(b.controls)-1] != "external" {
		t.Fatalf("admission did not notify runtime: %v", b.controls)
	}
}

func TestExternalAttachDoesNotPreemptHumanControl(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"})
	if code(err) != "control_busy" {
		t.Fatalf("external attach preempted person: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].Control != "human" {
		t.Fatal("person lost control")
	}
}
func TestExternalDetachPreservesPriorAttentionReason(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	started := run(t, w, domain.Command{Type: "session.quick"}, p)
	s := started.Data.Session
	run(t, w, domain.Command{Type: "session.attention", SessionID: s.ID, Lease: started.Data.Lease, Reason: "Review the scope violation."}, p)
	run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p)
	ended := run(t, w, domain.Command{Type: "session.detach", SessionID: s.ID}, p).Data.Session
	if ended.AttentionReason == nil || !strings.Contains(*ended.AttentionReason, "external_control_ended") || !strings.Contains(*ended.AttentionReason, "Review the scope violation.") {
		t.Fatalf("prior attention erased: %+v", ended)
	}
}

func TestExternalPeriodIsDurableUncertainAndReconcilable(t *testing.T) {
	w, err := workspace.New(t.TempDir(), externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "external-program", CredentialID: "credential"}
	s := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session
	a := run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p).Data.Attachment
	access, err := w.ExternalTicket(context.Background(), a.Ticket, true, time.Now(), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	close(access.Closed)
	before := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]string{"sessionId": s.ID})}, human).Data.Operations.Items
	var id string
	for _, op := range before {
		if op.Type == "external_control" {
			id = op.ID
			if op.Status != "running" {
				t.Errorf("admission status: %s", op.Status)
			}
		}
	}
	if id == "" {
		t.Fatal("admission created no external-control history")
	}
	run(t, w, domain.Command{Type: "session.detach", SessionID: s.ID}, p)
	after := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]string{"sessionId": s.ID})}, human).Data.Operations.Items
	for _, op := range after {
		if op.ID == id {
			if op.Status != "uncertain" || op.CompletedAt == nil || op.Actor != p.ID {
				t.Fatalf("external period lost uncertainty: %+v", op)
			}
			encoded := string(raw(op))
			if !strings.Contains(encoded, `"owner":"external-program"`) || !strings.Contains(encoded, `"since":`) || !strings.Contains(encoded, `"until":`) || !strings.Contains(encoded, `"endReason":"external_control_ended"`) {
				t.Fatalf("external period missing evidence: %s", encoded)
			}
			if strings.Contains(encoded, a.Ticket) {
				t.Fatal("history leaked ticket")
			}
		}
	}
	run(t, w, domain.Command{Type: "session.resume", SessionID: s.ID}, human)
	items := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items
	var item *domain.AttentionItem
	for _, candidate := range items {
		if candidate.OperationID == id {
			copy := candidate
			item = &copy
		}
	}
	if item == nil || item.Kind != "outcome" || item.Title != "External control" {
		t.Fatalf("no distinct external uncertainty inbox item: %+v", items)
	}
	revision := item.Revision
	run(t, w, domain.Command{Type: "outcome.reconcile", Kind: "operation", ID: id, RequestID: "reconcile", Outcome: "not_applied", Reason: "Inspected the external period.", ExpectedRevision: &revision}, human)
	remaining := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items
	for _, candidate := range remaining {
		if candidate.OperationID == id {
			t.Fatal("reconciled external period remains unresolved")
		}
	}
	history := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]string{"sessionId": s.ID})}, human).Data.Operations.Items
	for _, op := range history {
		if op.ID == id && op.Status != "uncertain" {
			t.Fatal("reconciliation rewrote original uncertainty")
		}
	}
}
