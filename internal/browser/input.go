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
	keyModifiers := modifiers(in.pressed) | key.Modifier()
	event := key.Encode(proto.InputDispatchKeyEventTypeKeyDown, keyModifiers)
	// Rod looks up macOS editing commands by the bare key.
	if key == input.KeyA && keyModifiers&input.ModifierMeta != 0 {
		event.Commands = []string{"selectAll"}
	}
	if err := markDispatch(ctx); err != nil {
		return err
	}
	// Only a dispatched press can require cleanup. Record it before the
	// browser call because the reply can be lost after a successful send.
	in.pressed = append(in.pressed, key)
	return event.Call(in.p.page.Context(ctx))
}

func (in *inputSession) keyUp(key input.Key) error {
	index := -1
	for i := len(in.pressed) - 1; i >= 0; i-- {
		if in.pressed[i] == key {
			index = i
			break
		}
	}
	if index < 0 {
		return nil
	}
	remaining := append([]input.Key{}, in.pressed...)
	remaining = append(remaining[:index], remaining[index+1:]...)
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := in.releaseKey(cleanup, key, remaining); err != nil {
		return err
	}
	in.pressed = remaining
	return nil
}

func (in *inputSession) releaseKey(ctx context.Context, key input.Key, remaining []input.Key) error {
	return key.Encode(proto.InputDispatchKeyEventTypeKeyUp, modifiers(remaining)).Call(in.p.page.Context(ctx))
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
		_ = in.releaseKey(cleanup, in.pressed[i], in.pressed[:i])
	}
}
