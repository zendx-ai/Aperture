package workspace_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type boundaryCaptureBrowser struct {
	*collectingBrowser
	captured chan string
}

func (b *boundaryCaptureBrowser) CapturePage(ctx context.Context, sid string, input domain.PageCaptureInput) (domain.PageCapture, error) {
	c, e := b.collectingBrowser.CapturePage(ctx, sid, input)
	b.captured <- sid
	return c, e
}

func TestTakeoverAndPageCommitHaveOneAuthorityOrdering(t *testing.T) {
	for _, operation := range []string{"session.takeover", "session.attention", "session.release"} {
		for _, winner := range []string{"takeover", "commit"} {
			t.Run(operation+"/"+winner, func(t *testing.T) {
				b := &boundaryCaptureBrowser{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}, captured: make(chan string, 1)}
				w, err := workspace.New(t.TempDir(), b)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				boundary, release, advanced := make(chan struct{}), make(chan struct{}), make(chan struct{})
				var releaseOnce sync.Once
				releaseGate := func() { releaseOnce.Do(func() { close(release) }) }
				defer releaseGate()
				var once sync.Once
				gate := func() { once.Do(func() { close(boundary); <-release }) }
				// The takeover-winning barrier sits immediately before the combined
				// generation-check/commit transition, while the commit-winning barrier
				// sits inside it after its grant has been validated.
				before, validated := gate, func() {}
				if winner == "commit" {
					before = func() {}
					validated = gate
				}
				workspace.SetAuthoritySchedulingForTest(w, nil, before, validated, func(c domain.Command) {
					if c.Type == operation {
						close(advanced)
					}
				})
				profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Atomic"})}, human).Data.Profile
				task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Atomic", "config": taskConfig(profile.ID)})}, human).Data.Task
				r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
				var sid string
				select {
				case sid = <-b.captured:
				case <-time.After(3 * time.Second):
					t.Fatal("capture missing")
				}
				awaitAuthority(t, boundary, "page commit boundary")
				takeover := make(chan error, 1)
				go func() {
					command := domain.Command{Type: operation, SessionID: sid}
					if operation == "session.attention" {
						command.Reason = "Inspect source"
					}
					_, e := w.Execute(context.Background(), command, human)
					takeover <- e
				}()
				if winner == "takeover" {
					awaitAuthority(t, advanced, "takeover generation persisted")
				}
				releaseGate()
				select {
				case err = <-takeover:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("takeover deadlocked")
				}
				got := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
				rows := run(t, w, domain.Command{Type: "run.records", RunID: r.ID}, human).Data.Records
				expected := 0
				if winner == "commit" {
					expected = 1
				}
				if got.Progress.Records != expected || got.Progress.Pages != expected || got.Result.Revision != expected || rows.Total != expected {
					t.Fatalf("%s won but saved page advanced incorrectly: run=%+v rows=%+v", winner, got, rows)
				}
				if got.Status == "running" || got.Status == "queued" {
					t.Fatalf("%s left the Run %s without its Session lease", operation, got.Status)
				}
				if expected == 0 && got.Cursor != nil {
					t.Fatalf("stale page advanced cursor: %+v", got.Cursor)
				}
				if expected == 1 && (got.Cursor == nil || got.Cursor.PageSequence != 1) {
					t.Fatalf("valid commit lost cursor: %+v", got.Cursor)
				}
				// Exercise concurrent public control after the ordered transition. Both
				// must finish within the bound, including the runMu -> controlMu path.
				completed := make(chan error, 2)
				for _, op := range []string{"run.pause", "run.cancel"} {
					go func(op string) {
						_, e := w.Execute(context.Background(), domain.Command{Type: op, RunID: r.ID, RequestID: op}, human)
						completed <- e
					}(op)
				}
				for range 2 {
					select {
					case e := <-completed:
						if e != nil && code(e) != "run_state_conflict" {
							t.Fatal(e)
						}
					case <-time.After(3 * time.Second):
						t.Fatal("concurrent controls deadlocked")
					}
				}
				final := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
				if final.Progress.Records != expected || final.Progress.Pages != expected || final.Result.Revision != expected {
					t.Fatalf("control allowed another commit: %+v", final)
				}
			})
		}
	}

}
