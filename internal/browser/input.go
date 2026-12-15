package browser

import (
	"context"
	"time"

	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

func (in *inputSession) keyDown(ctx context.Context, key input.Key) error {
	if err := in.p.inputCheck(ctx, in.guard, in.revision); err != nil {
		return err
	}
	in.pressed = append(in.pressed, key)
	return dispatchKey(ctx, in.p.page, in.guard, key, true, modifiers(in.pressed))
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
	if err := dispatchKey(cleanup, in.p.page, in.guard, key, false, modifiers(remaining)); err != nil {
		return err
	}
	in.pressed = remaining
	return nil
}

func (in *inputSession) release() {
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if in.composing {
		_ = (proto.InputImeSetComposition{Text: ""}).Call(in.p.page.Context(cleanup))
		in.composing = false
	}
	if in.held != "" {
		zero := 0
		_ = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: in.heldAt.x, Y: in.heldAt.y, Button: in.held, Buttons: &zero, ClickCount: 1}).Call(in.p.page.Context(cleanup))
	}
	for i := len(in.pressed) - 1; i >= 0; i-- {
		_ = dispatchKey(cleanup, in.p.page, in.guard, in.pressed[i], false, modifiers(in.pressed[:i]))
	}
}
