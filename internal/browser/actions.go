package browser

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
	p.mu.Lock()
	revision := p.revision
	var el *rod.Element
	if a.Ref != "" {
		el = p.refs[a.Ref]
	}
	p.mu.Unlock()
	if a.Revision != nil && *a.Revision != revision {
		return nil, false, failure("STALE_OBSERVATION", "This action targets an older page document. Observe the page again.")
	}
	if a.Ref != "" && el == nil {
		return nil, false, failure("STALE_OBSERVATION", "The reference has expired or belongs to another page. Observe again.")
	}
	owned := false
	if el == nil && a.Selector != "" {
		var e error
		el, e = p.page.Context(ctx).Timeout(2 * time.Second).Element(a.Selector)
		if e != nil {
			return nil, false, failure("TARGET_NOT_FOUND", "The selector did not match a page element.")
		}
		owned = true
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
func (r *Runtime) Act(ctx context.Context, id string, a domain.BrowserAction) error {
	s, e := r.get(id)
	if e != nil {
		return e
	}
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
		p, err := s.browser.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
		if err != nil {
			return wrapAction(err, s.input.Proxy)
		}
		state := s.addPage(p)
		if state.configErr != nil {
			_ = p.Close()
			return wrapAction(state.configErr, s.input.Proxy)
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
			if err = state.page.Context(ctx).Close(); err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			s.mu.Lock()
			delete(s.pages, state.id)
			if s.active == state.id {
				s.active = ""
				for id := range s.pages {
					s.active = id
					break
				}
			}
			s.mu.Unlock()
		} else {
			s.mu.Lock()
			s.active = state.id
			s.mu.Unlock()
			_, err = state.page.Context(ctx).Activate()
			if err != nil {
				return wrapAction(err, s.input.Proxy)
			}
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
		e = page.NavigateBack()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "forward":
		e = page.NavigateForward()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "reload":
		e = page.Reload()
		if e == nil {
			e = waitDocument(ctx, page)
		}
	case "click", "fill", "type", "upload":
		el, owned, err := p.target(ctx, a)
		if err != nil {
			return err
		}
		if owned {
			defer el.Release()
		}
		if s.input.Profile.Interaction == "natural" && a.Type != "upload" {
			e = naturalAction(ctx, s, p, el, a)
			break
		}
		switch a.Type {
		case "click":
			e = el.Context(ctx).Timeout(1500*time.Millisecond).Click(proto.InputMouseButtonLeft, 1)
		case "fill":
			e = fillElement(ctx, el, a.Text)
		case "type":
			e = typeElement(ctx, p, el, a.Text)
		case "upload":
			e = uploadElement(ctx, s, el, a.FileID)
		}
	case "press", "scroll", "pointer":
		if s.input.Profile.Interaction == "natural" {
			e = naturalAction(ctx, s, p, nil, a)
			break
		}
		switch a.Type {
		case "press":
			e = pressKey(ctx, page, a.Key, s.input.Profile.Engine == "chromium" && runtime.GOOS == "darwin")
		case "scroll":
			x := 0.0
			if a.X != nil {
				x = *a.X
			}
			if a.Y != nil {
				e = page.Mouse.Scroll(x, *a.Y, 1)
			}
		case "pointer":
			if a.X == nil || a.Y == nil {
				return failure("TARGET_NOT_FOUND", "Pointer coordinates are required.")
			}
			if e = page.Mouse.MoveTo(proto.NewPoint(*a.X, *a.Y)); e == nil {
				button := proto.InputMouseButtonLeft
				if a.Button == "right" {
					button = proto.InputMouseButtonRight
				}
				e = page.Mouse.Click(button, 1)
			}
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
	if s.input.Profile.Engine == "fingerprint" {
		u = workerURL(u)
	}
	page := p.page.Context(ctx)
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

func fillElement(ctx context.Context, el *rod.Element, text string) error {
	var meta struct{ Tag, Type string }
	if v, e := el.Context(ctx).Evaluate(rod.Eval(`function() { return {tag:this.tagName,type:this.type || ''} }`)); e == nil {
		_ = v.Value.Unmarshal(&meta)
	}
	if meta.Tag == "SELECT" {
		return el.Context(ctx).Select([]string{"option[value=" + strconv.Quote(text) + "]"}, true, rod.SelectorTypeCSSSector)
	}
	if meta.Tag == "INPUT" && meta.Type == "file" {
		return failure("INVALID_FILE", "Use the upload action for file controls.")
	}
	if e := el.Context(ctx).Focus(); e != nil {
		return e
	}
	if e := el.Context(ctx).SelectAllText(); e != nil {
		return e
	}
	// Rod's Input sends an input event after the insertion, preserving Unicode.
	return el.Context(ctx).Input(text)
}
func typeElement(ctx context.Context, p *pageState, el *rod.Element, text string) error {
	if e := el.Context(ctx).Focus(); e != nil {
		return e
	}
	p.mu.Lock()
	revision := p.revision
	p.mu.Unlock()
	for _, character := range text {
		if e := checkContext(ctx); e != nil {
			return e
		}
		p.mu.Lock()
		changed := revision != p.revision
		p.mu.Unlock()
		if changed {
			return failure("STALE_OBSERVATION", "The document changed while typing.")
		}
		v, e := el.Context(ctx).Evaluate(rod.Eval(`function() { return this.isConnected && (document.activeElement === this || this.contains(document.activeElement)) }`))
		if cancelled := checkContext(ctx); cancelled != nil {
			return cancelled
		}
		if e != nil || !v.Value.Bool() {
			return failure("STALE_OBSERVATION", "Input focus changed while typing.")
		}
		if e = el.Page().Context(ctx).InsertText(string(character)); e != nil {
			return e
		}
	}
	return nil
}
func pressKey(ctx context.Context, p *rod.Page, spec string, mac bool) error {
	parts := parseKeySpec(spec)
	if len(parts) == 0 {
		return failure("BROWSER_ACTION_FAILED", "A key is required.")
	}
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
			return failure("BROWSER_ACTION_FAILED", "Unsupported key: "+part)
		}
		keys = append(keys, key)
	}
	pressed := []input.Key{}
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = p.Keyboard.Release(pressed[i])
		}
	}()
	for _, key := range keys {
		if e := checkContext(ctx); e != nil {
			return e
		}
		if e := p.Keyboard.Press(key); e != nil {
			return e
		}
		pressed = append(pressed, key)
	}
	return nil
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
	stage := filepath.Join(root, id+".display")
	if e = os.MkdirAll(stage, 0700); e != nil {
		return e
	}
	defer os.RemoveAll(stage)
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
	if s.input.Profile.Engine == "fingerprint" {
		remote = "/uploads/" + id + ".display/" + name
	}
	return el.Context(ctx).SetFiles([]string{remote})
}
