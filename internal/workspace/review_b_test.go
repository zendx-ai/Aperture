package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestReviewBOpenFailureKeepsAcquiredLease(t *testing.T) {
	b := &action11Runtime{fakeBrowser: newFake(), failure: action11Error{"target_not_found"}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Open failure"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	run(t, w, domain.Command{Type: "session.release", SessionID: started.Data.Session.ID}, human)
	c := domain.Command{Type: "profile.open", ProfileID: profile.ID, URL: "https://example.test/record", RequestID: "failed-open"}
	var first *domain.Lease
	for i := 0; i < 2; i++ {
		_, err = w.Execute(t.Context(), c, agent)
		var withLease interface{ LeaseValue() *domain.Lease }
		if code(err) != "target_not_found" || !errors.As(err, &withLease) || withLease.LeaseValue() == nil {
			t.Fatalf("failed open lost acquired lease: %v", err)
		}
		if i == 0 {
			first = withLease.LeaseValue()
		} else if *first != *withLease.LeaseValue() {
			t.Fatal("replay changed lease")
		}
	}
	b.failure = nil
	run(t, w, domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: first, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, agent)
}

func TestReviewBOpenExpiredRecordsArePruned(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Expired open"})}, human).Data.Profile
	if _, err = w.Execute(t.Context(), domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "stopped-open"}, human); code(err) != "profile_stopped" {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expired := time.Now().Add(-26 * time.Hour).UTC().Format(time.RFC3339Nano)
	if _, err = db.Exec("UPDATE documents SET data=json_set(data,'$.expiresAt',?) WHERE kind='profile-open'", expired); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM documents WHERE kind='profile-open'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expired open records retained: %d", count)
	}
}

func TestReviewBPrunedOpenRequestNeverDispatchesAgain(t *testing.T) {
	dir := t.TempDir()
	b := newFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Old request"})}, human).Data.Profile
	c := domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "old-request"}
	if _, err = w.Execute(t.Context(), c, human); code(err) != "profile_stopped" {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE documents SET data=json_set(data,'$.expiresAt',?) WHERE kind='profile-open'", time.Now().Add(-26*time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	b = newFake()
	w, err = workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	if _, err = w.Execute(t.Context(), c, human); code(err) != "replay_expired" || len(b.actions) != 0 {
		t.Fatalf("pruned request opened a fresh tab: %v actions=%d", err, len(b.actions))
	}
}

type startupScopeRuntime struct{ *fakeBrowser }

func (b *startupScopeRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Launch(ctx, in)
	if err != nil {
		return info, err
	}
	if in.OnScopeViolation != nil {
		err = in.OnScopeViolation(domain.ScopeDiagnostic{})
	}
	return info, err
}
func TestReviewBStartupRedirectRevokesAgent(t *testing.T) {
	b := &startupScopeRuntime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	origins := []string{"https://example.test"}
	r := run(t, w, domain.Command{Type: "session.quick", AllowedOrigins: &origins}, agent)
	if r.Data.Session.Status != "running" || r.Data.Session.Control != "attention" || r.Data.Lease != nil || r.Data.Session.AttentionReason == nil || *r.Data.Session.AttentionReason != "scope_violation" {
		t.Fatalf("startup scope attention lost: %+v", r.Data)
	}
}

func TestReviewBOpenTransientErrorCanRetry(t *testing.T) {
	dir := t.TempDir()
	b := newFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Transient"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	original, _ := json.Marshal(p)
	if _, err = db.Exec("UPDATE documents SET data=? WHERE kind='profile' AND id=?", `{"name":false}`, p.ID); err != nil {
		t.Fatal(err)
	}
	c := domain.Command{Type: "profile.open", ProfileID: p.ID, URL: "https://example.test/record", RequestID: "retry-transient"}
	if _, err = w.Execute(t.Context(), c, human); err == nil {
		t.Fatal("corrupt store unexpectedly opened link")
	}
	if _, err = db.Exec("UPDATE documents SET data=? WHERE kind='profile' AND id=?", string(original), p.ID); err != nil {
		t.Fatal(err)
	}
	run(t, w, c, human)
}

func TestReviewBHumanDialogPreservesControl(t *testing.T) {
	b := &dialog11Runtime{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick", Display: domain.DisplayHeadless}, human)
	d := domain.Dialog{ID: "dialog", PageID: "page-1", Type: "prompt"}
	b.dialog = &d
	if err = b.launches[0].OnDialog(d); err != nil {
		t.Fatal(err)
	}
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := state.Sessions[0]
	if s.Control != "human" || s.Generation != started.Data.Session.Generation || s.Owner == nil || *s.Owner != human.ID || s.Dialog == nil {
		t.Fatalf("human dialog revoked control: %+v", s)
	}
	run(t, w, domain.Command{Type: "session.dialog", SessionID: s.ID, DialogID: d.ID, Accept: new(true), PromptText: new("")}, human)
}

func TestReviewBDialogPolicyCannotBeLoosenedByAgent(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick", Dialogs: domain.DialogAttention}, agent)
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.act", SessionID: s.Data.Session.ID, Lease: s.Data.Lease, Action: &domain.BrowserAction{Type: "dialog", Policy: domain.DialogAuto}}, agent)
	if code(err) != "human_required" || len(b.actions) != 0 {
		t.Fatalf("agent loosened dialog policy: %v actions=%d", err, len(b.actions))
	}
	run(t, w, domain.Command{Type: "session.act", SessionID: s.Data.Session.ID, Lease: s.Data.Lease, Action: &domain.BrowserAction{Type: "dialog", Policy: domain.DialogAttention}}, agent)
}

func TestReviewBScopedStartupRejectsBeforeLaunch(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	origins := []string{"https://allowed.test"}
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.quick", URL: "https://elsewhere.test/start", AllowedOrigins: &origins}, agent)
	if code(err) != "scope_violation" || len(b.launches) != 0 {
		t.Fatalf("out-of-scope startup launched: %v launches=%d", err, len(b.launches))
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 0 || len(state.Operations) != 1 || state.Operations[0].Status != "failed" {
		t.Fatalf("startup receipt: %+v", state)
	}
}
