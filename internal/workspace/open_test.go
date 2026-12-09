package workspace_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestProfileOpenControlledAndReplay(t *testing.T) {
	for _, principal := range []domain.Principal{human, agent} {
		t.Run(principal.Kind, func(t *testing.T) {
			browser := newFake()
			w, err := workspace.New(t.TempDir(), browser)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Open"})}, human).Data.Profile
			started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, principal)
			command := domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: "https://example.test/record", RequestID: "open-once"}
			if principal.Kind == "agent" {
				command.Lease = started.Data.Lease
			}
			before := len(browser.actions)
			first := run(t, w, command, principal)
			replay := run(t, w, command, principal)
			if len(browser.actions) != before+1 || browser.actions[before].Type != "newPage" || browser.actions[before].URL != command.URL {
				t.Fatalf("expected one record tab, got %+v", browser.actions[before:])
			}
			if first.Data.OperationID == "" || first.Data.OperationID != replay.Data.OperationID {
				t.Fatalf("receipt changed: %+v %+v", first.Data, replay.Data)
			}
			for _, op := range first.State.Operations {
				if op.ID == first.Data.OperationID && (op.Type != "profile.open" || op.Status != "succeeded") {
					t.Fatalf("open receipt: %+v", op)
				}
			}
			command.URL = "https://example.test/other"
			_, err = w.Execute(context.Background(), command, principal)
			if code(err) != "request_conflict" {
				t.Fatalf("changed replay: %v", err)
			}
		})
	}
}

func TestProfileOpenAcquiresAndProtectsLeaseReplay(t *testing.T) {
	for _, principal := range []domain.Principal{human, {Kind: "agent", ID: "open-agent", CredentialID: "open-credential"}} {
		t.Run(principal.Kind, func(t *testing.T) {
			dir := t.TempDir()
			browser := newFake()
			w, err := workspace.New(dir, browser)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Unowned"})}, human).Data.Profile
			started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
			run(t, w, domain.Command{Type: "session.release", SessionID: started.Data.Session.ID}, human)
			c := domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: "https://example.test/new", RequestID: "acquire-once"}
			before := len(browser.actions)
			first := run(t, w, c, principal)
			again := run(t, w, c, principal)
			if first.Data.Session.Control != principal.Kind || first.Data.Session.Owner == nil || *first.Data.Session.Owner != principal.ID || len(browser.actions) != before+1 {
				t.Fatalf("acquisition/replay: %+v", first.Data)
			}
			if principal.Kind == "agent" {
				if first.Data.Lease == nil || again.Data.Lease == nil || *first.Data.Lease != *again.Data.Lease {
					t.Fatal("response-loss replay must return the same private grant")
				}
				db, err := os.ReadFile(filepath.Join(dir, "workspace.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(db, []byte(first.Data.Lease.Token)) {
					t.Fatal("plaintext grant persisted")
				}
				run(t, w, domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: again.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#next"}}, principal)
			}
			run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
			if principal.Kind == "agent" {
				_, err := w.Execute(context.Background(), c, principal)
				if code(err) != "control_busy" {
					t.Fatalf("revoked grant replay: %v", err)
				}
			}
		})
	}
}

func TestProfileOpenConflictsAndCopyURL(t *testing.T) {
	cases := []struct {
		code, status, control string
		cleanup               bool
		owner                 *string
		deleted               bool
	}{
		{code: "profile_stopped", status: "stopped"},
		{code: "profile_deleted", deleted: true},
		{code: "session_starting", status: "starting"},
		{code: "session_stopping", status: "stopping"},
		{code: "cleanup_pending", status: "crashed", cleanup: true},
		{code: "control_busy", status: "running", control: "agent", owner: new("another-agent")},
		{code: "in_attention", status: "running", control: "attention"},
		{code: "externally_controlled", status: "running", control: "external"},
		{code: "run_busy", status: "running", control: "agent", owner: new("run:active")},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			dir := t.TempDir()
			browser := newFake()
			w, err := workspace.New(dir, browser)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Conflict"})}, human).Data.Profile
			st, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if tc.deleted {
				if _, err := st.Exec("DELETE FROM documents WHERE kind='profile' AND id=?", profile.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				s := domain.Session{ID: "fixture-session", ProfileID: profile.ID, Status: tc.status, Control: tc.control, Owner: tc.owner, CleanupPending: tc.cleanup, Generation: 1, Pages: []domain.PageInfo{}}
				if tc.code == "run_busy" {
					s.CredentialID = *s.Owner
				}
				payload, _ := json.Marshal(s)
				if _, err := st.Exec("INSERT INTO sessions(id,profile_id,status,data,lease_hash) VALUES(?,?,?,?,?)", s.ID, s.ProfileID, s.Status, string(payload), ""); err != nil {
					t.Fatal(err)
				}
			}
			c := domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: "https://example.test/record?q=one#source", RequestID: "blocked"}
			_, err = w.Execute(context.Background(), c, human)
			var problem *workspace.Error
			if code(err) != tc.code || !errors.As(err, &problem) || problem.URL != c.URL || problem.CanStart != (tc.code == "profile_stopped") {
				t.Fatalf("conflict: %#v %v", problem, err)
			}
			if len(browser.actions) != 0 {
				t.Fatal("conflict dispatched browser input")
			}
		})
	}
}

func TestProfileOpenScopeAndCredentialRedaction(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Scope"})}, human).Data.Profile
	origins := []string{"https://example.test:443"}
	run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID, AllowedOrigins: &origins}, human)
	run(t, w, domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: "https://example.test/allowed", RequestID: "allowed"}, human)
	before := len(browser.actions)
	for i, target := range []string{"https://elsewhere.test/denied", "https://private-user:private-password@example.test/path"} {
		_, err := w.Execute(context.Background(), domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: target, RequestID: fmt.Sprintf("denied-%d", i)}, human)
		want := "scope_violation"
		if i == 1 {
			want = "invalid_url"
		}
		var problem *workspace.Error
		if code(err) != want || !errors.As(err, &problem) {
			t.Fatalf("scope/URL: %v", err)
		}
		encoded, _ := json.Marshal(problem)
		if strings.Contains(string(encoded), "private-user") || strings.Contains(string(encoded), "private-password") {
			t.Fatalf("URL credentials leaked: %s", encoded)
		}
	}
	if len(browser.actions) != before {
		t.Fatal("rejected address dispatched input")
	}
}

func TestProfileOpenStoppedRetryNeedsNewRequest(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Stopped retry"})}, human).Data.Profile
	c := domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "stopped"}
	if _, err := w.Execute(t.Context(), c, human); code(err) != "profile_stopped" {
		t.Fatalf("stopped: %v", err)
	}
	run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	before := len(b.actions)
	if _, err := w.Execute(t.Context(), c, human); code(err) != "profile_stopped" {
		t.Fatalf("changed original outcome: %v", err)
	}
	if len(b.actions) != before {
		t.Fatal("a stopped request opened a tab on replay")
	}
	c.RequestID = "started"
	run(t, w, c, human)
	if len(b.actions) != before+1 {
		t.Fatal("the new request did not open a tab")
	}
}

func TestProfileOpenInFlightReplayAndTakeover(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "In flight"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, agent)
	b.mu.Lock()
	b.wait = true
	b.mu.Unlock()
	c := domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "in-flight", Lease: started.Data.Lease}
	done := make(chan error, 1)
	go func() { _, err := w.Execute(context.Background(), c, agent); done <- err }()
	select {
	case <-b.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("open never entered the runtime")
	}
	if _, err := w.Execute(t.Context(), c, agent); code(err) != "request_in_progress" {
		t.Fatalf("in-flight replay: %v", err)
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
	err = <-done
	var problem *workspace.Error
	if code(err) != "action_interrupted" || !errors.As(err, &problem) || problem.OperationID == "" {
		t.Fatalf("lost interrupted receipt: %v", err)
	}
	result := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]string{"sessionId": started.Data.Session.ID})}, human)
	found := false
	for _, op := range result.Data.Operations.Items {
		if op.ID == problem.OperationID {
			found = true
			if op.Status != "uncertain" {
				t.Fatalf("interrupted input: %+v", op)
			}
		}
	}
	if !found {
		t.Fatal("interrupted receipt missing")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	tabs := 0
	for _, a := range b.actions {
		if a.Type == "newPage" {
			tabs++
		}
	}
	if tabs != 1 {
		t.Fatalf("in-flight replay dispatched %d tabs", tabs)
	}
}

func TestProfileOpenExpiredPrivateReplyNeverRedispatches(t *testing.T) {
	dir := t.TempDir()
	b := newFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Expired replay"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	run(t, w, domain.Command{Type: "session.release", SessionID: started.Data.Session.ID}, human)
	c := domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "expires"}
	run(t, w, c, agent)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE documents SET data=json_set(data,'$.expiresAt','2000-01-01T00:00:00Z') WHERE kind='sensitive-reply'`); err != nil {
		t.Fatal(err)
	}
	before := len(b.actions)
	if _, err := w.Execute(t.Context(), c, agent); code(err) != "replay_expired" {
		t.Fatalf("expired replay: %v", err)
	}
	if len(b.actions) != before {
		t.Fatal("expired reply opened another tab")
	}
}

func TestProfileOpenDoesNotTreatClientLabelAsRunController(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Client label"})}, human).Data.Profile
	principal := domain.Principal{Kind: "agent", ID: "run:research", CredentialID: "real-agent-credential"}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, principal)
	run(t, w, domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "client-label", Lease: started.Data.Lease}, principal)
}
