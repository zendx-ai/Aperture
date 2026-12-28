package browser

import (
	"testing"

	"github.com/go-rod/rod/lib/proto"
)

func TestIdentityInspectionRejectsSettingsWrites(t *testing.T) {
	peer := &coordinatorPeer{}
	transport := &coordinatorTransport{CDPClient: peer}
	ctx := identityInspection(t.Context(), "document.title")
	for _, method := range []string{"Browser.setPermission", "Emulation.setTimezoneOverride", "Page.navigate", "Network.setUserAgentOverride", "Runtime.evaluate"} {
		if _, err := transport.Call(ctx, "test", method, proto.RuntimeEvaluate{Expression: "document.title = 'changed'", ContextID: 1}); err == nil {
			t.Errorf("dispatched %s during inspection", method)
		}
	}
	s := targetSession{browser: &running{sendCDP: peer.send}, id: "test", ctx: ctx}
	if err := s.send(proto.PageReload{})(t.Context()); err == nil {
		t.Fatal("ordered command escaped the inspection guard")
	}
	if len(peer.calls) != 0 {
		t.Fatalf("requests reached the browser: %v", peer.calls)
	}
	if _, err := transport.Call(ctx, "test", "Runtime.evaluate", proto.RuntimeEvaluate{Expression: "document.title", ContextID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := transport.Call(t.Context(), "test", "Page.navigate", nil); err != nil {
		t.Fatal("ordinary commands inherited inspection restrictions")
	}
}
