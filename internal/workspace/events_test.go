package workspace

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestParseEventCursor(t *testing.T) {
	boot := "0123456789abcdef"
	cases := []struct {
		name      string
		raw       string
		head      uint64
		oldest    uint64
		hasRing   bool
		wantAfter uint64
		wantReset bool
		wantWhy   string
	}{
		{name: "empty", raw: "", head: 10, oldest: 1, hasRing: true, wantAfter: 10},
		{name: "valid replay", raw: boot + ":5", head: 10, oldest: 2, hasRing: true, wantAfter: 5},
		{name: "at head", raw: boot + ":10", head: 10, oldest: 2, hasRing: true, wantAfter: 10},
		{name: "oldest boundary", raw: boot + ":4", head: 10, oldest: 5, hasRing: true, wantAfter: 4},
		{name: "expired ring", raw: boot + ":3", head: 2010, oldest: 11, hasRing: true, wantAfter: 2010, wantReset: true, wantWhy: "cursor_expired"},
		{name: "empty ring", raw: boot + ":1", head: 2, oldest: 0, hasRing: false, wantAfter: 2, wantReset: true, wantWhy: "cursor_expired"},
		{name: "future seq", raw: boot + ":11", head: 10, oldest: 1, hasRing: true, wantAfter: 10, wantReset: true, wantWhy: "future_cursor"},
		{name: "boot mismatch", raw: "fedcba9876543210:5", head: 10, oldest: 1, hasRing: true, wantAfter: 10, wantReset: true, wantWhy: "boot_mismatch"},
		{name: "malformed no colon", raw: "badcursor", head: 10, oldest: 1, hasRing: true, wantAfter: 10, wantReset: true, wantWhy: "invalid_cursor"},
		{name: "non hex boot", raw: "zzzzzzzz:1", head: 10, oldest: 1, hasRing: true, wantAfter: 10, wantReset: true, wantWhy: "invalid_cursor"},
		{name: "zero seq before ring", raw: boot + ":0", head: 5, oldest: 1, hasRing: true, wantAfter: 0, wantReset: false, wantWhy: ""},
		{name: "zero seq expired", raw: boot + ":0", head: 2005, oldest: 6, hasRing: true, wantAfter: 2005, wantReset: true, wantWhy: "cursor_expired"},
		{name: "negative seq", raw: boot + ":-1", head: 10, oldest: 1, hasRing: true, wantAfter: 10, wantReset: true, wantWhy: "invalid_cursor"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			after, reset, why := parseEventCursor(tc.raw, boot, tc.head, tc.oldest, tc.hasRing)
			if after != tc.wantAfter || reset != tc.wantReset || why != tc.wantWhy {
				t.Fatalf("got (%d, %v, %q), want (%d, %v, %q)", after, reset, why, tc.wantAfter, tc.wantReset, tc.wantWhy)
			}
		})
	}
}

func TestEventBusRingReplayAndOverflow(t *testing.T) {
	eb := newEventBus()
	defer eb.Close()
	principal := domain.Principal{Kind: "human", ID: "local-user"}

	total := eventRingCapacity + 50
	for i := 1; i <= total; i++ {
		eb.Publish("session", map[string]any{"sessionId": fmt.Sprintf("ses_%d", i), "status": "running"})
	}

	oldestSeq := uint64(total - eventRingCapacity + 1)
	if sub := eb.Subscribe(eb.bootID+":"+strconv.FormatUint(oldestSeq-2, 10), principal, nil); !sub.NeedReset || sub.ResetReason != "cursor_expired" {
		sub.Close()
		t.Fatalf("expected cursor_expired reset, got needReset=%v reason=%q", sub.NeedReset, sub.ResetReason)
	} else {
		sub.Close()
	}

	sub := eb.Subscribe(eb.bootID+":"+strconv.FormatUint(oldestSeq-1, 10), principal, nil)
	if sub.NeedReset {
		sub.Close()
		t.Fatalf("unexpected reset at oldest boundary: %q", sub.ResetReason)
	}
	if len(sub.InitialReplay) != eventRingCapacity {
		sub.Close()
		t.Fatalf("got %d replay events, want %d", len(sub.InitialReplay), eventRingCapacity)
	}
	if sub.InitialReplay[0].Seq != oldestSeq || sub.InitialReplay[len(sub.InitialReplay)-1].Seq != uint64(total) {
		sub.Close()
		t.Fatalf("unexpected replay bounds: %d..%d", sub.InitialReplay[0].Seq, sub.InitialReplay[len(sub.InitialReplay)-1].Seq)
	}
	sub.Close()

	slow := eb.Subscribe("", principal, nil)
	defer slow.Close()
	fast := eb.Subscribe("", principal, nil)
	defer fast.Close()

	fastDone := make(chan int, 1)
	drained := make(chan struct{})
	go func() {
		count := 0
		for range fast.Events() {
			count++
			if count == subscriberQueueSize {
				close(drained)
			}
		}
		fastDone <- count
	}()

	for i := 0; i < subscriberQueueSize+20; i++ {
		// Let the active reader drain a full queue before the overflow
		// phase. Otherwise a busy host can leave both subscribers idle.
		if i == subscriberQueueSize {
			select {
			case <-drained:
			case <-time.After(5 * time.Second):
				t.Fatal("active subscriber did not drain the queue")
			}
		}
		eb.Publish("operation", map[string]any{"operationId": fmt.Sprintf("op_%d", i), "status": "running"})
	}
	if !slow.Overflowed() {
		t.Fatal("expected slow subscriber to overflow")
	}
	select {
	case <-slow.Overflow():
	default:
		t.Fatal("expected slow subscriber overflow signal to close")
	}
	fast.Close()
	if got := <-fastDone; got != subscriberQueueSize+20 {
		t.Fatalf("draining subscriber got %d events, want %d", got, subscriberQueueSize+20)
	}
	if fast.Overflowed() {
		t.Fatal("drained subscriber unexpectedly marked overflowed")
	}
}

func TestEventBusConcurrentZeroGapReplayAndRedaction(t *testing.T) {
	eb := newEventBus()
	defer eb.Close()
	human := domain.Principal{Kind: "human", ID: "local-user"}
	agent := domain.Principal{Kind: "agent", ID: "cli", CredentialID: "tok_1"}

	eb.Publish("attention", map[string]any{
		"action":      "session.dialog",
		"sessionId":   "ses_1",
		"detail":      strings.Repeat("x", 300) + " Bearer super-secret-token",
		"leaseToken":  "secret-should-drop",
		"extraSecret": "hidden",
	})

	agentSub := eb.Subscribe(eb.bootID+":0", agent, nil)
	agentSub.Close()
	// Verify sanitizer dropped disallowed keys, truncated detail, and redacted secrets.
	eb.mu.Lock()
	ev := eb.ring[0]
	eb.mu.Unlock()
	if _, ok := ev.Data["leaseToken"]; ok {
		t.Fatal("disallowed key preserved by sanitizer")
	}
	if _, ok := ev.Data["extraSecret"]; ok {
		t.Fatal("disallowed key preserved by sanitizer")
	}
	if detail, _ := ev.Data["detail"].(string); len([]rune(detail)) > 240 || strings.Contains(detail, "super-secret-token") {
		t.Fatalf("unexpected detail: %q", detail)
	}
	if red, ok := redactEventForPrincipal(ev, agent); !ok {
		t.Fatal("expected agent event to remain deliverable")
	} else if _, hasDialogAction := red.Data["action"]; hasDialogAction {
		t.Fatal("expected session.dialog action filtered from agent event")
	}
	if red, ok := redactEventForPrincipal(ev, human); !ok || red.Data["action"] != "session.dialog" {
		t.Fatalf("expected human dialog action preserved, got %v %v", ok, red.Data)
	}
	if _, ok := redactEventForPrincipal(ev, domain.Principal{}); ok {
		t.Fatal("empty principal should be rejected")
	}

	// Publish concurrently while attaching a new subscriber at a prior cursor.
	cursor := eb.bootID + ":1"
	const burst = 100
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < burst; i++ {
			eb.Publish("state", map[string]any{"command": "profile.update", "profileId": fmt.Sprintf("p_%d", i)})
		}
	}()

	sub := eb.Subscribe(cursor, human, nil)
	defer sub.Close()
	seen := make([]uint64, 0, burst+1)
	for _, r := range sub.InitialReplay {
		seen = append(seen, r.Seq)
	}
	wantEnd := uint64(1 + burst + 1)
	liveDone := make(chan []uint64, 1)
	go func() {
		var liveSeqs []uint64
		for live := range sub.Events() {
			liveSeqs = append(liveSeqs, live.Seq)
			if live.Seq >= wantEnd {
				break
			}
		}
		liveDone <- liveSeqs
	}()
	wg.Wait()
	eb.Publish("state", map[string]any{"command": "profile.update", "profileId": "tail"})
	seen = append(seen, <-liveDone...)
	for i, seq := range seen {
		want := uint64(2 + i)
		if seq != want {
			t.Fatalf("sequence gap or duplicate at index %d: got %d, want %d", i, seq, want)
		}
	}
}

func TestEventBusConcurrentOverflowAndCloseDoesNotDeadlock(t *testing.T) {
	eb := newEventBus()
	defer eb.Close()
	human := domain.Principal{Kind: "human", ID: "local-user"}

	for round := 0; round < 50; round++ {
		sub := eb.Subscribe("", human, nil)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sub.Close()
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < subscriberQueueSize+8; i++ {
				eb.Publish("state", map[string]any{"command": "profile.update", "profileId": fmt.Sprintf("r%d_%d", round, i)})
			}
		}()
		wg.Wait()
		select {
		case <-sub.Overflow():
		default:
			t.Fatalf("round %d: overflow channel not closed after close/overflow", round)
		}
	}
}
