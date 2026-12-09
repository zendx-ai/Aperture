package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"errors"
	"testing"
)

type excludedFrameError struct{}

func (excludedFrameError) Error() string        { return "Choose an allowed frame." }
func (excludedFrameError) CodeValue() string    { return "frame_out_of_scope" }
func (excludedFrameError) MessageValue() string { return "Choose an allowed frame." }

func TestExcludedFrameErrorPreservesAgentGrantAndIsFailed(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: excludedFrameError{}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	sid := started.Data.Session.ID
	result, err := w.Execute(t.Context(), domain.Command{Type: "session.act", SessionID: sid, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "button", Frames: []string{"iframe"}}}, agent)
	var problem interface{ StatusValue() int }
	if code(err) != "frame_out_of_scope" {
		t.Fatalf("frame error lost: %v", err)
	}
	if !errors.As(err, &problem) || problem.StatusValue() != 403 {
		t.Fatalf("frame status: %v", err)
	}
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].Control != "agent" || state.Sessions[0].Generation != started.Data.Session.Generation || len(state.Operations) != 1 || state.Operations[0].Status != "failed" {
		t.Fatalf("frame selection revoked control or became uncertain: %+v data=%+v", state, result.Data)
	}
}
