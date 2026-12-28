package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"aperture/internal/domain"
)

const (
	eventRingCapacity   = 2000
	subscriberQueueSize = 128
)

type WorkspaceEvent struct {
	ID   string         `json:"id"`
	Seq  uint64         `json:"-"`
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type EventSubscription struct {
	ID            string
	HeadID        string
	StartID       string
	NeedReset     bool
	ResetReason   string
	InitialReplay []WorkspaceEvent

	eb         *eventBus
	subSeq     uint64
	principal  domain.Principal
	authorize  func(WorkspaceEvent, domain.Principal) (WorkspaceEvent, bool)
	ch         chan WorkspaceEvent
	overflowCh chan struct{}
	overflow   atomic.Bool
	closed     bool
}

func (s *EventSubscription) Events() <-chan WorkspaceEvent { return s.ch }
func (s *EventSubscription) Overflow() <-chan struct{}     { return s.overflowCh }
func (s *EventSubscription) Overflowed() bool              { return s.overflow.Load() }
func (s *EventSubscription) Close() {
	if s.eb != nil {
		s.eb.unsubscribe(s.subSeq)
	}
}

type eventBus struct {
	bootID       string
	mu           sync.Mutex
	seq          uint64
	stateVersion uint64
	ring         []WorkspaceEvent
	ringHead     int
	subs         map[uint64]*EventSubscription
	nextSub      uint64
	wakes        map[uint64]chan struct{}
	nextWake     uint64
	closed       bool
}

func newEventBus() *eventBus {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return &eventBus{
		bootID: hex.EncodeToString(raw[:]),
		ring:   make([]WorkspaceEvent, 0, 64),
		subs:   map[uint64]*EventSubscription{},
		wakes:  map[uint64]chan struct{}{},
	}
}

func (eb *eventBus) closeSubLocked(sub *EventSubscription, overflow bool) {
	if sub.closed {
		return
	}
	sub.closed = true
	if overflow {
		sub.overflow.Store(true)
	}
	delete(eb.subs, sub.subSeq)
	close(sub.ch)
	close(sub.overflowCh)
}

func (eb *eventBus) Close() {
	eb.mu.Lock()
	defer eb.mu.Unlock()
	if eb.closed {
		return
	}
	eb.closed = true
	for _, sub := range eb.subs {
		eb.closeSubLocked(sub, false)
	}
	for id, wake := range eb.wakes {
		delete(eb.wakes, id)
		close(wake)
	}
}

func parseEventCursor(raw, expectedBoot string, headSeq, oldestSeq uint64, hasRing bool) (afterSeq uint64, reset bool, reason string) {
	if raw == "" {
		return headSeq, false, ""
	}
	boot, seqPart, ok := strings.Cut(raw, ":")
	if !ok || seqPart == "" || len(boot) < 8 || len(boot) > 64 {
		return headSeq, true, "invalid_cursor"
	}
	for _, ch := range boot {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return headSeq, true, "invalid_cursor"
		}
	}
	parsed, err := strconv.ParseUint(seqPart, 10, 64)
	if err != nil {
		return headSeq, true, "invalid_cursor"
	}
	if !strings.EqualFold(boot, expectedBoot) {
		return headSeq, true, "boot_mismatch"
	}
	if parsed > headSeq {
		return headSeq, true, "future_cursor"
	}
	if parsed == headSeq {
		return headSeq, false, ""
	}
	if !hasRing || parsed+1 < oldestSeq {
		return headSeq, true, "cursor_expired"
	}
	return parsed, false, ""
}

func isAllowedEventKey(key string) bool {
	switch key {
	case "version", "kind", "command", "action",
		"sessionId", "profileId", "status", "control", "generation", "cleanupPending",
		"runId", "taskId", "epoch",
		"operationId", "type", "detail",
		"bulkId", "succeeded", "failed", "skipped", "pending", "total",
		"attentionId", "proposalId", "revision", "reason":
		return true
	}
	return false
}

func sanitizeEventData(data map[string]any) map[string]any {
	if len(data) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		if !isAllowedEventKey(k) || v == nil {
			continue
		}
		switch val := v.(type) {
		case string:
			out[k] = domain.RedactText(domain.TruncateText(val, 240))
		case bool, int, int64, uint64, float64:
			out[k] = val
		}
	}
	return out
}

func redactEventForPrincipal(ev WorkspaceEvent, p domain.Principal) (WorkspaceEvent, bool) {
	if p.Kind == "" || p.ID == "" {
		return WorkspaceEvent{}, false
	}
	copied := ev
	copied.Data = maps.Clone(ev.Data)
	if p.Kind != "human" {
		if action, ok := copied.Data["action"].(string); ok && action == "session.dialog" {
			delete(copied.Data, "action")
		}
	}
	return copied, true
}

func (eb *eventBus) ringCountLocked() int {
	return len(eb.ring)
}

func (eb *eventBus) ringAtLocked(i int) WorkspaceEvent {
	if len(eb.ring) < eventRingCapacity {
		return eb.ring[i]
	}
	return eb.ring[(eb.ringHead+i)%eventRingCapacity]
}

func (eb *eventBus) Subscribe(lastEventID string, p domain.Principal, authorize func(WorkspaceEvent, domain.Principal) (WorkspaceEvent, bool)) *EventSubscription {
	eb.mu.Lock()
	defer eb.mu.Unlock()

	headID := eb.bootID + ":0"
	if eb.seq > 0 {
		headID = eb.bootID + ":" + strconv.FormatUint(eb.seq, 10)
	}
	var oldestSeq uint64
	hasRing := eb.ringCountLocked() > 0
	if hasRing {
		oldestSeq = eb.ringAtLocked(0).Seq
	}
	afterSeq, needReset, reason := parseEventCursor(lastEventID, eb.bootID, eb.seq, oldestSeq, hasRing)

	startID := headID
	var replay []WorkspaceEvent
	if !needReset && lastEventID != "" && afterSeq < eb.seq {
		startID = eb.bootID + ":" + strconv.FormatUint(afterSeq, 10)
		for i := 0; i < eb.ringCountLocked(); i++ {
			ev := eb.ringAtLocked(i)
			if ev.Seq <= afterSeq {
				continue
			}
			filtered, ok := redactEventForPrincipal(ev, p)
			if ok && authorize != nil {
				filtered, ok = authorize(filtered, p)
			}
			if ok {
				replay = append(replay, filtered)
			}
		}
	}

	eb.nextSub++
	subSeq := eb.nextSub
	sub := &EventSubscription{
		ID:            headID,
		HeadID:        headID,
		StartID:       startID,
		NeedReset:     needReset,
		ResetReason:   reason,
		InitialReplay: replay,
		eb:            eb,
		subSeq:        subSeq,
		principal:     p,
		authorize:     authorize,
		ch:            make(chan WorkspaceEvent, subscriberQueueSize),
		overflowCh:    make(chan struct{}),
	}
	if !eb.closed {
		eb.subs[subSeq] = sub
	} else {
		sub.closed = true
		close(sub.ch)
		close(sub.overflowCh)
	}
	return sub
}

func (eb *eventBus) unsubscribe(subSeq uint64) {
	eb.mu.Lock()
	if sub, ok := eb.subs[subSeq]; ok {
		eb.closeSubLocked(sub, false)
	}
	eb.mu.Unlock()
}

func (eb *eventBus) SubscribeWake() (<-chan struct{}, func()) {
	eb.mu.Lock()
	defer eb.mu.Unlock()
	ch := make(chan struct{}, 1)
	if eb.closed {
		close(ch)
		return ch, func() {}
	}
	eb.nextWake++
	id := eb.nextWake
	eb.wakes[id] = ch
	return ch, func() {
		eb.mu.Lock()
		if w, ok := eb.wakes[id]; ok {
			delete(eb.wakes, id)
			close(w)
		}
		eb.mu.Unlock()
	}
}

func (eb *eventBus) Publish(kind string, data map[string]any) {
	if eb == nil {
		return
	}
	clean := sanitizeEventData(data)

	eb.mu.Lock()
	defer eb.mu.Unlock()
	if eb.closed {
		return
	}
	eb.seq++
	if kind == "state" || kind == "session" || kind == "run" || kind == "operation" || kind == "attention" || kind == "bulk" {
		eb.stateVersion++
	}
	if _, hasVer := clean["version"]; !hasVer && kind == "state" {
		clean["version"] = eb.stateVersion
	}
	ev := WorkspaceEvent{
		ID:   eb.bootID + ":" + strconv.FormatUint(eb.seq, 10),
		Seq:  eb.seq,
		Type: kind,
		Data: clean,
	}
	if len(eb.ring) >= eventRingCapacity {
		eb.ring[eb.ringHead] = ev
		eb.ringHead = (eb.ringHead + 1) % eventRingCapacity
	} else {
		eb.ring = append(eb.ring, ev)
	}

	if slices.Contains([]string{"attention", "session", "run", "operation", "state"}, kind) {
		for _, wake := range eb.wakes {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}

	for _, sub := range eb.subs {
		if sub.closed || sub.overflow.Load() {
			continue
		}
		filtered, ok := redactEventForPrincipal(ev, sub.principal)
		if ok && sub.authorize != nil {
			filtered, ok = sub.authorize(filtered, sub.principal)
		}
		if !ok {
			continue
		}
		select {
		case sub.ch <- filtered:
		default:
			eb.closeSubLocked(sub, true)
		}
	}
}

func (w *Workspace) SubscribeEvents(lastEventID string, p domain.Principal, authorize func(WorkspaceEvent, domain.Principal) (WorkspaceEvent, bool)) *EventSubscription {
	return w.events.Subscribe(lastEventID, p, authorize)
}

func (w *Workspace) SubscribeAttentionWake() (<-chan struct{}, func()) {
	return w.events.SubscribeWake()
}

func (w *Workspace) publishSession(s domain.Session) {
	if w.events == nil {
		return
	}
	w.events.Publish("session", map[string]any{
		"sessionId":      s.ID,
		"profileId":      s.ProfileID,
		"status":         s.Status,
		"control":        s.Control,
		"generation":     s.Generation,
		"cleanupPending": s.CleanupPending,
	})
	if s.Control == "attention" || s.Dialog != nil {
		w.events.Publish("attention", map[string]any{
			"action":    "changed",
			"sessionId": s.ID,
		})
	}
}

func (w *Workspace) publishRun(r domain.Run) {
	if w.events == nil {
		return
	}
	w.events.Publish("run", map[string]any{
		"runId":  r.ID,
		"taskId": r.TaskID,
		"status": string(r.Status),
		"epoch":  r.Epoch,
	})
	if r.Status == domain.RunWaitingHuman || r.Status == domain.RunUncertain {
		w.events.Publish("attention", map[string]any{
			"action": "changed",
			"runId":  r.ID,
		})
	}
}

func (w *Workspace) publishOperation(op domain.Operation) {
	if w.events == nil {
		return
	}
	data := map[string]any{
		"operationId": op.ID,
		"status":      op.Status,
		"type":        op.Type,
	}
	if op.SessionID != nil {
		data["sessionId"] = *op.SessionID
	}
	w.events.Publish("operation", data)
	if op.Status == "uncertain" {
		w.events.Publish("attention", map[string]any{
			"action":      "changed",
			"operationId": op.ID,
		})
	}
}

func (w *Workspace) publishBulk(op domain.BulkOperation) {
	if w.events == nil {
		return
	}
	w.events.Publish("bulk", map[string]any{
		"bulkId":    op.ID,
		"action":    string(op.Action),
		"status":    op.Status,
		"succeeded": op.Counts.Succeeded,
		"failed":    op.Counts.Failed,
		"skipped":   op.Counts.Skipped,
		"pending":   op.Counts.Pending,
		"total":     op.Counts.Total,
	})
}

func (w *Workspace) publishCommandCommitted(c domain.Command, data domain.CommandData) {
	if w.events == nil {
		return
	}
	// Live rows require control, but leave no record to refresh. Invalidate
	// subscribers only when a separate event actually changes the workspace.
	if c.Type == "session.rows" || c.Type == "session.overrides" || c.Type == "profile.cleanupPlan" || domain.IsOfflineCapture(c.Type) || domain.IsAccountLookup(c.Type) {
		return
	}
	if domain.CommandAuthorityFor(c) == domain.AuthorityRead {
		return
	}
	w.events.Publish("state", map[string]any{"command": c.Type})
	switch c.Type {
	case "proposal.create", "proposal.approve", "proposal.reject", "proposal.verify":
		att := map[string]any{"action": "changed"}
		if data.Proposal != nil {
			att["proposalId"] = data.Proposal.ID
		}
		w.events.Publish("attention", att)
	case "outcome.reconcile":
		w.events.Publish("attention", map[string]any{"action": "changed"})
	}
}
