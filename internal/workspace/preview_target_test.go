package workspace_test

import (
	"context"
	"errors"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type changingPreview struct {
	*fakeBrowser
}

func (b changingPreview) PreviewWithMeta(context.Context, string, domain.PreviewUse) (domain.PreviewFrame, error) {
	return domain.PreviewFrame{}, &browser.Error{Code: "STALE_PREVIEW", Message: "The active page changed during the preview."}
}

func TestStalePickerFramePreservesRecoveryMessage(t *testing.T) {
	const hint = "The preview frame expired or does not match the displayed page. Refresh the preview and pick again."
	b := &pickerFakeBrowser{fakeBrowser: newFake(), pickFn: func(context.Context, string, domain.PickInput) (domain.PickResult, error) {
		return domain.PickResult{}, &browser.Error{Code: "stale_preview", Message: hint}
	}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, err = w.Execute(t.Context(), domain.Command{
		Type: "session.pick", SessionID: s.ID, PageID: "p1",
		Point: &domain.PickPoint{X: 1, Y: 1, PageID: "p1", DocKey: "s:1:1", PreviewFrameID: "f1"},
	}, human)
	var problem *workspace.Error
	if !errors.As(err, &problem) || problem.Code != "stale_preview" || problem.StatusCode != 409 || problem.Message != hint {
		t.Fatalf("expected the stale frame recovery hint, got %v", err)
	}
}

func TestPreviewChangedDuringCaptureReturnsConflict(t *testing.T) {
	w, err := workspace.New(t.TempDir(), changingPreview{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, err = w.PreviewWithMeta(t.Context(), s.ID, human, domain.PreviewForOverview)
	var problem *workspace.Error
	if !errors.As(err, &problem) || problem.Code != "stale_preview" || problem.StatusCode != 409 {
		t.Fatalf("expected a stale preview conflict, got %#v", err)
	}
}
