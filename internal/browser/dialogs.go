package browser

import (
	"aperture/internal/domain"
	"context"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type pendingDialog struct {
	at        string
	dialog    domain.Dialog
	session   proto.TargetSessionID
	target    proto.TargetTargetID
	epoch     uint64
	attention bool
}

func (s *running) checkDialog() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.dialogs {
		at, err := time.Parse(time.RFC3339Nano, d.at)
		if d.attention || err != nil || time.Since(at) >= 2*time.Second {
			return failure("dialog_open", "Answer the open dialog in Aperture before issuing input.")
		}
	}
	return nil
}

func (s *running) hasAttentionDialog() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.firstDialogLocked("", true) != nil
}

func (s *running) targetDialog(session proto.TargetSessionID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.dialogs {
		if d.session == session {
			return true
		}
	}
	return false
}

func (s *running) waitStartupDocument(ctx context.Context, p *pageState) error {
	if s.hasAttentionDialog() {
		return nil
	}
	loading, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.page.Context(loading).WaitLoad() }()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if ctx.Err() == nil && s.hasAttentionDialog() {
				return nil
			}
			return err
		case <-ticker.C:
			if s.hasAttentionDialog() {
				cancel()
				<-done
				return nil
			}
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err()
		}
	}
}

// interruptOnDialog cancels the returned context once an attention dialog
// blocks pageID (any page when empty), matching dialogObservation.
func (s *running) interruptOnDialog(ctx context.Context, pageID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for {
			s.mu.Lock()
			if s.dialogSignal == nil {
				s.dialogSignal = make(chan struct{})
			}
			opened := s.dialogSignal
			blocked := s.firstDialogLocked(pageID, true) != nil
			s.mu.Unlock()
			if blocked {
				cancel()
				return
			}
			select {
			case <-opened:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ctx, cancel
}

func (s *running) signalAttentionDialogLocked() {
	if s.dialogSignal != nil {
		close(s.dialogSignal)
		s.dialogSignal = nil
	}
}

func (s *running) firstDialogLocked(pageID string, attentionOnly bool) *pendingDialog {
	for _, id := range s.dialogOrder {
		if d := s.dialogs[id]; d != nil && (pageID == "" || d.dialog.PageID == pageID) && (!attentionOnly || d.attention) {
			return d
		}
	}
	return nil
}

func (s *running) dialogOpened(ctx context.Context, session proto.TargetSessionID, e *proto.PageJavascriptDialogOpening) {
	controller := s.controllerKind()
	if controller != "agent" && s.input.Display != domain.DisplayHeadless && s.virtual == nil {
		return
	}
	s.dialogMu.Lock()
	defer s.dialogMu.Unlock()
	s.mu.Lock()
	t := s.targetSessions[session]
	if t == nil || !t.included {
		s.mu.Unlock()
		return
	}
	pageID := ""
	owner := t
	for owner != nil {
		for _, p := range s.pages {
			if p.page.TargetID == owner.info.TargetID {
				pageID = p.id
				break
			}
		}
		if pageID != "" {
			break
		}
		owner = s.targetSessions[owner.parent]
	}
	if pageID == "" {
		s.mu.Unlock()
		return
	}
	d := domain.Dialog{ID: uuid.NewString(), PageID: pageID, DocumentID: string(session) + ":" + strconv.FormatUint(t.documentEpoch, 10), Type: string(e.Type), Message: s.dialogText(e.Message), DefaultPrompt: s.dialogText(e.DefaultPrompt)}
	pending := &pendingDialog{at: now(), dialog: d, session: session, target: t.info.TargetID, epoch: t.documentEpoch, attention: controller != "agent" || s.dialogPolicy == domain.DialogAttention}
	if s.dialogs == nil {
		s.dialogs = map[string]*pendingDialog{}
	}
	s.dialogs[d.ID] = pending
	s.dialogOrder = append(s.dialogOrder, d.ID)
	if pending.attention {
		s.signalAttentionDialogLocked()
	}
	first := s.firstDialogLocked("", true) == pending
	s.mu.Unlock()
	if pending.attention {
		if first && s.input.OnDialog != nil {
			if err := s.input.OnDialog(d); err != nil {
				s.dialogCallbackFailed()
			}
		}
		return
	}
	go s.answerAutoDialog(ctx, pending, e.URL)
}

func (s *running) answerAutoDialog(ctx context.Context, pending *pendingDialog, rawURL string) {
	s.dialogMu.Lock()
	defer s.dialogMu.Unlock()
	s.mu.Lock()
	live := s.dialogs[pending.dialog.ID] == pending
	s.mu.Unlock()
	if !live {
		return
	}
	accept := pending.dialog.Type == "alert" || pending.dialog.Type == "beforeunload"
	answering, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := (proto.PageHandleJavaScriptDialog{Accept: accept}).Call(targetSession{s, pending.session, answering}); err != nil {
		s.mu.Lock()
		if s.dialogs[pending.dialog.ID] == pending {
			pending.attention = true
			s.signalAttentionDialogLocked()
		}
		first := s.firstDialogLocked("", true) == pending
		s.mu.Unlock()
		if first && s.input.OnDialog != nil {
			if err := s.input.OnDialog(pending.dialog); err != nil {
				s.dialogCallbackFailed()
			}
		}
		return
	}
	action := "dismiss"
	if accept {
		action = "accept"
	}
	origin, _ := domain.CanonicalOrigin(rawURL)
	event := domain.DialogEvent{Type: pending.dialog.Type, Message: pending.dialog.Message, Origin: origin, Action: action, At: pending.at}
	s.mu.Lock()
	s.dialogHistory = append(s.dialogHistory, event)
	if len(s.dialogHistory) > 50 {
		s.dialogHistory = s.dialogHistory[len(s.dialogHistory)-50:]
	}
	s.mu.Unlock()
	if s.runtime != nil {
		s.runtime.mu.Lock()
		if s.runtime.dialogTotals == nil {
			s.runtime.dialogTotals = map[string]int{}
		}
		s.runtime.dialogTotals[s.input.SessionID]++
		s.runtime.mu.Unlock()
	}
	if s.input.OnDialogEvent != nil {
		if err := s.input.OnDialogEvent(event); err != nil {
			s.dialogCallbackFailed()
		}
	}
	s.removeDialogLocked(pending.dialog.ID)
}

func (r *Runtime) DialogHistory(_ context.Context, id string) ([]domain.DialogEvent, error) {
	s, err := r.get(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]domain.DialogEvent{}, s.dialogHistory...), nil
}

func (s *running) removeDialogLocked(id string) {
	s.mu.Lock()
	old := s.dialogs[id]
	if old == nil {
		s.mu.Unlock()
		return
	}
	delete(s.dialogs, id)
	order := s.dialogOrder[:0]
	for _, other := range s.dialogOrder {
		if other != id {
			order = append(order, other)
		}
	}
	s.dialogOrder = order
	var next *domain.Dialog
	if pending := s.firstDialogLocked("", true); pending != nil {
		copy := pending.dialog
		next = &copy
	}
	s.mu.Unlock()
	if old.attention && s.input.OnDialogClosed != nil {
		if err := s.input.OnDialogClosed(id, next); err != nil {
			s.dialogCallbackFailed()
		}
	}
}

func (s *running) dialogCallbackFailed() {
	log.Print("dialog state could not be saved; review session attention")
	if s.runtime != nil {
		s.runtime.dialogStateFailed(s.input.SessionID)
	}
	if s.input.OnDialogError != nil {
		if err := s.input.OnDialogError(); err != nil {
			log.Print("dialog attention could not be saved; retry after storage recovers")
		}
	}
}

func (s *running) closeDialogs(session proto.TargetSessionID, target proto.TargetTargetID) {
	s.dialogMu.Lock()
	defer s.dialogMu.Unlock()
	s.mu.Lock()
	ids := []string{}
	for id, d := range s.dialogs {
		if session != "" && d.session == session || target != "" && d.target == target {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.removeDialogLocked(id)
	}
}

func (s *running) dialogText(text string) string {
	if proxy := s.input.Proxy; proxy != nil {
		for _, secret := range []string{proxy.Username, proxy.Password} {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "[redacted]")
			}
		}
	}
	text = dialogURLs.ReplaceAllStringFunc(text, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return "[redacted URL]"
		}
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	})
	text = dialogSecrets.ReplaceAllString(text, "$1=[redacted]")
	return domain.TruncateText(domain.RedactText(text), 500)
}

var dialogURLs = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"']+`)
var dialogSecrets = regexp.MustCompile(`(?i)\b(password|token|secret|api[_-]?key|authorization|cookie)\s*[:=]\s*[^\s,;]+`)

func (r *Runtime) RespondDialog(ctx context.Context, id string, response domain.DialogResponse) error {
	s, err := r.get(id)
	if err != nil {
		return err
	}
	s.dialogMu.Lock()
	defer s.dialogMu.Unlock()
	s.mu.Lock()
	pending := s.dialogs[response.DialogID]
	valid := false
	if pending != nil {
		t := s.targetSessions[pending.session]
		valid = t != nil && t.included && t.info.TargetID == pending.target && t.documentEpoch == pending.epoch
	}
	s.mu.Unlock()
	if !valid {
		return failure("stale_dialog", "The dialog changed or closed. Read the current dialog before answering.")
	}
	if response.PromptText != nil && (pending.dialog.Type != "prompt" || len(*response.PromptText) > 16000) {
		return failure("invalid_action", "Prompt text requires a prompt dialog and at most 16000 bytes.")
	}
	text := ""
	if response.PromptText != nil {
		text = *response.PromptText
	}
	params := map[string]any{"accept": response.Accept}
	if response.PromptText != nil {
		params["promptText"] = text
	}
	if _, err = (targetSession{s, pending.session, ctx}).Call(ctx, string(pending.session), "Page.handleJavaScriptDialog", params); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no dialog is showing") {
			s.removeDialogLocked(response.DialogID)
			return failure("stale_dialog", "The dialog closed. Read the current session before answering again.")
		}
		return wrapAction(err, s.input.Proxy)
	}
	s.removeDialogLocked(response.DialogID)
	return nil
}

func (s *running) dialogObservation(pageID string) (domain.Observation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.firstDialogLocked(pageID, true)
	if pending == nil {
		return domain.Observation{}, false
	}
	d := pending.dialog
	return domain.Observation{SessionID: s.input.SessionID, PageID: d.PageID, CapturedAt: now(), Dialog: &d, Elements: []domain.ElementReference{}, CacheStatus: "dialog"}, true
}
