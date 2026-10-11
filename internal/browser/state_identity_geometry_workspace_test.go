package browser_test

import (
	"context"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// Workspace polling preserves the runtime's latest identity and geometry.
func TestStateRefreshesIdentityAndGeometryFromRuntime(t *testing.T) {
	r := &displayRuntime{identity: domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}}}
	w, err := workspace.New(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.quick"}, domain.Principal{Kind: "human", ID: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.identity = domain.IdentityCoverage{Coverage: "partial", Gaps: []domain.IdentityGap{{Context: "worker", Field: "timezone", Reason: "verification_failed", At: "2026-10-10T00:00:00Z"}}}
	r.geometry = &domain.SessionGeometry{Requested: domain.Viewport{Width: 1280, Height: 720}, Observed: domain.ObservedGeometry{InnerWidth: 1200, InnerHeight: 700}, Verified: false, Reason: "viewport_mismatch"}
	r.mu.Unlock()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].Identity.Coverage != "partial" || len(state.Sessions[0].Identity.Gaps) != 1 || state.Sessions[0].Geometry == nil || state.Sessions[0].Geometry.Observed.InnerWidth != 1200 || state.Sessions[0].Geometry.Verified {
		t.Fatalf("State omitted current context gaps or measured geometry: %+v", state.Sessions)
	}
}
