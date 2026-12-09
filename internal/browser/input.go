package browser

import (
	"context"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
	"time"
)

type inputSession struct {
	p        *pageState
	revision int
	pressed  []input.Key
	held     proto.InputMouseButton
	heldAt   point
}

func (in *inputSession) keyDown(ctx context.Context, key input.Key) error {
	if err := in.p.inputCheck(ctx, in.revision); err != nil {
		return err
	}
	in.pressed = append(in.pressed, key)
	return dispatchKey(ctx, in.p.page, key, true, modifiers(in.pressed))
}
func (in *inputSession) keyUp(key input.Key) error {
	index := -1
	for i := len(in.pressed) - 1; i >= 0; i-- {
		if in.pressed[i] == key {
			index = i
			break
		}
	}
	remaining := append([]input.Key{}, in.pressed...)
	if index >= 0 {
		remaining = append(remaining[:index], remaining[index+1:]...)
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := dispatchKey(cleanup, in.p.page, key, false, modifiers(remaining)); err != nil {
		return err
	}
	in.pressed = remaining
	return nil
}
func (in *inputSession) click(ctx context.Context, x, y float64, button proto.InputMouseButton, hold time.Duration) error {
	if err := checkLocatorDocument(ctx); err != nil {
		return err
	}
	if err := in.p.inputCheck(ctx, in.revision); err != nil {
		return err
	}
	// A timed-out press may have reached Chrome, so retain its release before dispatch.
	in.held, in.heldAt = button, point{x, y}
	buttons := 1
	if button == proto.InputMouseButtonRight {
		buttons = 2
	}
	page := in.p.page.Context(ctx)
	markDispatch(ctx)
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: x, Y: y, Button: button, Buttons: &buttons, ClickCount: 1}).Call(page); err != nil {
		return err
	}
	if hold > 0 {
		if err := pauseInput(ctx, hold); err != nil {
			return err
		}
	}
	zero := 0
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: x, Y: y, Button: button, Buttons: &zero, ClickCount: 1}).Call(page); err != nil {
		return err
	}
	in.held = ""
	return nil
}
func (in *inputSession) release() {
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if in.held != "" {
		zero := 0
		_ = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: in.heldAt.x, Y: in.heldAt.y, Button: in.held, Buttons: &zero, ClickCount: 1}).Call(in.p.page.Context(cleanup))
	}
	for i := len(in.pressed) - 1; i >= 0; i-- {
		_ = dispatchKey(cleanup, in.p.page, in.pressed[i], false, modifiers(in.pressed[:i]))
	}
}
