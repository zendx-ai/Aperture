package workspace_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestRecoverRotatesOwnedGrantAndReplaysPrivately(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	first := run(t, w, domain.Command{Type: "session.quick"}, p).Data
	c := domain.Command{Type: "session.recover", SessionID: first.Session.ID, RequestID: "recover"}
	recovered := run(t, w, c, p).Data
	if recovered.Lease == nil || recovered.Lease.Generation != first.Lease.Generation+1 || recovered.Lease.Token == first.Lease.Token {
		t.Fatalf("recovery did not replace the old grant: %+v", recovered)
	}
	replay := run(t, w, c, p).Data
	if *replay.Lease != *recovered.Lease {
		t.Fatal("replay rotated or lost the grant")
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.acquire", SessionID: c.SessionID, Owner: p.ID}, p)
	if code(err) != "control_busy" {
		t.Fatalf("ordinary acquire stole ownership: %v", err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: c.SessionID, RequestID: "old-input", Lease: first.Lease, Action: &domain.BrowserAction{Type: "reload"}}, p)
	if code(err) != "stale_lease" {
		t.Fatalf("old grant survived: %v", err)
	}
	run(t, w, domain.Command{Type: "session.act", SessionID: c.SessionID, RequestID: "new-input", Lease: recovered.Lease, Action: &domain.BrowserAction{Type: "reload"}}, p)
	other := run(t, w, domain.Command{Type: "session.quick"}, p).Data
	c.SessionID = other.Session.ID
	_, err = w.Execute(context.Background(), c, p)
	if code(err) != "request_conflict" {
		t.Fatalf("changed request payload: %v", err)
	}
	c.SessionID = "missing-session"
	_, err = w.Execute(context.Background(), c, p)
	if code(err) != "request_conflict" {
		t.Fatalf("changed request bypassed conflict through a missing session: %v", err)
	}
}

func TestConcurrentRecoverDrainsInputAndReturnsOneGrant(t *testing.T) {
	b := newFake()
	b.wait = true
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	first := run(t, w, domain.Command{Type: "session.quick"}, p).Data
	inputDone := make(chan error, 1)
	go func() {
		_, err := w.Execute(t.Context(), domain.Command{Type: "session.act", SessionID: first.Session.ID, Lease: first.Lease, RequestID: "old-input", Action: &domain.BrowserAction{Type: "reload"}}, p)
		inputDone <- err
	}()
	<-b.entered
	var group sync.WaitGroup
	replies := make(chan domain.CommandResult, 8)
	errors := make(chan error, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			result, err := w.Execute(t.Context(), domain.Command{Type: "session.recover", SessionID: first.Session.ID, RequestID: "recover-once"}, p)
			replies <- result
			errors <- err
		}()
	}
	group.Wait()
	close(replies)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent identical recovery failed: %v", err)
		}
	}
	if err := <-inputDone; err == nil {
		t.Fatal("old input was not cancelled and drained")
	}
	var lease *domain.Lease
	for result := range replies {
		if result.Data.Lease == nil {
			t.Fatal("recovery omitted grant")
		}
		if lease == nil {
			lease = result.Data.Lease
		}
		if *result.Data.Lease != *lease || lease.Generation != first.Lease.Generation+1 {
			t.Fatal("concurrent recovery rotated more than once")
		}
	}
}

func TestRecoverRejectsIneligibleControllers(t *testing.T) {
	for _, scenario := range []string{"client", "credential", "attention", "external", "run", "cleanup", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			b := newFake()
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
			if scenario == "run" {
				p.ID = "run:attempt"
			}
			first := run(t, w, domain.Command{Type: "session.quick"}, p).Data
			want := "control_busy"
			switch scenario {
			case "client":
				p.ID = "another-client"
			case "credential":
				p.CredentialID = "another-credential"
			case "attention":
				run(t, w, domain.Command{Type: "session.attention", SessionID: first.Session.ID, Reason: "Sign in", Lease: first.Lease}, p)
			case "external":
				db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec(`UPDATE sessions SET data=json_set(data,'$.external',json('{"status":"attached","generation":1}')) WHERE id=?`, first.Session.ID)
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
				want = "externally_controlled"
			case "cleanup":
				b.stopFailure = true
				_, err := w.Execute(t.Context(), domain.Command{Type: "session.stop", SessionID: first.Session.ID, Lease: first.Lease}, p)
				if err == nil {
					t.Fatal("cleanup fixture did not fail")
				}
				want = "session_not_running"
			case "stopped":
				run(t, w, domain.Command{Type: "session.stop", SessionID: first.Session.ID, Lease: first.Lease}, p)
				want = "session_not_running"
			}
			_, err = w.Execute(t.Context(), domain.Command{Type: "session.recover", SessionID: first.Session.ID, RequestID: "recover"}, p)
			if code(err) != want {
				t.Fatalf("got %v, want %s", err, want)
			}
		})
	}
}

func TestResumeToAgentDeliversStableNoteAfterLostRecoverReply(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	first := run(t, w, domain.Command{Type: "session.quick"}, p).Data
	run(t, w, domain.Command{Type: "session.attention", SessionID: first.Session.ID, Reason: "Sign in", Lease: first.Lease}, p)
	run(t, w, domain.Command{Type: "session.takeover", SessionID: first.Session.ID}, human)
	resumed := run(t, w, domain.Command{Type: "session.resume", SessionID: first.Session.ID, To: "agent", Note: "Signed in"}, human).Data
	if resumed.Session.Control != "agent" || resumed.Session.Owner == nil || *resumed.Session.Owner != p.ID || resumed.Lease != nil {
		t.Fatalf("bad return to agent: %+v", resumed)
	}
	c := domain.Command{Type: "session.recover", SessionID: first.Session.ID, RequestID: "lost-reply"}
	recovered := run(t, w, c, p).Data
	replay := run(t, w, c, p).Data
	if len(recovered.ResumeNotes) != 1 || recovered.ResumeNotes[0].ID == "" || recovered.ResumeNotes[0].Note != "Signed in" || len(replay.ResumeNotes) != 1 || replay.ResumeNotes[0] != recovered.ResumeNotes[0] || *replay.Lease != *recovered.Lease {
		t.Fatalf("resume note or grant lost on replay: %+v / %+v", recovered, replay)
	}
}

func TestRecoveryExpiryNeverRedispatchesAndRevocationClearsAgentHandoff(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	first := run(t, w, domain.Command{Type: "session.quick"}, p).Data
	c := domain.Command{Type: "session.recover", SessionID: first.Session.ID, RequestID: "expire"}
	grant := run(t, w, c, p).Data.Lease
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE documents SET data=json_set(data,'$.expiresAt','2000-01-01T00:00:00Z') WHERE kind='sensitive-reply'`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, err := w.Execute(t.Context(), c, p)
		if code(err) != "replay_expired" {
			t.Fatalf("expired request redispatched: %v", err)
		}
	}
	run(t, w, domain.Command{Type: "session.act", SessionID: c.SessionID, Lease: grant, Action: &domain.BrowserAction{Type: "reload"}, RequestID: "still-current"}, p)
	run(t, w, domain.Command{Type: "session.attention", SessionID: c.SessionID, Reason: "Sign in", Lease: grant}, p)
	if err := w.RevokeCredential(t.Context(), p.CredentialID); err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.resume", SessionID: c.SessionID, To: "agent"}, human)
	if code(err) != "control_busy" {
		t.Fatalf("revoked credential retained return-to-agent authority: %v", err)
	}
}
