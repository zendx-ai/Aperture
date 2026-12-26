package workspace_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type windowLookup struct {
	*fakeBrowser
	entered chan string
	release map[string]chan struct{}
}

type windowRefreshKey struct{}

func (b *windowLookup) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	if ctx.Value(windowRefreshKey{}) == nil {
		return b.fakeBrowser.Info(ctx, id)
	}
	select {
	case b.entered <- id:
	case <-ctx.Done():
		return domain.RuntimeSessionInfo{}, ctx.Err()
	}
	select {
	case <-b.release[id]:
		return domain.RuntimeSessionInfo{
			Pages:        []domain.PageInfo{{ID: "page-" + id, Title: "Window " + id}},
			ActivePageID: new("page-" + id),
		}, nil
	case <-ctx.Done():
		return domain.RuntimeSessionInfo{}, ctx.Err()
	}
}

func TestStateInspectsIndependentWindowsWithoutBlockingEachOther(t *testing.T) {
	b := &windowLookup{fakeBrowser: newFake(), entered: make(chan string, 2), release: make(map[string]chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for range 2 {
		s := run(t, w, domain.Command{Type: "session.quick"}, agent).Data.Session
		b.release[s.ID] = make(chan struct{})
	}
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), windowRefreshKey{}, true), 3*time.Second)
	defer cancel()
	type result struct {
		state domain.WorkspaceState
		err   error
	}
	done := make(chan result, 1)
	go func() {
		state, err := w.StateFor(ctx, agent)
		done <- result{state, err}
	}()
	// Keep the first browser busy until the second has also been queried.
	var ids [2]string
	for i := range ids {
		select {
		case ids[i] = <-b.entered:
		case <-ctx.Done():
			t.Fatal("one blocked browser prevented the other window from being inspected")
		}
	}
	if ids[0] == ids[1] || b.release[ids[0]] == nil || b.release[ids[1]] == nil {
		t.Fatal("queried the wrong sessions")
	}
	close(b.release[ids[1]])
	close(b.release[ids[0]])
	got := <-done
	if got.err != nil || len(got.state.Sessions) != 2 {
		t.Fatal("window state unavailable", got.err)
	}
	for _, s := range got.state.Sessions {
		if s.ActivePageID == nil || *s.ActivePageID != "page-"+s.ID || len(s.Pages) != 1 || s.Pages[0].Title != "Window "+s.ID {
			t.Fatal("live data was associated with the wrong window")
		}
	}
}

// Commit a second outcome at the real boundary between stored summaries
// and a live engine lookup. A state response may describe either snapshot,
// but must never pair one outcome with the other snapshot's inbox.
type changingEngineLookup struct {
	*fakeBrowser
	update func() error
}

func (f *changingEngineLookup) Engines(ctx context.Context) ([]domain.EngineStatus, error) {
	if update := f.update; update != nil {
		f.update = nil
		if err := update(); err != nil {
			return nil, err
		}
	}
	return f.fakeBrowser.Engines(ctx)
}

func TestStateRejectsPartialSnapshotOnEngineFailure(t *testing.T) {
	browser := &changingEngineLookup{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "session.quick"}, agent)
	browser.update = func() error { return errors.New("engine catalog unavailable") }
	state, err := w.StateFor(t.Context(), agent)
	if err == nil || !reflect.DeepEqual(state, domain.WorkspaceState{}) {
		t.Fatal("failed lookup exposed a partial workspace snapshot")
	}
}

func TestStateKeepsOperationAndAttentionInSameSnapshot(t *testing.T) {
	dir := t.TempDir()
	browser := &changingEngineLookup{fakeBrowser: newFake()}
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	op := domain.Operation{ID: "snapshot-op", Type: "session.act", Actor: "reader", Summary: "Local fixture", CreatedAt: "2026-12-26T00:00:00Z", Status: "succeeded"}
	if _, err = db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,NULL,?)", op.ID, op.CreatedAt, op.Status, string(raw(op))); err != nil {
		t.Fatal(err)
	}
	browser.update = func() error {
		op.Status = "uncertain"
		_, err := db.Exec("UPDATE operations SET status=?,data=? WHERE id=?", op.Status, string(raw(op)), op.ID)
		return err
	}
	for attempt := range 2 {
		state, err := w.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Operations) != 1 || state.OperationCount != 1 || state.Attention == nil {
			t.Fatal("incomplete state")
		}
		pending := state.Operations[0].Status == "uncertain"
		if pending != (state.Attention.Count == 1) {
			t.Fatalf("mixed transaction snapshots: status=%s, attention=%d", state.Operations[0].Status, state.Attention.Count)
		}
		if attempt == 1 && !pending {
			t.Fatal("a later state did not include the committed outcome")
		}
	}
}
