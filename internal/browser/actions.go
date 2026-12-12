package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/uploads"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

var uuidPattern = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (p *pageState) target(ctx context.Context, a domain.BrowserAction) (*nodeHandle, bool, error) {
	revision := p.rev()
	if a.Revision != nil && *a.Revision != revision {
		return nil, false, failure("stale_observation", "The page document changed. Observe again.")
	}
	node, err := p.resolve(ctx, domain.Locator{Ref: a.Ref, Selector: a.Selector, Frames: a.Frames, Shadow: a.Shadow})
	if err != nil {
		return nil, false, err
	}
	if revision != p.rev() {
		_ = node.element.Release()
		return nil, false, failure("stale_observation", "The page changed while resolving the target. Observe again.")
	}
	return node.element.Context(context.WithValue(ctx, locatorInputKey{}, locatorInput{page: p, node: node, revision: revision})), true, nil
}
func (r *Runtime) Act(ctx context.Context, id string, a domain.BrowserAction, policies ...domain.InputPolicy) error {
	_, err := r.ActBatch(ctx, id, []domain.BrowserAction{a}, policies...)
	return err
}

// ActBatch executes actions sequentially under a single lease/scope check, stopping on the first failure.
func (r *Runtime) ActBatch(ctx context.Context, id string, actions []domain.BrowserAction, policies ...domain.InputPolicy) (completed int, err error) {
	s, e := r.get(id)
	if e != nil {
		return 0, &dispatchError{error: e, dispatched: false}
	}
	if s.controllerKind() == "attention" && !domain.IsHumanInput(ctx) {
		return 0, &dispatchError{error: failure("control_busy", "Review session attention before issuing input."), dispatched: false}
	}
	if e = s.checkDialog(); e != nil {
		return 0, &dispatchError{error: e, dispatched: false}
	}
	if !domain.IsHumanInput(ctx) {
		if e = s.verifyScope(ctx); e != nil {
			return 0, &dispatchError{error: e, dispatched: false}
		}
	}
	dispatched := false
	for _, a := range actions {
		stepErr, stepDispatched := r.actChecked(ctx, s, a, dispatched, policies...)
		dispatched = dispatched || stepDispatched
		if stepErr != nil {
			return completed, stepErr
		}
		completed++
	}
	return completed, nil
}

func (r *Runtime) actChecked(ctx context.Context, s *running, a domain.BrowserAction, priorDispatched bool, policies ...domain.InputPolicy) (err error, dispatched bool) {
	dispatch := &dispatchState{}
	ctx = context.WithValue(ctx, dispatchContextKey{}, dispatch)
	defer func() {
		dispatched = dispatch.attempted
		if err != nil {
			err = &dispatchError{error: err, dispatched: dispatch.attempted || priorDispatched}
		}
	}()
	if e := s.checkDialog(); e != nil {
		return e, false
	}
	defer func() {
		if !domain.IsHumanInput(ctx) && (err == nil || dispatch.attempted) {
			checking, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			scopeErr := s.verifyScope(checking)
			if err == nil {
				err = scopeErr
			} else if scopeErr != nil {
				var coded interface{ CodeValue() string }
				if errors.As(scopeErr, &coded) && strings.EqualFold(coded.CodeValue(), "scope_violation") {
					// Cancellation in the input cause must not hide the scope violation.
					err = fmt.Errorf("%w (input failure: %v)", scopeErr, err)
				}
			}
		}
	}()
	if e := checkContext(ctx); e != nil {
		return e, false
	}
	s.mu.Lock()
	s.metrics.Actions++
	s.mu.Unlock()
	defer func() {
		if ctx.Err() != nil && dispatch.attempted && dispatch.stopPage != nil {
			_ = (proto.PageStopLoading{}).Call(dispatch.stopPage.page)
		}
	}()
	err = r.actOne(ctx, s, a, dispatch, policies...)
	return err, dispatch.attempted
}

func (r *Runtime) actOne(ctx context.Context, s *running, a domain.BrowserAction, dispatch *dispatchState, policies ...domain.InputPolicy) (err error) {
	var e error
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
			dispatch.stopPage = state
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
			s.mu.Lock()
			wasActive := s.active == state.id
			s.mu.Unlock()
			markDispatch(ctx)
			if err = state.page.Context(ctx).Close(); err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			s.mu.Lock()
			s.dropPageLocked(state.id)
			s.mu.Unlock()
			// Chromium can select a different tab from Aperture's fallback.
			if wasActive && s.shouldActivateTab() {
				if err := s.syncPages(ctx); err != nil {
					return wrapAction(err, s.input.Proxy)
				}
				s.mu.Lock()
				replacement := s.pages[s.active]
				s.mu.Unlock()
				if replacement != nil {
					if err := (proto.TargetActivateTarget{TargetID: replacement.page.TargetID}).Call(s.browser.Context(ctx)); err != nil {
						return wrapAction(err, s.input.Proxy)
					}
				}
			}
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
			markDispatch(ctx)
			s.correctGeometry(ctx, state.page)
		}
		return nil
	}
	p, e := s.current("")
	if e != nil {
		return e
	}
	dispatch.stopPage = p
	p.attachLocator(s)
	page := p.page.Context(ctx)
	switch a.Type {
	case "wait":
		return waitCondition(ctx, s, p, a)
	case "dialog":
		markDispatch(ctx)
		s.mu.Lock()
		s.dialogPolicy = a.Policy
		s.mu.Unlock()
		return nil
	case "select":
		el, _, err := p.target(ctx, a)
		if err != nil {
			return err
		}
		defer el.Release()
		return wrapAction(selectOptions(el.GetContext(), el, a), s.input.Proxy)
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
		ctx = el.GetContext()
		e = uploadElement(ctx, s, el, a.FileID)
	case "click", "fill", "type", "press", "scroll", "pointer", "hover":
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
		var el *nodeHandle
		if a.Type == "click" || a.Type == "fill" || a.Type == "type" || a.Type == "hover" {
			var owned bool
			el, owned, e = p.target(ctx, a)
			if e != nil {
				return e
			}
			if owned {
				defer el.Release()
			}
		}
		if el != nil {
			ctx = el.GetContext()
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
	if !domain.IsHumanInput(ctx) {
		if e = s.allowsURL(u); e != nil {
			return e
		}
	}
	u = s.browserURL(u)
	page := p.page.Context(ctx)
	markDispatch(ctx)
	if e = page.Navigate(u); e == nil {
		e = waitDocument(ctx, page)
	}
	return wrapAction(e, s.input.Proxy)
}
func waitInterval(step int) time.Duration {
	switch {
	case step < 4:
		return 4 * time.Millisecond
	case step < 8:
		return 10 * time.Millisecond
	default:
		return 25 * time.Millisecond
	}
}

func waitDocument(ctx context.Context, p *rod.Page) error {
	if e := checkContext(ctx); e != nil {
		return e
	}
	waiting, done := context.WithTimeout(ctx, 15*time.Second)
	defer done()
	var frameID proto.PageFrameID
	var worldID proto.RuntimeExecutionContextID
	for step := 0; ; step++ {
		client := p.Context(waiting)
		if frameID == "" {
			if tree, err := (proto.PageGetFrameTree{}).Call(client); err == nil {
				frameID = tree.FrameTree.Frame.ID
			} else {
				if ctxErr := checkContext(waiting); ctxErr != nil {
					return ctxErr
				}
				if err := pauseInput(waiting, waitInterval(step)); err != nil {
					return err
				}
				continue
			}
		}
		if worldID == 0 {
			if world, err := (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: "aperture-observation"}).Call(client); err == nil {
				worldID = world.ExecutionContextID
			} else {
				frameID = ""
				if ctxErr := checkContext(waiting); ctxErr != nil {
					return ctxErr
				}
				if err := pauseInput(waiting, waitInterval(step)); err != nil {
					return err
				}
				continue
			}
		}
		res, err := (proto.RuntimeEvaluate{Expression: `document.readyState!=='loading'`, ContextID: worldID, ReturnByValue: true}).Call(client)
		if err != nil {
			frameID, worldID = "", 0
			if ctxErr := checkContext(waiting); ctxErr != nil {
				return ctxErr
			}
			if err := pauseInput(waiting, waitInterval(step)); err != nil {
				return err
			}
			continue
		}
		if res.ExceptionDetails != nil {
			return failure("browser_action_failed", "The page could not be inspected.")
		}
		if res.Result != nil && res.Result.Value.Bool() {
			return nil
		}
		if err := pauseInput(waiting, waitInterval(step)); err != nil {
			return err
		}
	}
}

func fillElement(ctx context.Context, p *pageState, el *nodeHandle, text string) error {
	if err := ensureActionWritable(ctx, el); err != nil {
		return err
	}
	if handled, err := fillControl(ctx, el, text); handled {
		return err
	}
	if e := focusActionElement(ctx, el); e != nil {
		return e
	}
	if e := ensureActionEnabled(ctx, el); e != nil {
		return e
	}
	if err := checkLocatorDocument(ctx); err != nil {
		return err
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
	if err := checkLocatorDocument(ctx); err != nil {
		return err
	}
	markDispatch(ctx)
	return page.InsertText(text)
}

// Rod's Element.Focus waits for page requestAnimationFrame before scrolling.
// A hidden page or untrusted page script can stop that callback indefinitely.
// Use CDP's scroll command and a user-gesture focus without relying on page RAF.
func focusActionElement(ctx context.Context, el *nodeHandle) error {
	target := el.Context(ctx)
	if err := scrollActionElement(ctx, target); err != nil {
		return err
	}
	if err := checkLocatorDispatch(ctx); err != nil {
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

func actionElementFocused(ctx context.Context, el *nodeHandle) (bool, error) {
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function() { const root=this.getRootNode(); const active=root.activeElement||document.activeElement; return active===this||this.contains(active) }`))
	if err != nil {
		return false, err
	}
	return result.Value.Bool(), nil
}

func ensureActionWritable(ctx context.Context, el *nodeHandle) error {
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function() { return !this.disabled && !this.readOnly && this.getAttribute('aria-disabled') !== 'true' }`))
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return failure("BROWSER_ACTION_FAILED", "The target is disabled or read-only.")
	}
	return nil
}

func scrollActionElement(ctx context.Context, el *nodeHandle) error {
	if err := checkLocatorDispatch(ctx); err != nil {
		return err
	}
	target := el.Context(ctx)
	return (proto.DOMScrollIntoViewIfNeeded{ObjectID: target.Object.ObjectID}).Call(target)
}

// Recheck the exact press coordinate after mouse movement. Hover can move a
// layout or expose an overlay after the earlier actionability check.
func hitTestActionPoint(ctx context.Context, el *nodeHandle, x, y float64) error {
	target, ok := ctx.Value(locatorInputKey{}).(locatorInput)
	if !ok {
		return failure("invalid_target", "Resolve a target before checking its input point.")
	}
	client := targetSession{target.page.owner, target.node.document.session, ctx}
	// Quads use this CDP target's viewport, including for same-process child frames.
	metrics, err := (proto.PageGetLayoutMetrics{}).Call(client)
	if err != nil {
		return err
	}
	if metrics.CSSLayoutViewport == nil {
		return failure("target_not_found", "The target viewport is unavailable. Inspect again.")
	}
	hit, err := (proto.DOMGetNodeForLocation{X: int(x) + metrics.CSSLayoutViewport.PageX, Y: int(y) + metrics.CSSLayoutViewport.PageY}).Call(client)
	if err != nil {
		return err
	}
	if hit.BackendNodeID == target.node.backend {
		return nil
	}
	worldID := target.node.document.world
	if worldID == 0 {
		world, err := (proto.PageCreateIsolatedWorld{FrameID: target.node.document.frame, WorldName: "aperture-observation"}).Call(client)
		if err != nil {
			return err
		}
		worldID = world.ExecutionContextID
	}
	object, err := (proto.DOMResolveNode{BackendNodeID: hit.BackendNodeID, ExecutionContextID: worldID}).Call(client)
	if err != nil && target.node.document.world != 0 {
		if world, worldErr := (proto.PageCreateIsolatedWorld{FrameID: target.node.document.frame, WorldName: "aperture-observation"}).Call(client); worldErr == nil {
			object, err = (proto.DOMResolveNode{BackendNodeID: hit.BackendNodeID, ExecutionContextID: world.ExecutionContextID}).Call(client)
		}
	}
	if err != nil {
		return err
	}
	defer func() { target.page.releaseObject(ctx, client, object.Object.ObjectID) }()
	result, err := (proto.RuntimeCallFunctionOn{ObjectID: el.Object.ObjectID, FunctionDeclaration: `function(hit){return this===hit||this.contains(hit)}`, Arguments: []*proto.RuntimeCallArgument{{ObjectID: object.Object.ObjectID}}, ReturnByValue: true}).Call(client)
	if err != nil {
		return err
	}
	if result.ExceptionDetails != nil || !result.Result.Value.Bool() {
		return failure("target_not_found", "The target was covered or moved. Inspect it again.")
	}
	return nil
}

func waitActionVisible(ctx context.Context, el *nodeHandle) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for step := 0; ; step++ {
		visible, err := el.Context(ctx).Evaluate(rod.Eval(`function(){const r=this.getBoundingClientRect(),s=getComputedStyle(this);return this.isConnected&&r.width>0&&r.height>0&&s.display!=='none'&&s.visibility!=='hidden'&&s.opacity!=='0'}`))
		if err != nil {
			return err
		}
		if visible.Value.Bool() {
			return nil
		}
		if err := pauseInput(ctx, waitInterval(step)); err != nil {
			return err
		}
	}
}

func ensureActionEnabled(ctx context.Context, el *nodeHandle) error {
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function(){return !this.matches(':disabled')&&this.getAttribute('aria-disabled')!=='true'}`))
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return failure("invalid_action", "Choose an enabled target.")
	}
	return nil
}

func actionElementPoint(ctx context.Context, el *nodeHandle) (*proto.Point, error) {
	pointer, err := el.Context(ctx).Evaluate(rod.Eval(`function(){return getComputedStyle(this).pointerEvents!=='none'}`))
	if err != nil {
		return nil, err
	}
	if !pointer.Value.Bool() {
		return nil, failure("target_not_found", "The target does not accept pointer input.")
	}
	shape, err := el.Context(ctx).Shape()
	if err != nil {
		return nil, err
	}
	point := shape.OnePointInside()
	if point == nil {
		return nil, failure("target_not_found", "The target has no visible area. Observe again.")
	}
	if err := hitTestActionPoint(ctx, el, point.X, point.Y); err != nil {
		return nil, err
	}
	return point, nil
}

func structuredInput(kind string) bool {
	switch kind {
	case "date", "datetime-local", "month", "range", "time", "week", "color":
		return true
	}
	return false
}
func typeElement(ctx context.Context, p *pageState, el *nodeHandle, text string) error {
	if e := ensureActionWritable(ctx, el); e != nil {
		return e
	}
	if e := focusActionElement(ctx, el); e != nil {
		return e
	}
	revision := p.rev()
	for index, character := range text {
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
		if index+len(string(character)) == len(text) {
			if e = checkLocatorDocument(ctx); e != nil {
				return e
			}
		} else if e = checkLocatorDispatch(ctx); e != nil {
			return e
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
	for index, key := range keys {
		if index == len(keys)-1 {
			if err := checkLocatorDocument(ctx); err != nil {
				return err
			}
		}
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
		if err := checkLocatorDispatch(ctx); err != nil {
			return err
		}
		kind = proto.InputDispatchKeyEventTypeKeyDown
	}
	event := key.Encode(kind, modifier)
	// Rod looks up macOS editing commands by the bare key, so Meta+A never selected all.
	if down && key == input.KeyA && modifier&input.ModifierMeta != 0 {
		event.Commands = []string{"selectAll"}
	}
	markDispatch(ctx)
	return event.Call(p.Context(ctx))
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

func uploadElement(ctx context.Context, s *running, el *nodeHandle, id string) error {
	if !uuidPattern.MatchString(id) {
		return failure("INVALID_FILE", "Choose a file uploaded to this workspace.")
	}
	root, e := filepath.EvalSymlinks(s.input.UploadDir)
	if e != nil {
		return failure("INVALID_FILE", "The upload directory is unavailable.")
	}
	file := filepath.Join(root, id)
	src, release, e := uploads.Open(root, id)
	if e != nil {
		return failure("invalid_file", "The staged upload is unavailable. Upload the file again.")
	}
	defer release()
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
	dst, e := os.OpenFile(display, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	n, e := io.Copy(dst, io.LimitReader(src, uploads.MaxBytes+1))
	ce := dst.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if n > uploads.MaxBytes {
		return failure("invalid_file", "Uploads must be at most 20 MiB.")
	}
	remote := display
	if s.worker() {
		remote, e = workerUploadPath(root, s.input.SessionID, display)
		if e != nil {
			return e
		}
	}
	if e = checkLocatorDocument(ctx); e != nil {
		return e
	}
	markDispatch(ctx)
	// SetFiles may dispatch before a lost reply. Keep the copy until termination.
	retained = true
	if e = el.Context(ctx).SetFiles([]string{remote}); e != nil {
		return e
	}
	// Chromium reads the selected file lazily during read-back/submission.
	// Keep this session-owned copy until confirmed browser termination.
	return uploads.Consume(root, id)
}

func instantAction(ctx context.Context, s *running, p *pageState, el *nodeHandle, a domain.BrowserAction) error {
	in := &inputSession{p: p, revision: p.rev()}
	defer in.release()
	switch a.Type {
	case "click":
		return in.clickElement(ctx, el)
	case "hover":
		return hoverElement(ctx, p, el, false)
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
		return in.click(ctx, *a.X, *a.Y, button, 0)
	}
	return failure("BROWSER_ACTION_FAILED", "Unsupported browser action.")
}

func fillControl(ctx context.Context, el *nodeHandle, text string) (bool, error) {
	var meta struct{ Tag, Type string }
	if value, err := el.Context(ctx).Evaluate(rod.Eval(`function() { return {tag:this.tagName,type:this.type||''} }`)); err == nil {
		_ = value.Value.Unmarshal(&meta)
	}
	if meta.Tag == "INPUT" && meta.Type == "file" {
		return true, failure("INVALID_FILE", "Use the upload action for file controls.")
	}
	if meta.Tag == "SELECT" {
		return true, failure("invalid_action", "Use the select action for select controls.")
	}
	if meta.Tag != "INPUT" || !structuredInput(meta.Type) {
		return false, nil
	}
	if err := focusActionElement(ctx, el); err != nil {
		return true, err
	}
	if err := checkLocatorDocument(ctx); err != nil {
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
