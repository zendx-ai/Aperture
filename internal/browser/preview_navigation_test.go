package browser

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

// Drive the actual viewer and its watch loop against a static tab. Each
// successful start delivers exactly one frame, even if that frame is rejected.
func TestPreviewRecoversAfterNavigation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		starts int // after navigation, excluding the initial viewer
	}{
		{"normal", 1}, {"document", 1}, {"restart", 2}, {"first frame rejected", 2},
		{"permanent", 3}, {"no frames", 3}, {"blocked", 0}, {"redirect on retry", 0},
		{"switch during lookup", 1}, {"switch on last failure", 4},
		{"return after last failure", 4}, {"return after last lookup", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, s, peer, page, other := previewFixture(t)
			synctest.Test(t, func(t *testing.T) {
				frames, stop, err := rt.StartScreencast(t.Context(), "view", []string{"https://example.test"})
				if err != nil {
					t.Fatal(err)
				}
				defer stop()
				old := readPreview(t, frames)
				synctest.Wait()
				sc := s.screencast
				if tc.name == "blocked" {
					s.screencastFrameEvent(page.page.SessionID, &proto.PageScreencastFrame{SessionID: 24, Data: []byte("queued")})
					synctest.Wait()
					if len(frames) != 1 {
						t.Fatal("did not queue a frame for the old page")
					}
				}
				starts, lookups, metrics := 0, 0, 0
				base := peer.call
				peer.calls = nil
				peer.call = func(ctx context.Context, session, method string, args any) ([]byte, error) {
					failure := errors.New("document transition")
					switchTab := func() {
						s.mu.Lock()
						s.active = other.id
						s.mu.Unlock()
						if strings.HasPrefix(tc.name, "return") {
							// Return to the original tab before the next watch tick.
							time.AfterFunc(time.Millisecond, func() {
								s.mu.Lock()
								s.active = page.id
								s.mu.Unlock()
							})
						}
					}
					switch method {
					case "Page.getFrameTree":
						lookups++
						if tc.name == "return after last lookup" {
							if lookups < 3 {
								return nil, failure
							}
							if lookups == 3 {
								switchTab()
							}
						}
						if lookups == 1 {
							switch tc.name {
							case "document", "redirect on retry":
								return nil, failure
							case "switch during lookup":
								switchTab()
							}
						}
						if tc.name == "blocked" || tc.name == "redirect on retry" {
							return []byte(`{"frameTree":{"frame":{"id":"child","loaderId":"redirect","securityOrigin":"https://another.test","url":"https://another.test/"}}}`), nil
						}
					case "Page.startScreencast":
						starts++
						switch tc.name {
						case "restart":
							if starts == 1 {
								return nil, failure
							}
						case "permanent":
							return nil, failure
						case "no frames":
							return []byte("{}"), nil
						case "switch on last failure", "return after last failure":
							if starts == 3 {
								switchTab()
							}
							if starts <= 3 {
								return nil, failure
							}
						}
					case "Page.getLayoutMetrics":
						metrics++
						if tc.name == "first frame rejected" && metrics == 1 {
							return nil, failure
						}
					}
					return base(ctx, session, method, args)
				}
				page.navigated()
				sc.notifyTopNavigated(page.page.TargetID)
				// Advance virtual time beyond all retries. Healthy viewers stay
				// idle and blocked pages wait for a new navigation.
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if starts != tc.starts || lookups == 0 {
					t.Fatalf("got %d starts, want %d after navigation; calls %v", starts, tc.starts, peer.calls)
				}
				if sc.frameSet[old.FrameID] || slices.ContainsFunc(peer.calls, func(method string) bool { return strings.HasPrefix(method, "Input.") }) {
					t.Fatal("kept old frame or replayed input")
				}
				switch tc.name {
				case "blocked", "redirect on retry":
					if slices.Contains(peer.calls, "Page.captureScreenshot") {
						t.Fatal("nudged a disallowed origin")
					}
					select {
					case <-frames:
						t.Fatal("blocked viewer should wait without sending a frame")
					default:
					}
				case "permanent", "no frames":
					select {
					case _, ok := <-frames:
						if ok {
							t.Fatal("got a frame after permanent failure")
						}
					default:
						t.Fatal("did not close viewer after bounded retries")
					}
				default:
					f := readPreview(t, frames)
					want := page
					if strings.HasPrefix(tc.name, "switch") {
						want = other
					}
					if f.PageID != want.id || f.Width != 800 || (want == page && f.DocKey == old.DocKey) {
						t.Fatal("expected an updated frame from the active page")
					}
				}
			})
		})
	}
}

func TestPreviewCloseWaitsForNavigationStop(t *testing.T) {
	t.Run("replacement", func(t *testing.T) { checkPreviewHandoff(t, false) })
	t.Run("redirect while stopping", func(t *testing.T) { checkPreviewHandoff(t, true) })
}

func checkPreviewHandoff(t *testing.T, redirect bool) {
	t.Helper()
	rt, s, peer, page, _ := previewFixture(t)
	synctest.Test(t, func(t *testing.T) {
		frames, stop, err := rt.StartScreencast(t.Context(), "view", []string{"https://example.test"})
		if err != nil {
			t.Fatal(err)
		}
		f := readPreview(t, frames)
		synctest.Wait()
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		firstStop, redirected := true, false
		base := peer.call
		peer.call = func(ctx context.Context, session, method string, args any) ([]byte, error) {
			if method == "Page.getFrameTree" && redirected {
				return []byte(`{"frameTree":{"frame":{"id":"child","loaderId":"redirect","securityOrigin":"https://another.test","url":"https://another.test/"}}}`), nil
			}
			if method == "Page.stopScreencast" && firstStop {
				firstStop = false
				close(entered)
				<-release
			}
			return base(ctx, session, method, args)
		}
		// The lookup can still report the old document during the transition.
		s.screencast.notifyTopNavigated(page.page.TargetID)
		<-entered
		err = rt.ScreencastInput(t.Context(), "view", nil, domain.ScreencastInput{
			Type: "mouseMove", PageID: f.PageID, DocKey: f.DocKey, FrameID: f.FrameID, Width: f.Width, Height: f.Height,
		})
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != "STALE_SCREENCAST_FRAME" {
			t.Errorf("old frame remained valid during stop: %v", err)
		}
		go func() { stop(); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Error("viewer returned before its previous stream stopped")
		default:
		}
		type viewer struct {
			frames <-chan domain.ScreencastFrame
			stop   func()
			err    error
		}
		replacement := make(chan viewer, 1)
		go func() {
			ch, closeViewer, openErr := rt.StartScreencast(t.Context(), "view", []string{"https://example.test"})
			replacement <- viewer{ch, closeViewer, openErr}
		}()
		synctest.Wait()
		if len(replacement) != 0 {
			t.Error("replacement started during old stream cleanup")
		}
		redirected = redirect
		peer.calls = nil
		close(release)
		<-done
		synctest.Wait()
		if _, open := <-frames; open {
			t.Fatal("unexpected frame on close")
		}
		next := <-replacement
		if next.stop != nil {
			defer next.stop()
		}
		if redirect {
			if !errors.As(next.err, &coded) || coded.Code != "SCOPE_VIOLATION" || slices.Contains(peer.calls, "Page.startScreencast") {
				t.Fatalf("started a disallowed replacement after redirect: %v, calls %v", next.err, peer.calls)
			}
			return
		}
		if next.err != nil {
			t.Fatal(next.err)
		}
		if readPreview(t, next.frames).FrameID == f.FrameID {
			t.Fatal("replacement reused the old frame")
		}
		next.stop()
		if s.screencast != nil {
			t.Fatal("viewer was not detached")
		}
	})
}

func readPreview(t *testing.T, frames <-chan domain.ScreencastFrame) domain.ScreencastFrame {
	t.Helper()
	select {
	case f, ok := <-frames:
		if !ok {
			t.Fatal("unexpected viewer close")
		}
		return f
	case <-time.After(time.Second):
		t.Fatal("no usable preview frame")
		return domain.ScreencastFrame{}
	}
}

func previewFixture(t *testing.T) (*Runtime, *running, *coordinatorPeer, *pageState, *pageState) {
	t.Helper()
	peer := &coordinatorPeer{}
	s, target := coordinatorFixture(t, peer, "page", "https://example.test/page")
	peer.call = func(_ context.Context, session, method string, args any) ([]byte, error) {
		switch method {
		case "Target.getTargets":
			return []byte(`{"targetInfos":[{"targetId":"child","type":"page","url":"https://example.test/page"},{"targetId":"second","type":"page","url":"https://example.test/page"}]}`), nil
		case "Target.attachToTarget":
			if a, ok := args.(proto.TargetAttachToTarget); ok && a.TargetID == "second" {
				return []byte(`{"sessionId":"second-session"}`), nil
			}
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Page.getFrameTree":
			if session == "second-session" {
				return []byte(`{"frameTree":{"frame":{"id":"second","loaderId":"other","securityOrigin":"https://example.test","url":"https://example.test/page"}}}`), nil
			}
			return []byte(`{"frameTree":{"frame":{"id":"child","loaderId":"new","securityOrigin":"https://example.test","url":"https://example.test/page"}}}`), nil
		case "Page.createIsolatedWorld":
			return []byte(`{"executionContextId":11}`), nil
		case "Runtime.evaluate":
			if ev, ok := args.(proto.RuntimeEvaluate); ok && ev.Expression == jsDocIdentityCheck {
				return []byte(`{"result":{"type":"boolean","value":true}}`), nil
			}
			return []byte(`{"result":{"type":"object","objectId":"doc"}}`), nil
		case "DOM.describeNode":
			return []byte(`{"node":{"backendNodeId":12}}`), nil
		case "Page.getLayoutMetrics":
			return []byte(`{"cssLayoutViewport":{"clientWidth":800,"clientHeight":600}}`), nil
		case "Page.startScreencast":
			s.screencastFrameEvent(proto.TargetSessionID(session), &proto.PageScreencastFrame{SessionID: 23, Data: []byte("frame")})
		}
		return []byte("{}"), nil
	}
	add := func(ct *coordinatedTarget) *pageState {
		ct.included = true
		close(ct.done)
		s.targets[ct.info.TargetID] = ct
		s.targetSessions[ct.session] = ct
		page, err := s.browser.PageFromTarget(ct.info.TargetID)
		if err != nil {
			t.Fatal(err)
		}
		p := s.addPage(page)
		p.attachLocator(s)
		t.Cleanup(p.clearRefs)
		return p
	}
	p := add(target)
	other := add(&coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: "second", Type: "page", URL: "https://example.test/page"}, session: "second-session", done: make(chan struct{})})
	rt := &Runtime{sessions: map[string]*running{"view": s}}
	return rt, s, peer, p, other
}
