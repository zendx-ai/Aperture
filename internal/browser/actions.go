package browser

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

var uuidPattern = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (p *pageState) target(ctx context.Context, a domain.BrowserAction) (*rod.Element, bool, error) {
	el, revision := p.lookup(a.Ref)
	if a.Revision != nil && *a.Revision != revision {
		return nil, false, failure("STALE_OBSERVATION", "This action targets an older page document. Observe the page again.")
	}
	if a.Ref != "" && el == nil {
		return nil, false, failure("STALE_OBSERVATION", "The reference has expired or belongs to another page. Observe again.")
	}
	owned := false
	if el == nil && a.Selector != "" {
		findCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		for {
			matches, err := p.page.Context(findCtx).Elements(a.Selector)
			if err != nil {
				if cancelled := checkContext(ctx); cancelled != nil {
					return nil, false, cancelled
				}
				return nil, false, failure("TARGET_NOT_FOUND", "The selector did not match a page element.")
			}
			if len(matches) > 1 {
				for _, match := range matches {
					_ = match.Release()
				}
				return nil, false, failure("TARGET_AMBIGUOUS", "The selector matched more than one element. Use a unique selector or a current element reference.")
			}
			if len(matches) == 1 {
				el = matches[0].Context(ctx)
				owned = true
				break
			}
			select {
			case <-findCtx.Done():
				if cancelled := checkContext(ctx); cancelled != nil {
					return nil, false, cancelled
				}
				return nil, false, failure("TARGET_NOT_FOUND", "The selector did not match a page element.")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	if el == nil {
		return nil, false, failure("TARGET_NOT_FOUND", "Provide a current element reference or matching selector.")
	}
	connected, e := el.Context(ctx).Evaluate(rod.Eval(`function() { return this.isConnected }`))
	if cancelled := checkContext(ctx); cancelled != nil {
		if owned {
			_ = el.Release()
		}
		return nil, false, cancelled
	}
	if e != nil || !connected.Value.Bool() {
		if owned {
			_ = el.Release()
		}
		return nil, false, failure("STALE_OBSERVATION", "The target was replaced. Observe the page again.")
	}
	return el, owned, nil
}
func (r *Runtime) Act(ctx context.Context, id string, a domain.BrowserAction, policies ...domain.InputPolicy) (err error) {
	dispatch := &dispatchState{}
	ctx = context.WithValue(ctx, dispatchContextKey{}, dispatch)
	defer func() {
		if err != nil {
			err = &dispatchError{error: err, dispatched: dispatch.attempted}
		}
	}()
	s, e := r.get(id)
	if e != nil {
		return e
	}
	if e = s.verifyScope(ctx); e != nil {
		return e
	}
	defer func() {
		if err == nil {
			err = s.verifyScope(ctx)
		}
	}()
	if e = checkContext(ctx); e != nil {
		return e
	}
	s.mu.Lock()
	s.metrics.Actions++
	s.mu.Unlock()
	defer func() {
		if ctx.Err() != nil {
			if p, err := s.current(""); err == nil {
				_ = (proto.PageStopLoading{}).Call(p.page)
			}
		}
	}()
	if a.Type == "newPage" {
		markDispatch(ctx)
		state, err := s.openPage(ctx)
		if err != nil {
			return wrapAction(err, s.input.Proxy)
		}
		s.mu.Lock()
		s.active = state.id
		s.mu.Unlock()
		if a.URL != "" {
			return r.navigate(ctx, s, state, a.URL)
		}
		return nil
	}
	if a.Type == "switchPage" || a.Type == "closePage" {
		state, err := s.current(a.PageID)
		if err != nil {
			return err
		}
		if a.Type == "closePage" {
			markDispatch(ctx)
			if err = state.page.Context(ctx).Close(); err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			s.mu.Lock()
			s.dropPageLocked(state.id)
			s.mu.Unlock()
		} else {
			s.mu.Lock()
			s.active = state.id
			s.mu.Unlock()
			if s.input.Display != domain.DisplayBackground {
				_, err = state.page.Context(ctx).Activate()
				if err != nil {
					return wrapAction(err, s.input.Proxy)
				}
			}
			s.correctGeometry(ctx, state.page)
		}
		return nil
	}
	p, e := s.current("")
	if e != nil {
		return e
	}
	page := p.page.Context(ctx)
	switch a.Type {
	case "navigate":
		return r.navigate(ctx, s, p, a.URL)
	case "back":
		markDispatch(ctx)
		e = page.NavigateBack()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "forward":
		markDispatch(ctx)
		e = page.NavigateForward()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "reload":
		markDispatch(ctx)
		e = page.Reload()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "upload":
		el, owned, err := p.target(ctx, a)
		if err != nil {
			return err
		}
		if owned {
			defer el.Release()
		}
		e = uploadElement(ctx, s, el, a.FileID)
	case "click", "fill", "type", "press", "scroll", "pointer":
		policy := domain.InputPolicy{Default: s.input.Profile.Interaction}
		if len(policies) > 0 {
			policy = policies[0]
		}
		mode := policy.Resolve("").Mode
		if len(policy.Rules) > 0 && policy.Mode != "instant" && policy.Mode != "natural" {
			info, err := page.Info()
			if err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			mode = policy.Resolve(info.URL).Mode
		}
		var el *rod.Element
		if a.Type == "click" || a.Type == "fill" || a.Type == "type" {
			var owned bool
			el, owned, e = p.target(ctx, a)
			if e != nil {
				return e
			}
			if owned {
				defer el.Release()
			}
		}
		if mode == "natural" {
			e = naturalAction(ctx, s, p, el, a)
		} else {
			e = instantAction(ctx, s, p, el, a)
		}
	default:
		return failure("BROWSER_ACTION_FAILED", "Unsupported browser action.")
	}
	if e != nil {
		return wrapAction(e, s.input.Proxy)
	}
	return checkContext(ctx)
}
func (r *Runtime) navigate(ctx context.Context, s *running, p *pageState, raw string) error {
	u, e := navigationURL(raw)
	if e != nil {
		return e
	}
	if e = s.allowsURL(u); e != nil {
		return e
	}
	u = s.browserURL(u)
	page := p.page.Context(ctx)
	markDispatch(ctx)
	if e = page.Navigate(u); e == nil {
		e = waitDocument(ctx, page)
	}
	return wrapAction(e, s.input.Proxy)
}
func waitDocument(ctx context.Context, p *rod.Page) error {
	if e := checkContext(ctx); e != nil {
		return e
	}
	return p.Timeout(15 * time.Second).Wait(rod.Eval(`() => document.readyState !== 'loading'`))
}

func fillElement(ctx context.Context, p *pageState, el *rod.Element, text string) error {
	if err := ensureActionWritable(ctx, el); err != nil {
		return err
	}
	if handled, err := fillControl(ctx, el, text); handled {
		return err
	}
	if e := focusActionElement(ctx, el); e != nil {
		return e
	}
	if e := el.Context(ctx).WaitEnabled(); e != nil {
		return e
	}
	if e := el.Context(ctx).WaitWritable(); e != nil {
		return e
	}
	if e := ensureActionWritable(ctx, el); e != nil {
		return e
	}
	selected, e := el.Context(ctx).Evaluate(rod.Eval(`function() {
		if (typeof this.select === 'function') { this.select(); return true }
		if (!this.isContentEditable) return false;
		const selection = this.getRootNode().getSelection?.() || this.ownerDocument.getSelection();
		if (!selection) return false;
		const range = this.ownerDocument.createRange(); range.selectNodeContents(this);
		selection.removeAllRanges(); selection.addRange(range); return true
	}`))
	if e != nil {
		return e
	}
	if !selected.Value.Bool() {
		return failure("BROWSER_ACTION_FAILED", "The target cannot be filled as editable text.")
	}
	if focused, err := actionElementFocused(ctx, el); err != nil {
		return err
	} else if !focused {
		return failure("STALE_OBSERVATION", "Input focus changed while selecting text.")
	}
	page := el.Page().Context(ctx)
	if text == "" {
		return pressKey(ctx, p, "Backspace", false)
	}
	// CDP insertion produces native input events without a page-script event.
	markDispatch(ctx)
	return page.InsertText(text)
}

// Rod's Element.Focus waits for page requestAnimationFrame before scrolling.
// A hidden page or untrusted page script can stop that callback indefinitely.
// Use CDP's scroll command and a user-gesture focus without relying on page RAF.
func focusActionElement(ctx context.Context, el *rod.Element) error {
	target := el.Context(ctx)
	if err := scrollActionElement(ctx, target); err != nil {
		return err
	}
	if err := (proto.DOMFocus{ObjectID: target.Object.ObjectID}).Call(target); err != nil {
		return err
	}
	focused, err := actionElementFocused(ctx, target)
	if err != nil {
		return err
	}
	if !focused {
		return failure("STALE_OBSERVATION", "The requested element could not receive input focus.")
	}
	return nil
}

func actionElementFocused(ctx context.Context, el *rod.Element) (bool, error) {
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function() { const root=this.getRootNode(); const active=root.activeElement||document.activeElement; return active===this||this.contains(active) }`))
	if err != nil {
		return false, err
	}
	return result.Value.Bool(), nil
}

func ensureActionWritable(ctx context.Context, el *rod.Element) error {
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function() { return !this.disabled && !this.readOnly && this.getAttribute('aria-disabled') !== 'true' }`))
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return failure("BROWSER_ACTION_FAILED", "The target is disabled or read-only.")
	}
	return nil
}

func scrollActionElement(ctx context.Context, el *rod.Element) error {
	target := el.Context(ctx)
	return (proto.DOMScrollIntoViewIfNeeded{ObjectID: target.Object.ObjectID}).Call(target)
}

// Recheck the exact press coordinate after mouse movement. Hover can move a
// layout or expose an overlay after the earlier actionability check.
func hitTestActionPoint(ctx context.Context, el *rod.Element, x, y float64) error {
	page := el.Page().Context(ctx)
	scroll, err := page.Eval(`() => ({x: window.scrollX, y: window.scrollY})`)
	if err != nil {
		return err
	}
	hit, err := page.ElementFromPoint(int(x)+scroll.Value.Get("x").Int(), int(y)+scroll.Value.Get("y").Int())
	if err != nil {
		return err
	}
	defer hit.Release()
	inside, err := el.Context(ctx).ContainsElement(hit)
	if err != nil {
		return err
	}
	if !inside {
		return failure("BROWSER_ACTION_FAILED", "The click target was covered or moved before the pointer press.")
	}
	return nil
}
func structuredInput(kind string) bool {
	switch kind {
	case "date", "datetime-local", "month", "range", "time", "week", "color":
		return true
	}
	return false
}
func typeElement(ctx context.Context, p *pageState, el *rod.Element, text string) error {
	if e := ensureActionWritable(ctx, el); e != nil {
		return e
	}
	if e := focusActionElement(ctx, el); e != nil {
		return e
	}
	revision := p.rev()
	for _, character := range text {
		if e := checkContext(ctx); e != nil {
			return e
		}
		changed := revision != p.rev()
		if changed {
			return failure("STALE_OBSERVATION", "The document changed while typing.")
		}
		focused, e := actionElementFocused(ctx, el)
		if cancelled := checkContext(ctx); cancelled != nil {
			return cancelled
		}
		if e != nil || !focused {
			return failure("STALE_OBSERVATION", "Input focus changed while typing.")
		}
		markDispatch(ctx)
		if e = el.Page().Context(ctx).InsertText(string(character)); e != nil {
			return e
		}
	}
	return nil
}
func resolveKeys(spec string, mac bool) ([]input.Key, error) {
	parts := parseKeySpec(spec)
	keys := make([]input.Key, 0, len(parts))
	for _, part := range parts {
		if part == "ControlOrMeta" {
			if mac {
				part = "Meta"
			} else {
				part = "Control"
			}
		}
		key, ok := keyName(part)
		if !ok {
			return nil, failure("BROWSER_ACTION_FAILED", "Unsupported key: "+part)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func pressKey(ctx context.Context, p *pageState, spec string, mac bool) error {
	keys, err := resolveKeys(spec, mac)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return failure("BROWSER_ACTION_FAILED", "A key is required.")
	}
	in := &inputSession{p: p, revision: p.rev()}
	defer in.release()
	for _, key := range keys {
		if err := in.keyDown(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
func modifiers(keys []input.Key) int {
	value := 0
	for _, key := range keys {
		value |= key.Modifier()
	}
	return value
}
func dispatchKey(ctx context.Context, p *rod.Page, key input.Key, down bool, modifier int) error {
	kind := proto.InputDispatchKeyEventTypeKeyUp
	if down {
		kind = proto.InputDispatchKeyEventTypeKeyDown
	}
	markDispatch(ctx)
	return key.Encode(kind, modifier).Call(p.Context(ctx))
}
func keyName(value string) (input.Key, bool) {
	if len(value) == 1 {
		key := input.Key(value[0])
		if key >= 32 && key < 127 {
			return key, true
		}
	}
	keys := map[string]input.Key{"Enter": input.Enter, "Tab": input.Tab, "Escape": input.Escape, "Backspace": input.Backspace, "Delete": input.Delete, "Space": input.Space, "Control": input.ControlLeft, "Meta": input.MetaLeft, "Shift": input.ShiftLeft, "Alt": input.AltLeft, "ArrowUp": input.ArrowUp, "ArrowDown": input.ArrowDown, "ArrowLeft": input.ArrowLeft, "ArrowRight": input.ArrowRight, "Home": input.Home, "End": input.End, "PageUp": input.PageUp, "PageDown": input.PageDown, "KeyA": input.KeyA}
	key, ok := keys[value]
	return key, ok
}
func parseKeySpec(spec string) []string {
	keys := []string{}
	current := ""
	for _, ch := range spec {
		if ch == '+' && current != "" {
			keys = append(keys, current)
			current = ""
		} else {
			current += string(ch)
		}
	}
	keys = append(keys, current)
	return keys
}

func workerUploadPath(root, sessionID, display string) (string, error) {
	sessionRoot := sessionUploadDirectory(root, sessionID)
	relative, err := filepath.Rel(sessionRoot, display)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", failure("INVALID_FILE", "The staged upload is outside this browser session.")
	}
	return "/uploads/" + filepath.ToSlash(relative), nil
}

func uploadElement(ctx context.Context, s *running, el *rod.Element, id string) error {
	if !uuidPattern.MatchString(id) {
		return failure("INVALID_FILE", "Choose a file uploaded to this workspace.")
	}
	root, e := filepath.EvalSymlinks(s.input.UploadDir)
	if e != nil {
		return failure("INVALID_FILE", "The upload directory is unavailable.")
	}
	file, e := filepath.EvalSymlinks(filepath.Join(root, id))
	if e != nil || !strings.HasPrefix(file, root+string(filepath.Separator)) {
		return failure("INVALID_FILE", "The uploaded file is unavailable.")
	}
	st, e := os.Stat(file)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 20<<20 {
		return failure("INVALID_FILE", "Uploads must be regular files up to 20 MiB.")
	}
	var meta struct {
		Name     string `json:"name"`
		MIMEType string `json:"mimeType"`
	}
	if b, e := os.ReadFile(file + ".json"); e == nil {
		_ = json.Unmarshal(b, &meta)
	}
	name := filepath.Base(strings.ReplaceAll(meta.Name, "\\", "/"))
	if name == "." || name == "/" || name == "" {
		name = "upload"
	}
	sessionStage := sessionUploadDirectory(root, s.input.SessionID)
	if e = os.MkdirAll(sessionStage, 0700); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(sessionStage, "file-")
	if e != nil {
		return e
	}
	retained := false
	defer func() {
		if !retained {
			_ = os.RemoveAll(stage)
		}
	}()
	display := filepath.Join(stage, name)
	src, e := os.Open(file)
	if e != nil {
		return e
	}
	defer src.Close()
	dst, e := os.OpenFile(display, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(dst, src)
	ce := dst.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	remote := display
	if s.worker() {
		remote, e = workerUploadPath(root, s.input.SessionID, display)
		if e != nil {
			return e
		}
	}
	markDispatch(ctx)
	if e = el.Context(ctx).SetFiles([]string{remote}); e != nil {
		return e
	}
	// Chromium reads the selected file lazily during read-back/submission.
	// Keep this session-owned copy until confirmed browser termination.
	retained = true
	return nil
}

func instantAction(ctx context.Context, s *running, p *pageState, el *rod.Element, a domain.BrowserAction) error {
	in := &inputSession{p: p, revision: p.rev()}
	defer in.release()
	switch a.Type {
	case "click":
		return in.clickElement(ctx, el)
	case "fill":
		return fillElement(ctx, p, el, a.Text)
	case "type":
		return typeElement(ctx, p, el, a.Text)
	case "press":
		return pressKey(ctx, p, a.Key, s.macShortcuts())
	case "scroll":
		x := 0.0
		if a.X != nil {
			x = *a.X
		}
		if a.Y == nil {
			return nil
		}
		cursor := p.pointer()
		markDispatch(ctx)
		return (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseWheel, X: cursor.x, Y: cursor.y, DeltaX: x, DeltaY: *a.Y, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx))
	case "pointer":
		if a.X == nil || a.Y == nil {
			return failure("TARGET_NOT_FOUND", "Pointer coordinates are required.")
		}
		if err := p.movePointerInstant(ctx, *a.X, *a.Y); err != nil {
			return err
		}
		button := proto.InputMouseButtonLeft
		if a.Button == "right" {
			button = proto.InputMouseButtonRight
		}
		markDispatch(ctx)
		return in.click(ctx, *a.X, *a.Y, button, 0)
	}
	return failure("BROWSER_ACTION_FAILED", "Unsupported browser action.")
}

func fillControl(ctx context.Context, el *rod.Element, text string) (bool, error) {
	var meta struct{ Tag, Type string }
	if value, err := el.Context(ctx).Evaluate(rod.Eval(`function() { return {tag:this.tagName,type:this.type||''} }`)); err == nil {
		_ = value.Value.Unmarshal(&meta)
	}
	if meta.Tag == "INPUT" && meta.Type == "file" {
		return true, failure("INVALID_FILE", "Use the upload action for file controls.")
	}
	if meta.Tag == "SELECT" {
		if err := focusActionElement(ctx, el); err != nil {
			return true, err
		}
		selector := "option[value=" + strconv.Quote(text) + "]"
		markDispatch(ctx)
		result, err := el.Context(ctx).Evaluate(rod.Eval(`function(selector) {
			const option=Array.from(this.options).find(el=>el.matches(selector));
			if(option)option.selected=true;
			this.dispatchEvent(new Event('input',{bubbles:true}));
			this.dispatchEvent(new Event('change',{bubbles:true}));
			return !!option;
		}`, selector).ByUser())
		if err != nil {
			return true, err
		}
		if !result.Value.Bool() {
			return true, &rod.ElementNotFoundError{}
		}
		return true, nil
	}
	if meta.Tag != "INPUT" || !structuredInput(meta.Type) {
		return false, nil
	}
	if err := focusActionElement(ctx, el); err != nil {
		return true, err
	}
	markDispatch(ctx)
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function(value) { if(this.disabled||this.readOnly||this.getAttribute('aria-disabled')==='true')return false; this.value=value; if(this.value!==value)return false; this.dispatchEvent(new Event('input',{bubbles:true})); this.dispatchEvent(new Event('change',{bubbles:true})); return true }`, text))
	if err != nil {
		return true, err
	}
	if !result.Value.Bool() {
		return true, failure("BROWSER_ACTION_FAILED", "The structured input rejected this value.")
	}
	return true, nil
}
