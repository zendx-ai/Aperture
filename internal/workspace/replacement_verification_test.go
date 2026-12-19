package workspace_test

import (
	"context"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type replacementVerificationBrowser struct {
	externalBrowser
	entered chan struct{}
	release chan struct{}
}

func (b *replacementVerificationBrowser) Verify(ctx context.Context, sid string, v domain.Verification) (domain.VerificationResult, error) {
	if b.entered != nil {
		close(b.entered)
		select {
		case <-b.release:
		case <-ctx.Done():
			return domain.VerificationResult{}, ctx.Err()
		}
	}
	return b.fakeBrowser.Verify(ctx, sid, v)
}

func TestReplacementVerificationRejectsExternalControl(t *testing.T) {
	for _, timing := range []string{"before", "during", "generation"} {
		t.Run(timing, func(t *testing.T) {
			b := &replacementVerificationBrowser{externalBrowser: externalBrowser{newFake()}}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Sample"})}, human).Data.Profile
			start := domain.Command{Type: "session.start", ProfileID: profile.ID}
			sid := run(t, w, start, human).Data.Session.ID
			prop := run(t, w, domain.Command{Type: "proposal.create", SessionID: sid, Title: "Submit", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}, Verification: &domain.Verification{Selector: "#receipt"}}, human).Data.Proposal
			pending := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: prop.ID}, human).Data.Proposal
			if pending.Status != "uncertain" {
				t.Fatal(pending.Status)
			}
			run(t, w, domain.Command{Type: "session.stop", SessionID: sid}, human)
			ext := domain.Principal{Kind: "agent", ID: "test", CredentialID: "admin"}
			replacement := run(t, w, start, ext).Data.Session.ID
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			b.confirmed = true
			b.entered = make(chan struct{})
			b.release = make(chan struct{})
			control := domain.Command{Type: "session.attach", SessionID: replacement, RequestID: "attach-one"}
			principal := ext
			wantControl, wantError := "external", "externally_controlled"
			if timing == "generation" {
				control = domain.Command{Type: "session.takeover", SessionID: replacement}
				principal = human
				wantControl, wantError = "human", "stale_lease"
			}
			verify := domain.Command{Type: "proposal.verify", ProposalID: prop.ID}
			if timing == "before" {
				run(t, w, control, principal)
				close(b.release)
				_, err = w.Execute(ctx, verify, human)
				select {
				case <-b.entered:
					t.Fatal("inspected an externally controlled session")
				default:
				}
			} else {
				verification := make(chan error, 1)
				go func() { _, e := w.Execute(ctx, verify, human); verification <- e }()
				select {
				case <-b.entered:
				case <-ctx.Done():
					t.Fatal("verification never entered the browser")
				}
				handoff := make(chan error, 1)
				go func() { _, e := w.Execute(ctx, control, principal); handoff <- e }()
				// Reservation can change immediately. Its caller must not receive
				// control until the already admitted inspection has drained.
				for {
					snapshot, e := w.State(ctx)
					if e != nil {
						t.Fatal(e)
					}
					ready := false
					for _, s := range snapshot.Sessions {
						if s.ID == replacement && s.Control == wantControl {
							ready = true
						}
					}
					if ready {
						break
					}
					select {
					case e := <-handoff:
						t.Fatalf("control returned while browser verification was reading: %v", e)
					case <-ctx.Done():
						t.Fatal("control transition never reserved")
					case <-time.After(5 * time.Millisecond):
					}
				}
				select {
				case e := <-handoff:
					t.Fatalf("control returned before verification drained: %v", e)
				case <-time.After(40 * time.Millisecond):
				}
				close(b.release)
				err = <-verification
				if e := <-handoff; e != nil {
					t.Fatal(e)
				}
			}
			if code(err) != wantError {
				t.Fatalf("verification returned %v, want %s", err, wantError)
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Proposals) != 1 {
				t.Fatalf("missing proposal: %+v", state.Proposals)
			}
			persisted := state.Proposals[0]
			if persisted.Status != "uncertain" {
				t.Fatalf("external evidence changed outcome: %+v", persisted)
			}
		})
	}
}
