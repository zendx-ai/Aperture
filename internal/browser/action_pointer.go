package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

func waitActionReady(ctx context.Context, el *nodeHandle, requireEnabled, requirePointer bool) error {
	waiting, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for step := 0; ; step++ {
		// A guarded tab can lose focus while its target remains hidden.
		// Check on every poll instead of waiting for the visibility deadline.
		if err := checkContext(ctx); err != nil {
			return err
		}
		res, err := el.Context(waiting).Evaluate(rod.Eval(`function(reqEnabled,reqPointer){const r=this.getBoundingClientRect(),s=getComputedStyle(this);if(!this.isConnected||r.width<=0||r.height<=0||s.display==='none'||s.visibility==='hidden'||s.opacity==='0')return 'hidden';if(reqEnabled&&(this.matches(':disabled')||this.getAttribute('aria-disabled')==='true'))return 'disabled';if(reqPointer&&s.pointerEvents==='none')return 'nopointer';return 'ok'}`, requireEnabled, requirePointer))
		if err != nil {
			return err
		}
		switch res.Value.Str() {
		case "ok":
			return nil
		case "disabled":
			return failure("invalid_action", "Choose an enabled target.")
		case "nopointer":
			return failure("target_not_found", "The target does not accept pointer input.")
		}
		if err := pauseInput(waiting, waitInterval(step)); err != nil {
			return err
		}
	}
}

func actionElementShape(ctx context.Context, guard *targetGuard, pointerChecked bool) (*proto.DOMGetContentQuadsResult, *proto.PageGetLayoutMetricsResult, error) {
	el, err := requireElementGuard(guard)
	if err != nil {
		return nil, nil, err
	}
	if !pointerChecked {
		pointer, err := el.Context(ctx).Evaluate(rod.Eval(`function(){return getComputedStyle(this).pointerEvents!=='none'}`))
		if err != nil {
			return nil, nil, err
		}
		if !pointer.Value.Bool() {
			return nil, nil, failure("target_not_found", "The target does not accept pointer input.")
		}
	}
	if guard.page != nil && guard.page.owner != nil && guard.page.owner.sendCDP != nil {
		session := string(el.client.id)
		waitQuads := guard.page.owner.sendCDP(session, "DOM.getContentQuads", proto.DOMGetContentQuads{ObjectID: el.Object.ObjectID})
		waitMetrics := guard.page.owner.sendCDP(string(guard.node.document.session), "Page.getLayoutMetrics", proto.PageGetLayoutMetrics{})
		quadsRaw, quadsErr := waitQuads(ctx)
		metricsRaw, metricsErr := waitMetrics(ctx)
		if err := checkContext(ctx); err != nil {
			return nil, nil, err
		}
		if quadsErr != nil {
			return nil, nil, quadsErr
		}
		var shape proto.DOMGetContentQuadsResult
		if err := json.Unmarshal(quadsRaw, &shape); err != nil {
			return nil, nil, err
		}
		var metrics *proto.PageGetLayoutMetricsResult
		if metricsErr == nil {
			var parsed proto.PageGetLayoutMetricsResult
			if json.Unmarshal(metricsRaw, &parsed) == nil {
				metrics = &parsed
			}
		}
		return &shape, metrics, nil
	}
	shape, err := el.Context(ctx).Shape()
	return shape, nil, err
}

func actionElementPointWithShape(ctx context.Context, guard *targetGuard, pointerChecked bool) (*proto.Point, *proto.DOMGetContentQuadsResult, error) {
	shape, metrics, err := actionElementShape(ctx, guard, pointerChecked)
	if err != nil {
		return nil, nil, err
	}
	point := shape.OnePointInside()
	if point == nil {
		return nil, nil, failure("target_not_found", "The target has no visible area. Observe again.")
	}
	if err := hitTestActionPointWithMetrics(ctx, guard, point.X, point.Y, metrics); err != nil {
		return nil, nil, err
	}
	return point, shape, nil
}

func hoverElementWithPersona(ctx context.Context, guard *targetGuard, natural bool, persona *motorPersona) error {
	el, err := requireElementGuard(guard)
	if err != nil {
		return err
	}
	p := guard.page
	if err := scrollActionElement(ctx, guard); err != nil {
		return err
	}
	if err := waitActionReady(ctx, el, false, true); err != nil {
		return err
	}
	point, shape, err := actionElementPointWithShape(ctx, guard, true)
	if err != nil {
		return err
	}
	width := 24.0
	if persona != nil && shape != nil && len(shape.Quads) > 0 && len(shape.Quads[0]) == 8 {
		q := shape.Quads[0]
		w := math.Hypot(q[2]-q[0], q[3]-q[1])
		h := math.Hypot(q[6]-q[0], q[7]-q[1])
		if minDim := math.Min(w, h); minDim >= 4 {
			width = minDim
		}
	}
	global, err := locatorPagePoint(ctx, guard, point.X, point.Y)
	if err != nil {
		return err
	}
	if natural {
		return p.moveWithPersona(ctx, guard, p.rev(), global, width, persona)
	}
	if err := guard.verifyDocument(ctx); err != nil {
		return err
	}
	return p.movePointerInstant(ctx, guard, global.x, global.y)
}

func hoverElement(ctx context.Context, guard *targetGuard, natural bool) error {
	return hoverElementWithPersona(ctx, guard, natural, nil)
}

func (in *inputSession) clickElement(ctx context.Context) error {
	el, err := requireElementGuard(in.guard)
	if err != nil {
		return err
	}
	p, guard := in.p, in.guard
	target := el.Context(ctx)
	if err := scrollActionElement(ctx, guard); err != nil {
		return fmt.Errorf("scroll click target: %w", err)
	}
	if err := waitActionReady(ctx, target, true, true); err != nil {
		return err
	}
	point, _, err := actionElementPointWithShape(ctx, guard, true)
	if err != nil {
		return fmt.Errorf("check click target: %w", err)
	}
	global, err := locatorPagePoint(ctx, guard, point.X, point.Y)
	if err != nil {
		return err
	}
	if err := p.movePointerInstant(ctx, guard, global.x, global.y); err != nil {
		return fmt.Errorf("move pointer to click target: %w", err)
	}
	if err := guard.validateClick(ctx); err != nil {
		return err
	}
	if err := hitTestActionPoint(ctx, guard, point.X, point.Y); err != nil {
		return fmt.Errorf("recheck click target: %w", err)
	}
	current, err := locatorPagePoint(ctx, guard, point.X, point.Y)
	if err != nil {
		return err
	}
	if current != global {
		return failure("target_not_found", "The target frame moved before input. Inspect it again.")
	}
	if err := in.click(ctx, global.x, global.y, proto.InputMouseButtonLeft, 0); err != nil {
		return fmt.Errorf("press click target: %w", err)
	}
	return nil
}

func instantAction(ctx context.Context, s *running, p *pageState, guard *targetGuard, a domain.BrowserAction) error {
	in := newInputSession(p, guard)
	defer in.release()
	switch a.Type {
	case "click":
		return in.clickElement(ctx)
	case "hover":
		return hoverElement(ctx, guard, false)
	case "fill":
		return fillElement(ctx, guard, a.Text)
	case "type":
		return typeElement(ctx, guard, a.Text)
	case "press":
		return pressKey(ctx, p, guard, a.Key, s.macShortcuts())
	case "scroll":
		x := 0.0
		if a.X != nil {
			x = *a.X
		}
		if a.Y == nil {
			return nil
		}
		cursor := p.pointer()
		if err := markDispatch(ctx); err != nil {
			return err
		}
		return (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseWheel, X: cursor.x, Y: cursor.y, DeltaX: x, DeltaY: *a.Y, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx))
	case "pointer":
		if a.X == nil || a.Y == nil {
			return failure("TARGET_NOT_FOUND", "Pointer coordinates are required.")
		}
		if err := p.movePointerInstant(ctx, guard, *a.X, *a.Y); err != nil {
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
