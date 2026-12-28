package browser

import (
	"context"
	"errors"

	"github.com/go-rod/rod/lib/proto"
)

type identityReadKey struct{}

// Mark the whole inspection, including frame discovery. Only the isolated
// observation client receives permission to run the built-in report script.
func identityInspection(ctx context.Context, probe string) context.Context {
	return context.WithValue(ctx, identityReadKey{}, probe)
}

func checkIdentityRead(ctx context.Context, method string, params any) error {
	if ctx == nil {
		return nil
	}
	probe, inspecting := ctx.Value(identityReadKey{}).(string)
	if !inspecting {
		return nil
	}
	switch method {
	case "Page.enable", "Page.getFrameTree", "Page.createIsolatedWorld", "DOM.describeNode", "DOM.resolveNode", "Runtime.releaseObject", "Runtime.releaseObjectGroup":
		return nil
	case "Runtime.evaluate":
		req, ok := params.(proto.RuntimeEvaluate)
		if ok && req.ContextID != 0 && (req.Expression == jsDocBind || probe != "" && req.Expression == probe) {
			return nil
		}
	}
	return errors.New("identity inspection is read-only")
}
