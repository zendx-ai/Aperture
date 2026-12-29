package workspace_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestCapacityAgreesWithAdmissionAndQuickRollback(t *testing.T) {
	ctx := t.Context()
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	quick := run(t, w, domain.Command{Type: "session.quick"}, agent)
	session, lease := quick.Data.Session, quick.Data.Lease
	assertCapacity := func(active, reserved, available int, control, reason string) {
		t.Helper()
		capacity, err := w.Capacity(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if capacity.Max != 1 || capacity.Active != active || capacity.Reserved != reserved ||
			capacity.Available != available || len(capacity.Holders) != reserved {
			t.Fatalf("unexpected capacity: %+v", capacity)
		}
		state, err := w.State(ctx)
		if err != nil || !reflect.DeepEqual(capacity, state.Capacity) {
			t.Fatalf("capacity differs from workspace state: %+v, %+v, %v", capacity, state.Capacity, err)
		}
		if reserved == 0 {
			return
		}
		holder := capacity.Holders[0]
		if holder.SessionID != session.ID || holder.ProfileID != session.ProfileID || holder.Control != control ||
			!strings.Contains(holder.Reason, reason) {
			t.Fatalf("unexpected holder: %+v", holder)
		}
		payload, err := json.Marshal(capacity)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{lease.Token, agent.ID, browser.url, "private reason"} {
			if strings.Contains(string(payload), value) {
				t.Fatal("capacity exposed private session details")
			}
		}
	}

	assertCapacity(1, 1, 0, "agent", "session is open")
	_, err = w.Execute(ctx, domain.Command{Type: "session.quick"}, agent)
	if code(err) != "capacity_exceeded" || len(browser.launches) != 1 {
		t.Fatalf("a second Quick session was not rejected before launch: %v", err)
	}
	state, err := w.State(ctx)
	if err != nil || len(state.Profiles) != 1 {
		t.Fatalf("rejected Quick session left a profile: %v, %v", len(state.Profiles), err)
	}
	run(t, w, domain.Command{Type: "session.attention", SessionID: session.ID, Lease: lease, Reason: "private reason"}, agent)
	assertCapacity(1, 1, 0, "attention", "needs attention")

	browser.stopFailure = true
	_, err = w.Execute(ctx, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	if code(err) != "browser_stop_failed" {
		t.Fatalf("want failed cleanup: %v", err)
	}
	assertCapacity(0, 1, 0, "attention", "cleanup is pending")
	_, err = w.Execute(ctx, domain.Command{Type: "session.quick"}, agent)
	if code(err) != "capacity_exceeded" {
		t.Fatalf("admission ignored pending cleanup: %v", err)
	}

	browser.stopFailure = false
	run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	assertCapacity(0, 0, 1, "", "")
}

type capacityBrowser struct {
	*fakeBrowser
	infoCalls int
}

func (b *capacityBrowser) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	b.infoCalls++
	return b.fakeBrowser.Info(ctx, id)
}

func TestCapacityReadsStoredStateWithoutInspectingBrowsers(t *testing.T) {
	browser := &capacityBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	quick := run(t, w, domain.Command{Type: "session.quick"}, agent)
	browser.closed = true
	before := browser.infoCalls
	capacity, err := w.Capacity(t.Context())
	if err != nil || capacity.Reserved != 1 || capacity.Holders[0].SessionID != quick.Data.Session.ID || browser.infoCalls != before {
		t.Fatalf("capacity depended on live inspection: %+v, %v", capacity, err)
	}
}

func TestCapacityUsesBothClientAndCredential(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	a := domain.Principal{Kind: "agent", ID: "client-a", CredentialID: "credential-x"}
	result := run(t, w, domain.Command{Type: "session.quick"}, a)
	for _, test := range []struct {
		viewer domain.Principal
		mine   bool
	}{
		{a, true},
		{domain.Principal{Kind: "agent", ID: "client-b", CredentialID: a.CredentialID}, false},
		{domain.Principal{Kind: "agent", ID: a.ID, CredentialID: "credential-y"}, false},
		{human, false},
	} {
		view, err := w.CapacityFor(t.Context(), test.viewer)
		if err != nil || len(view.Holders) != 1 || view.Holders[0].Mine != test.mine {
			t.Fatalf("unexpected view: %v, %v", view, err)
		}
		state, err := w.StateFor(t.Context(), test.viewer)
		if err != nil || !reflect.DeepEqual(state.Capacity, view) {
			t.Fatalf("state differs from dedicated view: %+v %+v %v", state.Capacity, view, err)
		}
	}
	run(t, w, domain.Command{Type: "session.attention", SessionID: result.Data.Session.ID, Lease: result.Data.Lease, Reason: "check"}, a)
	view, err := w.CapacityFor(t.Context(), a)
	if err != nil || len(view.Holders) != 1 || view.Holders[0].Mine {
		t.Fatalf("attention should release the controller: %+v %v", view, err)
	}
}

func TestQuickReportsUnconfirmedDisposal(t *testing.T) {
	b := &failingQuickBrowser{fakeBrowser: newFake(), launched: make(chan string, 1), release: make(chan struct{})}
	b.stopFailure = true
	close(b.release)
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.quick"}, agent)
	id := <-b.launched
	if err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "cleanup-plan") || !strings.Contains(err.Error(), "person") {
		t.Fatalf("missing recovery guidance: %v", err)
	}
	plan := run(t, w, domain.Command{Type: "profile.cleanupPlan", ProfileID: id, OmitState: true}, agent).Data.CleanupPlan
	if plan.ProfileState != "disposable" || len(plan.Trash.Blockers) == 0 || plan.Trash.Blockers[0].Kind != "session" || plan.Trash.Blockers[0].Action != "ask_human_to_retry_stop" {
		t.Fatalf("missing cleanup holder: %+v", plan)
	}
	view, err := w.Capacity(t.Context())
	if err != nil || view.Reserved != 1 || view.Holders[0].ProfileID != id {
		t.Fatalf("failed launch must retain cleanup reservation: %+v %v", view, err)
	}
	b.stopFailure = false
	run(t, w, domain.Command{Type: "session.stop", SessionID: view.Holders[0].SessionID}, human)
}

func TestCapacityDistinguishesCrashCleanupFromFailedLaunch(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	launch := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	b.closed, b.stopFailure = true, true
	state, err := w.State(t.Context())
	if err != nil || state.Capacity.Reserved != 1 || len(state.Sessions) != 1 || state.Sessions[0].FailureReason == nil {
		t.Fatalf("failed to observe cleanup: %v", err)
	}
	if strings.Contains(state.Capacity.Holders[0].Reason, "failed to start") {
		t.Error("a running browser crash was reported as a failed launch")
	}
	plan := run(t, w, domain.Command{Type: "profile.cleanupPlan", ProfileID: launch.Session.ProfileID, OmitState: true}, agent).Data.CleanupPlan
	if len(plan.Trash.Blockers) != 1 || plan.Trash.Blockers[0].Action != "retry_authorized_stop" {
		t.Errorf("lost cleanup guidance for the original grant: %+v", plan.Trash)
	}
	b.stopFailure = false
	run(t, w, domain.Command{Type: "session.stop", SessionID: launch.Session.ID, Lease: launch.Lease}, agent)
}

type capacityLaunchGate struct {
	*fakeBrowser
	pendingProfile string
	entered        chan struct{}
	release        chan struct{}
}

func (b *capacityLaunchGate) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	if in.Profile.ID == b.pendingProfile {
		close(b.entered)
		select {
		case <-ctx.Done():
			return domain.RuntimeSessionInfo{}, ctx.Err()
		case <-b.release:
		}
	}
	return b.fakeBrowser.Launch(ctx, in)
}

func TestCapacityKeepsReservationsDuringConcurrentStart(t *testing.T) {
	b := &capacityLaunchGate{fakeBrowser: newFake(), entered: make(chan struct{}), release: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 3})}, human)
	waiting := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	run(t, w, domain.Command{Type: "session.attention", SessionID: waiting.Session.ID, Lease: waiting.Lease, Reason: "waiting for the operator"}, agent)
	pending := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	b.stopFailure = true
	_, err = w.Execute(ctx, domain.Command{Type: "session.stop", SessionID: pending.ID}, human)
	b.stopFailure = false
	if code(err) != "browser_stop_failed" {
		t.Fatalf("expected pending cleanup, got %v", err)
	}
	b.pendingProfile = run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Starting"})}, human).Data.Profile.ID
	result := make(chan error, 1)
	go func() {
		_, err := w.Execute(ctx, domain.Command{Type: "session.start", ProfileID: b.pendingProfile, OmitState: true}, human)
		result <- err
	}()
	select {
	case <-b.entered:
	case err := <-result:
		t.Fatalf("launch did not reach the barrier: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	assertFull := func(limit, active int) {
		t.Helper()
		c, err := w.CapacityFor(ctx, agent)
		if err != nil || c.Max != limit || c.Active != active || c.Reserved != 3 || c.Available != 0 || len(c.Holders) != 3 {
			t.Fatalf("inconsistent capacity: %+v, %v", c, err)
		}
		for _, h := range c.Holders {
			if h.Mine {
				t.Fatal("agent acquired a reserved session")
			}
		}
		if _, err = w.Execute(ctx, domain.Command{Type: "session.quick", OmitState: true}, agent); code(err) != "capacity_exceeded" {
			t.Fatalf("extra start was not refused: %v", err)
		}
	}
	assertFull(3, 1)
	change := domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 2}), OmitState: true}
	if _, err = w.Execute(ctx, change, agent); code(err) != "human_required" {
		t.Fatalf("expected a human-only change, got %v", err)
	}
	if _, err = w.Execute(ctx, change, human); err != nil {
		t.Fatal(err)
	}
	assertFull(2, 1)
	close(b.release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	assertFull(2, 2)
	state, err := w.State(ctx)
	if err != nil || len(state.Profiles) != 3 || state.Capacity.Available != 0 || state.Capacity.Reserved != 3 {
		t.Fatalf("a denied start changed the workspace: %v", err)
	}
}
