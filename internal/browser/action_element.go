package browser

import (
	"context"
	"errors"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

func requireElementGuard(guard *targetGuard) (*nodeHandle, error) {
	if guard == nil || guard.node.element == nil {
		return nil, failure("invalid_target", "Resolve a target before interacting with it.")
	}
	return guard.node.element, nil
}

func fillElement(ctx context.Context, guard *targetGuard, text string) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	pre, err := precheckFillElement(ctx, el)
	if err != nil {
		return err
	}
	if pre.Tag == "INPUT" && structuredInput(pre.Type) {
		return fillStructuredControl(ctx, guard, text)
	}
	if err := guard.verifyDispatch(ctx); err != nil {
		return err
	}
	if e := focusElementDirect(ctx, el, false); e != nil {
		return e
	}
	status, e := el.Context(ctx).Evaluate(rod.Eval(`function() {
		if (!this.isConnected || this.ownerDocument !== document) return 'stale';
		if (this.disabled || this.readOnly || this.getAttribute('aria-disabled') === 'true') return 'readonly';
		if (this.matches(':disabled')) return 'disabled';
		const root = this.getRootNode();
		const active = root.activeElement || document.activeElement;
		if (active !== this && !this.contains(active)) return 'unfocused';
		if (typeof this.select === 'function') { this.select(); return 'ok'; }
		if (!this.isContentEditable) return 'uneditable';
		const selection = this.getRootNode().getSelection?.() || this.ownerDocument.getSelection();
		if (!selection) return 'uneditable';
		const range = this.ownerDocument.createRange(); range.selectNodeContents(this);
		selection.removeAllRanges(); selection.addRange(range);
		return 'ok';
	}`))
	if e != nil {
		return e
	}
	switch status.Value.Str() {
	case "ok":
	case "stale":
		return failure("stale_observation", "The target was replaced. Observe again.")
	case "readonly":
		return failure("BROWSER_ACTION_FAILED", "The target is disabled or read-only.")
	case "disabled":
		return failure("invalid_action", "Choose an enabled target.")
	case "unfocused":
		return failure("STALE_OBSERVATION", "The requested element could not receive input focus.")
	default:
		return failure("BROWSER_ACTION_FAILED", "The target cannot be filled as editable text.")
	}
	page := el.Page().Context(ctx)
	// CDP insertion produces native input events without a page-script event.
	if err := guard.verifyDocumentAndFocus(ctx); err != nil {
		return err
	}
	if text == "" {
		return pressKey(ctx, guard.page, guard, "Backspace", false)
	}
	markDispatch(ctx)
	return page.InsertText(text)
}

type fillTargetMeta struct {
	Err  string `json:"err"`
	Tag  string `json:"tag"`
	Type string `json:"type"`
}

func precheckFillElement(ctx context.Context, el *nodeHandle) (fillTargetMeta, error) {
	var meta fillTargetMeta
	err := nodeJSON(ctx, el, `function() {
		if (this.disabled || this.readOnly || this.getAttribute('aria-disabled') === 'true') return {err: 'readonly'};
		const tag = this.tagName || '', type = this.type || '';
		if (tag === 'INPUT' && type === 'file') return {err: 'file'};
		if (tag === 'SELECT') return {err: 'select'};
		if (this.matches(':disabled')) return {err: 'disabled'};
		return {tag, type};
	}`, nil, &meta)
	if err != nil {
		return meta, err
	}
	switch meta.Err {
	case "":
		return meta, nil
	case "readonly":
		return meta, failure("BROWSER_ACTION_FAILED", "The target is disabled or read-only.")
	case "file":
		return meta, failure("INVALID_FILE", "Use the upload action for file controls.")
	case "select":
		return meta, failure("invalid_action", "Use the select action for select controls.")
	case "disabled":
		return meta, failure("invalid_action", "Choose an enabled target.")
	default:
		return meta, failure("BROWSER_ACTION_FAILED", "The target cannot be filled.")
	}
}

// Rod's Element.Focus waits for page requestAnimationFrame before scrolling.
// A hidden page or untrusted page script can stop that callback indefinitely.
// Use CDP's scroll command and a user-gesture focus without relying on page RAF.
func focusActionElement(ctx context.Context, guard *targetGuard) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	if err := guard.verifyDispatch(ctx); err != nil {
		return err
	}
	return focusElementDirect(ctx, el, true)
}

func focusElementDirect(ctx context.Context, el *nodeHandle, checkFocused bool) error {
	target := el.Context(ctx)
	if err := (proto.DOMScrollIntoViewIfNeeded{ObjectID: target.Object.ObjectID}).Call(target); err != nil {
		return err
	}
	if err := (proto.DOMFocus{ObjectID: target.Object.ObjectID}).Call(target); err != nil {
		return err
	}
	if !checkFocused {
		return nil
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
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function() {
		if (this.disabled || this.readOnly || this.getAttribute('aria-disabled') === 'true') return 'readonly';
		if (this.matches(':disabled')) return 'disabled';
		return 'ok';
	}`))
	if err != nil {
		return err
	}
	switch result.Value.Str() {
	case "ok":
		return nil
	case "disabled":
		return failure("invalid_action", "Choose an enabled target.")
	default:
		return failure("BROWSER_ACTION_FAILED", "The target is disabled or read-only.")
	}
}

func scrollActionElement(ctx context.Context, guard *targetGuard) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	if err := guard.verifyDispatch(ctx); err != nil {
		return err
	}
	target := el.Context(ctx)
	return (proto.DOMScrollIntoViewIfNeeded{ObjectID: target.Object.ObjectID}).Call(target)
}

func structuredInput(kind string) bool {
	switch kind {
	case "date", "datetime-local", "month", "range", "time", "week", "color":
		return true
	}
	return false
}

func fillStructuredControl(ctx context.Context, guard *targetGuard, text string) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	if err := guard.verifyDispatch(ctx); err != nil {
		return err
	}
	if err := focusElementDirect(ctx, el, true); err != nil {
		return err
	}
	if err := guard.verifyDocument(ctx); err != nil {
		return err
	}
	markDispatch(ctx)
	result, err := el.Context(ctx).Evaluate(rod.Eval(`function(value) { if(this.disabled||this.readOnly||this.getAttribute('aria-disabled')==='true'||this.matches(':disabled'))return false; this.value=value; if(this.value!==value)return false; this.dispatchEvent(new Event('input',{bubbles:true})); this.dispatchEvent(new Event('change',{bubbles:true})); return true }`, text))
	if err != nil {
		return err
	}
	if !result.Value.Bool() {
		return failure("BROWSER_ACTION_FAILED", "The structured input rejected this value.")
	}
	return nil
}

func typeElement(ctx context.Context, guard *targetGuard, text string) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	if e := ensureActionWritable(ctx, el); e != nil {
		return e
	}
	if e := focusActionElement(ctx, guard); e != nil {
		return e
	}
	revision := guard.page.rev()
	for index, character := range text {
		if e := checkContext(ctx); e != nil {
			return e
		}
		changed := revision != guard.page.rev()
		if changed {
			return failure("STALE_OBSERVATION", "The document changed while typing.")
		}
		if index+len(string(character)) == len(text) {
			if e := guard.verifyDocumentAndFocus(ctx); e != nil {
				return e
			}
		} else {
			if e := guard.verifyDispatch(ctx); e != nil {
				return e
			}
			focused, e := actionElementFocused(ctx, el)
			if cancelled := checkContext(ctx); cancelled != nil {
				return cancelled
			}
			if e != nil || !focused {
				return failure("STALE_OBSERVATION", "Input focus changed while typing.")
			}
		}
		markDispatch(ctx)
		if e := el.Page().Context(ctx).InsertText(string(character)); e != nil {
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

func pressKey(ctx context.Context, p *pageState, guard *targetGuard, spec string, mac bool) error {
	keys, err := resolveKeys(spec, mac)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return failure("BROWSER_ACTION_FAILED", "A key is required.")
	}
	in := newInputSession(p, guard)
	defer in.release()
	for index, key := range keys {
		if index == len(keys)-1 {
			if err := guard.verifyDocument(ctx); err != nil {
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

func dispatchKey(ctx context.Context, p *rod.Page, guard *targetGuard, key input.Key, down bool, modifier int) error {
	kind := proto.InputDispatchKeyEventTypeKeyUp
	if down {
		if err := guard.verifyDispatch(ctx); err != nil {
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

const selectValidation = `function(request,byLabel){
	if(this.tagName!=='SELECT')return {error:'invalid_action'};
	if(this.matches(':disabled')||this.getAttribute('aria-disabled')==='true')return {error:'invalid_action'};
	if(!this.multiple&&request.length!==1)return {error:'invalid_action'};
	const selected=[];
	for(const value of request){
		const matches=Array.from(this.options).filter(o=>(byLabel?o.label:o.value)===value);
		if(matches.length===0)return {error:'option_not_found'};
		if(matches.length!==1)return {error:'target_ambiguous'};
		const o=matches[0];if(o.disabled||o.parentElement?.tagName==='OPTGROUP'&&o.parentElement.disabled)return {error:'invalid_action'};
		selected.push(o.index);
	}
	return {selected};
}`

func selectOptions(ctx context.Context, guard *targetGuard, a domain.BrowserAction) error {
	el := guard.node.element
	if (a.Values == nil) == (a.Labels == nil) {
		return failure("invalid_action", "Provide exactly one values or labels array.")
	}
	values := a.Values
	if values == nil {
		values = a.Labels
	}
	seen := map[string]bool{}
	for _, value := range *values {
		if seen[value] {
			return failure("invalid_action", "Select options must not contain duplicates.")
		}
		seen[value] = true
	}
	var result struct {
		Error    string
		Selected []int
	}
	if err := nodeJSON(ctx, el, selectValidation, []any{*values, a.Labels != nil}, &result); err != nil {
		return err
	}
	if result.Error != "" {
		return failure(result.Error, "Choose unique enabled options on a select control.")
	}
	if err := guard.verifyDocument(ctx); err != nil {
		return err
	}
	// Focus can run page handlers, so validation is repeated before changing selection.
	markDispatch(ctx)
	if err := focusActionElement(ctx, guard); err != nil {
		return err
	}
	if err := guard.verifyDocument(ctx); err != nil {
		return err
	}
	v, err := el.Context(ctx).Evaluate(rod.Eval(`function(request,byLabel){const check=(`+selectValidation+`).call(this,request,byLabel);if(check.error)return check.error;for(const o of this.options)o.selected=check.selected.includes(o.index);this.dispatchEvent(new Event('input',{bubbles:true}));this.dispatchEvent(new Event('change',{bubbles:true}));return ''}`, *values, a.Labels != nil).ByUser())
	if err != nil {
		return err
	}
	if code := v.Value.Str(); code != "" {
		return failure(code, "The select options changed during input. Observe again.")
	}
	return checkContext(ctx)
}

func waitCondition(parent context.Context, s *running, p *pageState, a domain.BrowserAction) error {
	if a.Condition == nil || a.TimeoutMS == nil || *a.TimeoutMS < 1 || *a.TimeoutMS > 60000 {
		return failure("invalid_action", "Provide a wait condition and timeoutMs from 1 to 60000.")
	}
	if err := a.Condition.Validate(); err != nil {
		return failure("invalid_action", err.Error())
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(*a.TimeoutMS)*time.Millisecond)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := checkContext(parent); err != nil {
			return err
		}
		if s.controllerKind() == "attention" && !domain.IsHumanInput(ctx) {
			return failure("control_busy", "Review session attention before issuing input.")
		}
		if ctx.Err() != nil {
			return failure("wait_timeout", "The wait timed out. Observe the page before retrying.")
		}
		if err := s.checkDialog(); err != nil {
			return err
		}
		var scopeErr error
		if !domain.IsHumanInput(ctx) {
			scopeErr = s.verifyScope(ctx)
		}
		if err := scopeErr; err != nil {
			if ctx.Err() == nil {
				return err
			}
		} else {
			matched, err := matchesWait(ctx, p, *a.Condition)
			if err != nil && ctx.Err() == nil {
				return err
			}
			if matched && err == nil {
				return nil
			}
		}
		select {
		case <-parent.Done():
			return checkContext(parent)
		case <-ctx.Done():
			return failure("wait_timeout", "The wait timed out. Observe the page before retrying.")
		case <-ticker.C:
		}
	}
}

func matchesWait(ctx context.Context, p *pageState, c domain.WaitCondition) (bool, error) {
	if c.URLIncludes != "" {
		info, err := p.page.Context(ctx).Info()
		if err != nil {
			return false, err
		}
		return strings.Contains(info.URL, c.URLIncludes), nil
	}
	if c.Text != "" {
		doc, err := p.topDocument(ctx)
		if err != nil {
			return false, err
		}
		var snapshot struct {
			Text    string
			Limited bool
		}
		err = frameJSON(ctx, p, doc, `function(){`+jsPublish+`return safeText(document)}`, nil, &snapshot)
		needle := strings.Join(strings.Fields(c.Text), " ")
		found := strings.Contains(snapshot.Text, needle)
		if err == nil && snapshot.Limited {
			err = frameJSON(ctx, p, doc, `function(needle){return String(document.body?.innerText||document.documentElement?.innerText||'').replace(/\s+/g,' ').trim().includes(needle)}`, []any{needle}, &found)
		}
		return (c.State == "visible" && found) || (c.State == "hidden" && !found), err
	}
	var reference nodeReference
	if c.Ref != "" {
		p.mu.Lock()
		var exists bool
		reference, exists = p.nodes[c.Ref]
		p.mu.Unlock()
		if !exists {
			return false, failure("stale_observation", "The reference expired. Observe again.")
		}
		if _, err := p.currentDocument(ctx, reference.document); err != nil {
			return false, err
		}
	}
	node, err := p.resolve(ctx, domain.Locator{Ref: c.Ref, Selector: c.Selector, Frames: c.Frames, Shadow: c.Shadow})
	if err != nil {
		var coded interface{ CodeValue() string }
		if errors.As(err, &coded) && strings.EqualFold(coded.CodeValue(), "target_not_found") {
			return c.State == "hidden" || c.State == "detached", nil
		}
		if c.Ref != "" && ctx.Err() == nil && errors.As(err, &coded) && strings.EqualFold(coded.CodeValue(), "stale_observation") {
			if _, documentErr := p.currentDocument(ctx, reference.document); documentErr != nil {
				return false, documentErr
			}
			return c.State == "hidden" || c.State == "detached", nil
		}
		return false, err
	}
	defer node.element.Release()
	var matched bool
	err = nodeJSON(ctx, node.element, `function(state){`+jsVisible+`return state==='attached'?this.isConnected:state==='detached'?!this.isConnected:state==='visible'?visible(this):state==='hidden'?!visible(this):!this.matches(':disabled')&&this.getAttribute('aria-disabled')!=='true'}`, []any{c.State}, &matched)
	if err == nil {
		err = p.recheck(ctx, node)
	}
	if err != nil && c.Ref != "" && ctx.Err() == nil {
		var coded interface{ CodeValue() string }
		if errors.As(err, &coded) && strings.EqualFold(coded.CodeValue(), "stale_observation") {
			if _, documentErr := p.currentDocument(ctx, reference.document); documentErr != nil {
				return false, documentErr
			}
			return c.State == "hidden" || c.State == "detached", nil
		}
	}
	return matched, err
}
