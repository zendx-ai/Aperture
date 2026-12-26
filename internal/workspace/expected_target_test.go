package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestHumanExpectedTargetChecksGenerationAfterQueue(t *testing.T) {
	b := newFake()
	b.wait = true
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, queued := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := w.Execute(ctx, domain.Command{Type: "session.act", SessionID: s.ID, Action: &domain.BrowserAction{Type: "reload"}}, human)
		first <- err
	}()
	select {
	case <-b.entered:
	case <-ctx.Done():
		t.Fatal("first input did not start")
	}
	go func() {
		_, err := w.Execute(ctx, domain.Command{Type: "session.act", SessionID: s.ID, Action: &domain.BrowserAction{Type: "reload"}, ExpectedTarget: &domain.ExpectedTarget{Generation: s.Generation, PageID: "page-1", Revision: 0}}, human)
		queued <- err
	}()
	for {
		operations := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]any{"limit": 100})}, human).Data.Operations.Items
		pending := 0
		for _, operation := range operations {
			if operation.Type == "session.act" && operation.Status == "running" {
				pending++
			}
		}
		if pending == 2 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("guarded input did not enter the queue")
		}
		time.Sleep(time.Millisecond)
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: s.ID}, human)
	if err := <-queued; code(err) != "stale_target" {
		t.Fatalf("queued human target accepted old generation: %v", err)
	}
	if err := <-first; err == nil {
		t.Fatal("takeover did not interrupt first input")
	}
	if len(b.actions) != 1 {
		t.Fatalf("queued stale input dispatched: %d", len(b.actions))
	}
}

type lateTargetBrowser struct{ *fakeBrowser }

func (b *lateTargetBrowser) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return &browser.Error{Code: "stale_target", Message: "The active page changed before dispatch."}
}

func TestExpectedTargetRuntimeErrorIsConflict(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &lateTargetBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.ID, Action: &domain.BrowserAction{Type: "reload"}, ExpectedTarget: &domain.ExpectedTarget{Generation: s.Generation, PageID: "page-1", Revision: 0}}, human)
	var problem *workspace.Error
	if !errors.As(err, &problem) || problem.Code != "stale_target" || problem.StatusCode != 409 {
		t.Fatalf("runtime target failure must be 409: %+v", err)
	}
}

func TestHumanExpectedTargetRejectsStaleCommandsAndBindsReplay(t *testing.T) {
	b := newFake()
	b.records = []domain.ResearchRecord{{Text: "Local record"}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	valid := domain.ExpectedTarget{Generation: s.Generation, PageID: "page-1", Revision: 0}
	for _, kind := range []string{"session.act", "session.extract"} {
		command := domain.Command{Type: kind, SessionID: s.ID, Input: raw(domain.ExtractInput{}), ExpectedTarget: &valid}
		if kind == "session.act" {
			command.Input = nil
			command.Action = &domain.BrowserAction{Type: "reload"}
		}
		for _, target := range []domain.ExpectedTarget{{Generation: s.Generation + 1, PageID: "page-1", Revision: 0}, {Generation: s.Generation, PageID: "other-page", Revision: 0}, {Generation: s.Generation, PageID: "page-1", Revision: 1}} {
			command.ExpectedTarget = &target
			if _, err := w.Execute(context.Background(), command, human); code(err) != "stale_target" {
				t.Fatalf("%s accepted stale target %+v: %v", kind, target, err)
			}
		}
		command.ExpectedTarget = &valid
		if kind == "session.act" {
			command.RequestID = "guarded-replay"
		}
		run(t, w, command, human)
		if kind == "session.act" {
			run(t, w, command, human)
			changed := valid
			changed.Revision++
			command.ExpectedTarget = &changed
			if _, err := w.Execute(context.Background(), command, human); code(err) != "request_conflict" {
				t.Fatalf("replay ignored changed target: %v", err)
			}
		}
	}
	if len(b.actions) != 1 {
		t.Fatalf("stale/replayed command dispatched %d actions", len(b.actions))
	}
	old := valid
	run(t, w, domain.Command{Type: "session.takeover", SessionID: s.ID}, human)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{}), ExpectedTarget: &old}, human); code(err) != "stale_target" {
		t.Fatalf("delayed human capture survived takeover: %v", err)
	}
}

func TestGuardedHumanTakeoverPreservesAgentScope(t *testing.T) {
	if os.Getenv("APERTURE_TEST_DISPATCH_CLASSIFICATION") != "1" {
		t.Skip("requires native Chrome integration")
	}
	t.Setenv("APERTURE_TEST_DISPLAY", "headless")
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<title>Review</title><article>Local review</article>")
	}))
	defer outside.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, outside.URL, 302) }))
	defer origin.Close()
	dir := t.TempDir()
	w, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	allowed := []string{origin.URL}
	session := run(t, w, domain.Command{Type: "session.quick", URL: origin.URL, AllowedOrigins: &allowed}, agent).Data.Session
	if session.Control != "attention" {
		t.Fatalf("unexpected control after redirect: %s", session.Control)
	}
	takeover := run(t, w, domain.Command{Type: "session.takeover", SessionID: session.ID, OmitState: true}, human).Data.Session
	observe := domain.Command{Type: "session.observe", SessionID: session.ID, OmitState: true}
	if len(takeover.Pages) == 0 || takeover.ActivePageID == nil {
		t.Fatal("missing human takeover page")
	}
	target := &domain.ExpectedTarget{Generation: takeover.Generation, PageID: *takeover.ActivePageID, Revision: takeover.Pages[0].Revision}
	act := domain.Command{Type: "session.act", SessionID: session.ID, ExpectedTarget: target, Action: &domain.BrowserAction{Type: "scroll", Y: new(100.0)}}
	run(t, w, act, human)
	result := run(t, w, domain.Command{Type: "session.extract", SessionID: session.ID, ExpectedTarget: target, Input: raw(map[string]any{"selector": "article"})}, human)
	if result.Data.Added == nil || *result.Data.Added != 1 {
		t.Fatal("guarded human capture did not operate on the redirected page")
	}
	run(t, w, domain.Command{Type: "session.act", SessionID: session.ID, Action: &domain.BrowserAction{Type: "reload"}}, human)
	state, err := w.StateFor(t.Context(), human)
	if err != nil || len(state.Sessions) != 1 || len(state.Sessions[0].Pages) == 0 || state.Sessions[0].Pages[0].Revision <= target.Revision {
		t.Fatalf("human state failed to track the new document: %v", err)
	}
	if _, err := w.Execute(t.Context(), observe, agent); code(err) != "scope_violation" {
		t.Fatalf("expected agent scope rejection, got %v", err)
	}
}
