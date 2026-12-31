package workspace_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type unhealthyBrowser struct{ *fakeBrowser }

func (b *unhealthyBrowser) Health(context.Context, string) (domain.SessionHealth, error) {
	return domain.SessionHealth{SessionID: "dead", Status: "crashed", RuntimeReachable: false, Reason: "session_closed: test connection closed"}, nil
}

func TestStartWaitsForCapacityAndFailsFastWhenSessionDies(t *testing.T) {
	ctx := t.Context()
	base := newFake()
	w, err := workspace.New(t.TempDir(), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	first := run(t, w, domain.Command{Type: "session.quick"}, agent)
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "second", "startUrl": "https://example.test/start"})}, agent).Data.Profile
	// Free the only slot shortly after the wait begins.
	go func() {
		time.Sleep(180 * time.Millisecond)
		_, _ = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: first.Data.Session.ID}, human)
	}()
	started, err := w.Execute(ctx, domain.Command{Type: "session.start", ProfileID: profile.ID, WaitMS: 3000}, agent)
	if err != nil {
		t.Fatalf("session.start did not wait for capacity: %v", err)
	}
	if started.Data.Session == nil || started.Data.Session.Status != "running" {
		t.Fatalf("waiting start did not produce a running session: %+v", started.Data.Session)
	}
	// A dead runtime is discovered by health before any full navigation dispatch.
	dead := new(unhealthyBrowser)
	dead.fakeBrowser = newFake()
	dead.url = "https://www.tripadvisor.com/Attractions-g1.html"
	w2, err := workspace.New(t.TempDir(), dead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w2.Close() })
	live := run(t, w2, domain.Command{Type: "session.quick", URL: "https://www.tripadvisor.com/Attractions-g1.html"}, agent)
	health := run(t, w2, domain.Command{Type: "session.health", SessionID: live.Data.Session.ID}, agent)
	if health.Data.Health == nil || health.Data.Health.Healthy || health.Data.Health.Recommendation != "restart_profile" || !health.Data.Health.Recoverable {
		t.Fatalf("unexpected dead-session health: %+v", health.Data.Health)
	}
	if health.Data.Health.TargetOrigin != "https://www.tripadvisor.com" || health.Data.Health.LastGoodPage == nil {
		t.Fatalf("health omitted target/last-good context: %+v", health.Data.Health)
	}
	_, err = w2.Execute(ctx, domain.Command{Type: "session.act", SessionID: live.Data.Session.ID, Lease: live.Data.Lease, Action: &domain.BrowserAction{Type: "navigate", URL: "https://www.tripadvisor.com/Attractions-g2.html"}}, agent)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "session_not_running" || !strings.Contains(coded.Message, "Target origin: https://www.tripadvisor.com") || coded.Details == nil || coded.Details.Health == nil {
		t.Fatalf("navigation did not fail fast with health context: %v", err)
	}
	if len(dead.actions) != 0 {
		t.Fatalf("navigation reached dead runtime: %+v", dead.actions)
	}
}

type solvedShellBrowser struct{ *fakeBrowser }

func (b *solvedShellBrowser) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Info(ctx, id)
	if err == nil && len(info.Pages) > 0 {
		info.Pages[0].Title = "tripadvisor.com"
		info.Pages[0].URL = "https://www.tripadvisor.com/Attractions-g1.html"
	}
	return info, err
}

func (b *solvedShellBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Launch(ctx, in)
	if err == nil {
		info.Challenge = &domain.ChallengeState{Kind: "datadome", Phase: "solved", SolvedAt: "2026-12-29T00:00:00Z"}
		if len(info.Pages) > 0 {
			info.Pages[0].Title = "tripadvisor.com"
			info.Pages[0].URL = "https://www.tripadvisor.com/Attractions-g1.html"
		}
	}
	return info, err
}

func TestSolvedChallengeOnShellPageBecomesManualAttention(t *testing.T) {
	base := newFake()
	base.url = "https://www.tripadvisor.com/Attractions-g1.html"
	b := &solvedShellBrowser{fakeBrowser: base}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	started := run(t, w, domain.Command{Type: "session.quick", URL: base.url}, agent)
	waited := run(t, w, domain.Command{Type: "session.waitForChallenge", SessionID: started.Data.Session.ID}, agent)
	if waited.Data.Challenge == nil || waited.Data.Challenge.Phase != "manual_attention" || !waited.Data.Challenge.ManualAttention {
		t.Fatalf("solved shell was not downgraded to manual attention: %+v", waited.Data.Challenge)
	}
	if waited.Data.Session == nil || waited.Data.Session.Challenge == nil || !waited.Data.Session.Challenge.ManualAttention {
		t.Fatalf("manual-attention state was not reported on returned session view: %+v", waited.Data.Session)
	}
	// Verify read-only session.waitForChallenge did NOT persist manual_attention into workspace storage.
	stateAfter, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range stateAfter.Sessions {
		if s.ID == started.Data.Session.ID && s.Challenge != nil && s.Challenge.ManualAttention {
			t.Fatalf("read-only session.waitForChallenge mutated stored session state: %+v", s.Challenge)
		}
	}
}

type deadFetchBrowser struct{ *unhealthyBrowser }

func (b *deadFetchBrowser) Fetch(context.Context, string, domain.FetchInput) (domain.FetchResult, error) {
	return domain.FetchResult{}, errors.New("should not dispatch to dead runtime")
}

func TestFetchOnCrashedRuntimeDoesNotDeadlockAndActChecksLeaseFirst(t *testing.T) {
	ctx := t.Context()
	dead := &deadFetchBrowser{unhealthyBrowser: &unhealthyBrowser{fakeBrowser: newFake()}}
	dead.url = "https://example.test/page"
	w, err := workspace.New(t.TempDir(), dead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	live := run(t, w, domain.Command{Type: "session.quick", URL: dead.url}, agent)

	// Missing lease must fail with lease_required BEFORE running lostSession cleanup.
	_, err = w.Execute(ctx, domain.Command{
		Type:      "session.act",
		SessionID: live.Data.Session.ID,
		Action:    &domain.BrowserAction{Type: "navigate", URL: "https://example.test/next"},
	}, agent)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "lease_required" {
		t.Fatalf("expected lease_required before health cleanup, got %v", err)
	}

	// Valid lease on session.fetch against a crashed runtime must return session_not_running cleanly without deadlocking.
	done := make(chan error, 1)
	go func() {
		_, e := w.Execute(ctx, domain.Command{
			Type:      "session.fetch",
			SessionID: live.Data.Session.ID,
			Lease:     live.Data.Lease,
			Input:     raw(domain.FetchInput{URL: "https://example.test/api"}),
		}, agent)
		done <- e
	}()
	select {
	case err = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("session.fetch deadlocked on crashed runtime")
	}
	if !errors.As(err, &coded) || coded.Code != "session_not_running" {
		t.Fatalf("expected session_not_running from crashed fetch, got %v", err)
	}
}

type unresponsiveBrowser struct{ *fakeBrowser }

func (b *unresponsiveBrowser) Health(context.Context, string) (domain.SessionHealth, error) {
	return domain.SessionHealth{
		SessionID:        "slow",
		Status:           "unresponsive",
		RuntimeReachable: false,
		Reason:           "session_unresponsive: browser did not reply within the health probe deadline",
	}, nil
}

func TestSessionHealthIsReadOnlyAndDistinguishesUnresponsiveFromCrashed(t *testing.T) {
	ctx := t.Context()
	// 1. Read-only health probe must NOT mutate a dead session's stored status.
	dead := &unhealthyBrowser{fakeBrowser: newFake()}
	dead.url = "https://www.tripadvisor.com/Attractions-g1.html"
	w, err := workspace.New(t.TempDir(), dead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	live := run(t, w, domain.Command{Type: "session.quick", URL: dead.url}, agent)
	health := run(t, w, domain.Command{Type: "session.health", SessionID: live.Data.Session.ID}, agent)
	if health.Data.Health == nil || health.Data.Health.Healthy || health.Data.Health.Status != "crashed" || health.Data.Health.Recommendation != "restart_profile" {
		t.Fatalf("unexpected dead health: %+v", health.Data.Health)
	}
	// Stored session remains "running" after read-only session.health until a mutating operation or stop acts on it.
	state, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range state.Sessions {
		if s.ID == live.Data.Session.ID && s.Status != "running" {
			t.Fatalf("read-only session.health mutated stored status to %q", s.Status)
		}
	}

	// 2. Unresponsive browser returns Recommendation=wait and browser_timeout on navigate without destroying session.
	slow := &unresponsiveBrowser{fakeBrowser: newFake()}
	slow.url = "https://www.tripadvisor.com/Attractions-g1.html"
	wSlow, err := workspace.New(t.TempDir(), slow)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wSlow.Close() })
	slowLive := run(t, wSlow, domain.Command{Type: "session.quick", URL: slow.url}, agent)
	slowHealth := run(t, wSlow, domain.Command{Type: "session.health", SessionID: slowLive.Data.Session.ID}, agent)
	if slowHealth.Data.Health == nil || slowHealth.Data.Health.Status != "unresponsive" || slowHealth.Data.Health.Recommendation != "wait" {
		t.Fatalf("unexpected unresponsive health: %+v", slowHealth.Data.Health)
	}
	_, err = wSlow.Execute(ctx, domain.Command{
		Type:      "session.act",
		SessionID: slowLive.Data.Session.ID,
		Lease:     slowLive.Data.Lease,
		Action:    &domain.BrowserAction{Type: "navigate", URL: "https://other.example.test/page"},
	}, agent)
	var coded *workspace.Error
	if !errors.As(err, &coded) || coded.Code != "browser_timeout" || coded.Details == nil || coded.Details.Health == nil || coded.Details.Health.TargetOrigin != "https://other.example.test" {
		t.Fatalf("unresponsive navigation did not fail with browser_timeout and pending target origin: %v", err)
	}
}

func TestSessionRestartHonorsWaitAndBoundaries(t *testing.T) {
	ctx := t.Context()
	base := newFake()
	w, err := workspace.New(t.TempDir(), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "worker-1", "startUrl": "https://example.test/start"})}, agent).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, agent)
	restarted := run(t, w, domain.Command{Type: "session.restart", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, WaitMS: 2000}, agent)
	if restarted.Data.Session == nil || restarted.Data.Session.ID == started.Data.Session.ID || restarted.Data.Session.Status != "running" || restarted.Data.Lease == nil {
		t.Fatalf("session.restart did not create a fresh running session and lease: %+v", restarted.Data)
	}
	// Disposable quick profile cannot be restarted.
	quick := run(t, w, domain.Command{Type: "session.quick", URL: "https://example.test"}, agent)
	if _, err := w.Execute(ctx, domain.Command{Type: "session.restart", SessionID: quick.Data.Session.ID, Lease: quick.Data.Lease}, agent); err == nil {
		t.Fatal("session.restart allowed disposable quick profile")
	}
	// Human-controlled session cannot be restarted by an agent.
	run(t, w, domain.Command{Type: "session.takeover", SessionID: restarted.Data.Session.ID}, human)
	if _, err := w.Execute(ctx, domain.Command{Type: "session.restart", SessionID: restarted.Data.Session.ID, Lease: restarted.Data.Lease}, agent); err == nil {
		t.Fatal("session.restart bypassed human control")
	}
}

type liveTransitionBrowser struct {
	*fakeBrowser
	calls int
}

func (b *liveTransitionBrowser) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Info(ctx, id)
	if err != nil {
		return info, err
	}
	b.calls++
	if b.calls < 3 {
		info.Challenge = &domain.ChallengeState{Kind: "datadome", Phase: "solving", Detail: "dragging"}
	} else {
		info.Challenge = &domain.ChallengeState{Kind: "datadome", Phase: "solved", SolvedAt: "2026-12-30T00:00:00Z"}
		if len(info.Pages) > 0 {
			info.Pages[0].Title = "Palace Museum - Tripadvisor"
			info.Pages[0].URL = "https://www.tripadvisor.com/Attraction_Review-g1.html"
		}
	}
	return info, nil
}

func TestWaitForChallengePollsLiveRuntimeState(t *testing.T) {
	base := newFake()
	base.url = "https://www.tripadvisor.com/Attraction_Review-g1.html"
	b := &liveTransitionBrowser{fakeBrowser: base}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	started := run(t, w, domain.Command{Type: "session.quick", URL: base.url}, agent)
	timeout := 3000
	waited := run(t, w, domain.Command{Type: "session.waitForChallenge", SessionID: started.Data.Session.ID, TimeoutMS: &timeout}, agent)
	if waited.Data.Challenge == nil || waited.Data.Challenge.Phase != "solved" || waited.Data.Challenge.ManualAttention {
		t.Fatalf("live solved challenge did not complete cleanly: %+v", waited.Data.Challenge)
	}
	if b.calls < 3 {
		t.Fatalf("expected live polling across transitions, got %d calls", b.calls)
	}
}

func TestQuickPrechecksCapacityAndStopIdleBulkCleanupAndWaitUntil(t *testing.T) {
	ctx := t.Context()
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	first := run(t, w, domain.Command{Type: "session.quick", URL: "https://example.test/one"}, agent)

	// Capacity full: session.quick must fail BEFORE creating a throwaway disposable profile.
	beforeState, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Execute(ctx, domain.Command{Type: "session.quick", URL: "https://example.test/two"}, agent); err == nil {
		t.Fatal("expected capacity_exceeded on second quick session")
	}
	afterState, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterState.Profiles) != len(beforeState.Profiles) {
		t.Fatalf("failed quick start created profile noise: before=%d after=%d", len(beforeState.Profiles), len(afterState.Profiles))
	}

	// waitUntil validation accepts commit/none and rejects bogus values.
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "session.act",
		SessionID: first.Data.Session.ID,
		Lease:     first.Data.Lease,
		Action:    &domain.BrowserAction{Type: "navigate", URL: "https://example.test/fast", WaitUntil: "commit"},
	}, agent); err != nil {
		t.Fatalf("valid waitUntil=commit rejected: %v", err)
	}
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "session.act",
		SessionID: first.Data.Session.ID,
		Lease:     first.Data.Lease,
		Action:    &domain.BrowserAction{Type: "navigate", URL: "https://example.test/bad", WaitUntil: "networkidle"},
	}, agent); err == nil {
		t.Fatal("invalid waitUntil was accepted")
	}

	// Move session to attention and verify human-only session.stopIdle.
	run(t, w, domain.Command{Type: "session.attention", SessionID: first.Data.Session.ID, Lease: first.Data.Lease, Reason: "stale"}, agent)
	if _, err := w.Execute(ctx, domain.Command{Type: "session.stopIdle", Input: raw(map[string]any{"includeAttention": true})}, agent); err == nil {
		t.Fatal("agent was allowed to invoke human-only session.stopIdle")
	}
	skipped := run(t, w, domain.Command{Type: "session.stopIdle", Input: raw(map[string]any{"includeAttention": false})}, human)
	if skipped.Data.StopIdle == nil || len(skipped.Data.StopIdle.Stopped) != 0 || skipped.Data.StopIdle.Skipped != 1 {
		t.Fatalf("expected attention session to be skipped by default: %+v", skipped.Data.StopIdle)
	}
	stopped := run(t, w, domain.Command{Type: "session.stopIdle", Input: raw(map[string]any{"includeAttention": true})}, human)
	if stopped.Data.StopIdle == nil || len(stopped.Data.StopIdle.Stopped) != 1 || stopped.Data.StopIdle.Stopped[0] != first.Data.Session.ID {
		t.Fatalf("expected attention session to be stopped when includeAttention=true: %+v", stopped.Data.StopIdle)
	}
}
