package workspace_test

import (
	"context"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestRowReadRequiresCurrentLeaseAndValidSettings(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	c := domain.Command{Type: "session.rows", SessionID: started.Session.ID, Input: raw(map[string]any{"selector": "article"})}
	expect := func(codeWant string) {
		t.Helper()
		if _, err := w.Execute(context.Background(), c, agent); code(err) != codeWant {
			t.Fatalf("want %s, got %v", codeWant, err)
		}
	}
	expect("lease_required")
	c.Lease = started.Lease
	valid := c.Input
	for _, input := range []string{
		`{}`, `{"selector":" "}`, `{"selector":"p","limit":0}`, `{"selector":"p","limit":501}`,
		`{"selector":"p","offset":-1}`, `{"selector":"p","offset":null}`, `{"selector":"p","offset":1.5}`,
		`{"selector":"p","collectionId":"never-save"}`, `{"selector":"p","expression":"alert(1)"}`,
		`{"selector":"p","Selector":"article"}`, `{"selector":"p","selector":"article"}`,
	} {
		c.Input = []byte(input)
		expect("validation_error")
	}
	c.Input = valid
	c.ExpectedTarget = &domain.ExpectedTarget{Generation: started.Lease.Generation, PageID: "another-page"}
	expect("stale_target")
	c.ExpectedTarget = nil
	run(t, w, domain.Command{Type: "session.takeover", SessionID: c.SessionID}, human)
	expect("stale_lease")
}

// A renderer can finish a read after cancellation. The revoked controller
// must never receive data returned by that late response.
type lateRowsBrowser struct {
	*fakeBrowser
	reading chan struct{}
}

func (r *lateRowsBrowser) Rows(ctx context.Context, _ string, _ domain.RowQuery) (domain.RowPage, error) {
	close(r.reading)
	<-ctx.Done()
	return domain.RowPage{Items: []domain.Row{{Text: "late result"}}}, nil
}

func TestRowReadDiscardsReplyAfterTakeover(t *testing.T) {
	b := &lateRowsBrowser{fakeBrowser: newFake(), reading: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	c := domain.Command{Type: "session.rows", SessionID: started.Session.ID, Lease: started.Lease, Input: raw(domain.RowQuery{Selector: "p"}), OmitState: true}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type result struct {
		data domain.CommandResult
		err  error
	}
	done := make(chan result, 1)
	go func() { data, err := w.Execute(ctx, c, agent); done <- result{data, err} }()
	select {
	case <-b.reading:
	case out := <-done:
		t.Fatalf("read failed early: %v", out.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := w.Execute(ctx, domain.Command{Type: "session.takeover", SessionID: c.SessionID}, human); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-done:
		if code(out.err) != "stale_lease" || out.data.Data.Rows != nil {
			t.Fatalf("late result after takeover: %v", out.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

type enrichedRowsBrowser struct{ *changingEngineLookup }

func (b *enrichedRowsBrowser) Rows(context.Context, string, domain.RowQuery) (domain.RowPage, error) {
	return domain.RowPage{PageID: "page-1", Items: []domain.Row{{Text: "read before refresh"}}}, nil
}

func TestRowReadDiscardsReplyRevokedDuringStateRefresh(t *testing.T) {
	b := &enrichedRowsBrowser{&changingEngineLookup{fakeBrowser: newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	command := domain.Command{Type: "session.rows", SessionID: start.Session.ID, Lease: start.Lease, Input: raw(domain.RowQuery{Selector: "article"})}
	changed := false
	b.update = func() error {
		_, err := w.Execute(t.Context(), domain.Command{Type: "session.takeover", SessionID: start.Session.ID, OmitState: true}, human)
		changed = err == nil
		return err
	}
	result, err := w.Execute(t.Context(), command, agent)
	if !changed || code(err) != "stale_lease" || result.Data.Rows != nil || result.State != nil {
		t.Fatalf("revoked read was published after refresh: takeover=%t error=%v", changed, err)
	}
}
