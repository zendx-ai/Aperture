package browser

import (
	"context"
	"errors"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
)

func hoverElement(ctx context.Context, p *pageState, el *nodeHandle, natural bool) error {
	if err := scrollActionElement(ctx, el); err != nil {
		return err
	}
	if err := waitActionVisible(ctx, el); err != nil {
		return err
	}
	point, err := actionElementPoint(ctx, el)
	if err != nil {
		return err
	}
	global, err := locatorPagePoint(ctx, point.X, point.Y)
	if err != nil {
		return err
	}
	if natural {
		return p.move(ctx, p.rev(), global, 24)
	}
	if err := checkLocatorDocument(ctx); err != nil {
		return err
	}
	return p.movePointerInstant(ctx, global.x, global.y)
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

func selectOptions(ctx context.Context, el *nodeHandle, a domain.BrowserAction) error {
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
	if err := checkLocatorDocument(ctx); err != nil {
		return err
	}
	// Focus can run page handlers, so validation is repeated before changing selection.
	markDispatch(ctx)
	if err := focusActionElement(ctx, el); err != nil {
		return err
	}
	if err := checkLocatorDocument(ctx); err != nil {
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
