package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

const (
	maxSSEStreamsPerCredential = 8
	defaultSSEHeartbeat        = 15 * time.Second
	sseWriteTimeout            = 5 * time.Second
)

type eventStreamSubscriber interface {
	SubscribeEvents(lastEventID string, p domain.Principal, authorize func(workspace.WorkspaceEvent, domain.Principal) (workspace.WorkspaceEvent, bool)) *workspace.EventSubscription
}

func (s *Server) closeSSEConnections() {
	if s.sseDone == nil {
		return
	}
	s.sseCloseOnce.Do(func() {
		close(s.sseDone)
	})
}

func (s *Server) acquireStreamSlot(credKey string) bool {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	if s.sseStreams == nil {
		s.sseStreams = map[string]int{}
	}
	if s.sseStreams[credKey] >= maxSSEStreamsPerCredential {
		return false
	}
	s.sseStreams[credKey]++
	return true
}

func (s *Server) releaseStreamSlot(credKey string) {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	if s.sseStreams == nil {
		return
	}
	if n := s.sseStreams[credKey]; n <= 1 {
		delete(s.sseStreams, credKey)
	} else {
		s.sseStreams[credKey] = n - 1
	}
}

func (s *Server) sseClosed() bool {
	if s.sseDone == nil {
		return false
	}
	select {
	case <-s.sseDone:
		return true
	default:
		return false
	}
}

func writeSSEFrame(w http.ResponseWriter, rc *http.ResponseController, eventName, id, payload string) error {
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	}
	var b strings.Builder
	if id != "" {
		b.WriteString("id: ")
		b.WriteString(id)
		b.WriteByte('\n')
	}
	if eventName != "" {
		b.WriteString("event: ")
		b.WriteString(eventName)
		b.WriteByte('\n')
	}
	for _, line := range strings.Split(payload, "\n") {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	if _, err := w.Write([]byte(b.String())); err != nil {
		return err
	}
	if rc != nil {
		if err := rc.Flush(); err != nil {
			return err
		}
	} else if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

func writeSSEComment(w http.ResponseWriter, rc *http.ResponseController, comment string) error {
	if rc != nil {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	}
	if _, err := w.Write([]byte(": " + comment + "\n\n")); err != nil {
		return err
	}
	if rc != nil {
		return rc.Flush()
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

func (s *Server) eventsRoute(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	if !requireScope(w, r, "read") {
		return
	}
	q := r.URL.Query()
	if q.Has("token") || q.Has("access_token") {
		writeError(w, 400, "INVALID_COMMAND", "Supply bearer credentials in the Authorization header, never in URL query parameters.", "token")
		return
	}
	source, ok := s.workspace.(eventStreamSubscriber)
	if !ok {
		writeError(w, 501, "not_implemented", "Workspace event streaming is unavailable.", "")
		return
	}
	credKey := "ui"
	accessID := ""
	if access, hasAccess := r.Context().Value(tokenContextKey{}).(tokenAccess); hasAccess {
		credKey = "tok:" + access.id
		accessID = access.id
	}
	if !s.acquireStreamSlot(credKey) {
		writeError(w, 429, "stream_limit_reached", "Too many concurrent event streams for this credential.", "")
		return
	}
	defer s.releaseStreamSlot(credKey)

	if s.sseClosed() {
		writeError(w, 503, "workspace_closed", "The service is shutting down.", "")
		return
	}

	authorizeEvent := func(ev workspace.WorkspaceEvent, p domain.Principal) (workspace.WorkspaceEvent, bool) {
		if r.Context().Err() != nil || s.sseClosed() {
			return workspace.WorkspaceEvent{}, false
		}
		if accessID != "" && !s.tokens.IsActive(accessID) {
			return workspace.WorkspaceEvent{}, false
		}
		return ev, true
	}

	sub := source.SubscribeEvents(r.Header.Get("Last-Event-ID"), principal, authorizeEvent)
	defer sub.Close()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	readyID := sub.StartID
	if readyID == "" {
		readyID = sub.HeadID
	}
	if sub.NeedReset {
		readyID = sub.HeadID
		rawReset, _ := json.Marshal(map[string]any{"reason": sub.ResetReason})
		if err := writeSSEFrame(w, rc, "reset", sub.HeadID, string(rawReset)); err != nil {
			return
		}
	}
	if err := writeSSEFrame(w, rc, "ready", readyID, `{"ok":true}`); err != nil {
		return
	}

	for _, ev := range sub.InitialReplay {
		if _, allowed := authorizeEvent(ev, principal); !allowed {
			return
		}
		payload, err := json.Marshal(ev.Data)
		if err != nil {
			continue
		}
		if err := writeSSEFrame(w, rc, ev.Type, ev.ID, string(payload)); err != nil {
			return
		}
	}

	interval := s.sseHeartbeat
	if interval <= 0 {
		interval = defaultSSEHeartbeat
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			return
		case <-sub.Overflow():
			_ = writeSSEFrame(w, rc, "reset", "", `{"reason":"overflow"}`)
			return
		case ev, open := <-sub.Events():
			if !open {
				if sub.Overflowed() {
					_ = writeSSEFrame(w, rc, "reset", "", `{"reason":"overflow"}`)
				}
				return
			}
			if _, allowed := authorizeEvent(ev, principal); !allowed {
				return
			}
			payload, err := json.Marshal(ev.Data)
			if err != nil {
				continue
			}
			if err := writeSSEFrame(w, rc, ev.Type, ev.ID, string(payload)); err != nil {
				return
			}
		case <-ticker.C:
			if accessID != "" && !s.tokens.IsActive(accessID) {
				return
			}
			if err := writeSSEComment(w, rc, "heartbeat"); err != nil {
				return
			}
			if err := writeSSEFrame(w, rc, "ping", "", `{}`); err != nil {
				return
			}
		}
	}
}
