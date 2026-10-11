package workspace_test

import (
	"context"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type reopenBindingRuntime struct {
	*fakeBrowser
	reading chan struct{}
}

func (r *reopenBindingRuntime) ReadBindingTarget(ctx context.Context, _ string, _ domain.BindingTarget) (domain.BindingValue, error) {
	select {
	case r.reading <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return domain.BindingValue{}, ctx.Err()
}

// The first binding holds the session queue. The second binding queues before
// Reopen, then checks request replay under runMu when the first is cancelled.
func TestReopenAndBindingDoNotDeadlock(t *testing.T) {
	r := &reopenBindingRuntime{fakeBrowser: newFake(), reading: make(chan struct{}, 1)}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	completed := false
	defer func() {
		if completed {
			w.Close()
		}
	}()
	s := run(t, w, domain.Command{Type: "session.quick", Display: domain.DisplayHeadless}, human).Data.Session
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	value := "exact"
	bind := domain.Command{Type: "session.bind", SessionID: s.ID, RequestID: "first", Input: raw(domain.FieldBinding{Selector: "#input", Value: domain.ValueRef{Kind: "text", Text: &value}})}
	done := make(chan error, 3)
	go func() { _, e := w.Execute(ctx, bind, human); done <- e }()
	select {
	case <-r.reading:
	case <-ctx.Done():
		t.Fatal("binding did not reach the browser boundary")
	}
	bind.RequestID = "second"
	go func(c domain.Command) { _, e := w.Execute(ctx, c, human); done <- e }(bind)
	time.Sleep(40 * time.Millisecond)
	go func() {
		_, e := w.Execute(ctx, domain.Command{Type: "session.reopen", SessionID: s.ID, Display: domain.DisplayWindow}, human)
		done <- e
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("bind and Reopen deadlocked instead of completing after cancellation")
		}
	}
	completed = true
	state, err := w.State(ctx)
	if err != nil || len(state.Sessions) != 2 {
		t.Fatalf("Reopen did not return a replacement session: %+v, %v", state.Sessions, err)
	}
}
