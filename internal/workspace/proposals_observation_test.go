package workspace_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type proposalPageRuntime struct {
	*fakeBrowser
	revision     int
	frameEpoch   int
	observeCalls int
	target       *domain.Locator
	unrelated    int
	verification *domain.Locator
}

func (f *proposalPageRuntime) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "page-1", Revision: f.revision, URL: f.url}, nil
}
func (f *proposalPageRuntime) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	f.observeCalls++
	return domain.Observation{}, fmt.Errorf("proposal must use PageInfo")
}
func (f *proposalPageRuntime) DraftDigest(_ context.Context, _ string, locators ...domain.Locator) (string, error) {
	if f.target != nil && (len(locators) != 1 || !reflect.DeepEqual(locators[0], *f.target)) {
		return fmt.Sprintf("all-frames:%d:%d", f.frameEpoch, f.unrelated), nil
	}
	return fmt.Sprintf("frame:%d", f.frameEpoch), nil
}
func (f *proposalPageRuntime) Verify(ctx context.Context, sid string, verification domain.Verification) (domain.VerificationResult, error) {
	if f.verification != nil && !reflect.DeepEqual(domain.Locator{Ref: verification.Ref, Selector: verification.Selector, Frames: verification.Frames, Shadow: verification.Shadow}, *f.verification) {
		return domain.VerificationResult{}, fmt.Errorf("verification lost its requested locator: %+v", verification)
	}
	return f.fakeBrowser.Verify(ctx, sid, verification)
}

func TestProposalSharedActionAndVerificationLocators(t *testing.T) {
	for _, locator := range []domain.Locator{{Ref: "page-1:frame:1"}, {Selector: "#draft", Frames: []string{"iframe#pay"}, Shadow: "open"}} {
		b := &proposalPageRuntime{fakeBrowser: newFake(), revision: 1, frameEpoch: 1, target: &locator, verification: &locator}
		w, err := workspace.New(t.TempDir(), b)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		started := run(t, w, domain.Command{Type: "session.quick"}, agent)
		proposal := run(t, w, domain.Command{Type: "proposal.create", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Title: "Reviewed frame", Action: &domain.BrowserAction{Type: "click", Ref: locator.Ref, Selector: locator.Selector, Frames: locator.Frames, Shadow: locator.Shadow}, Verification: &domain.Verification{Ref: locator.Ref, Selector: locator.Selector, Frames: locator.Frames, Shadow: locator.Shadow}}, agent).Data.Proposal
		b.unrelated++
		run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
		approved := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}, human).Data.Proposal
		if approved.Status != "uncertain" || len(b.actions) != 1 {
			t.Fatalf("advanced locator proposal did not dispatch and verify: %+v actions=%d", approved, len(b.actions))
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProposalTargetsOnlyRequestedLocator(t *testing.T) {
	for _, kind := range []string{"click", "fill", "type", "upload"} {
		t.Run(kind, func(t *testing.T) {
			b := &proposalPageRuntime{fakeBrowser: newFake(), revision: 1, frameEpoch: 1, target: &domain.Locator{Selector: "#draft"}}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			started := run(t, w, domain.Command{Type: "session.quick"}, agent)
			action := &domain.BrowserAction{Type: kind, Selector: "#draft"}
			if kind == "fill" || kind == "type" {
				action.Text = "Exact draft"
			}
			if kind == "upload" {
				action.FileID = "00000000-0000-4000-8000-000000000001"
			}
			proposal := run(t, w, domain.Command{Type: "proposal.create", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Title: "Reviewed draft", Action: action, Verification: &domain.Verification{Selector: "#receipt"}}, agent).Data.Proposal
			b.unrelated++
			run(t, w, domain.Command{Type: "session.takeover", SessionID: started.Data.Session.ID}, human)
			approved := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}, human).Data.Proposal
			if approved.Status != "uncertain" || len(b.actions) != 1 {
				t.Fatalf("unrelated frame rejected targeted draft: %+v actions=%d", approved, len(b.actions))
			}
		})
	}
}

func TestProposalUsesPageInfoAndRejectsChangedFrame(t *testing.T) {
	for _, change := range []string{"frame", "revision"} {
		t.Run(change, func(t *testing.T) {
			browser := &proposalPageRuntime{fakeBrowser: newFake(), revision: 1, frameEpoch: 1}
			w, err := workspace.New(t.TempDir(), browser)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Frame draft"})}, human).Data.Profile
			started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
			sid, lease := started.Data.Session.ID, started.Data.Lease
			proposal := run(t, w, domain.Command{Type: "proposal.create", SessionID: sid, Lease: lease, Title: "Submit frame draft", Action: &domain.BrowserAction{Type: "click", Ref: "page-1:frame-1:1"}, Verification: &domain.Verification{Selector: "#receipt"}}, agent).Data.Proposal
			if change == "frame" {
				browser.frameEpoch++
			} else {
				browser.revision++
			}
			run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
			approved := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}, human).Data.Proposal
			if approved.Status != "failed" || approved.Error == nil {
				t.Fatalf("stale proposal dispatched: %#v", approved)
			}
			expected := "Draft inputs changed"
			if change == "revision" {
				expected = "document changed"
			}
			if !strings.Contains(*approved.Error, expected) || len(browser.actions) != 0 || browser.observeCalls != 0 {
				t.Fatalf("wrong rejection: %#v actions=%d observes=%d", approved, len(browser.actions), browser.observeCalls)
			}
		})
	}
}
