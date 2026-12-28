package workspace_test

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type readOnlyIdentityRuntime struct {
	*fakeBrowser
	refreshes atomic.Int32
}

func (b *readOnlyIdentityRuntime) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	b.refreshes.Add(1)
	return b.fakeBrowser.Info(ctx, id)
}

func (b *readOnlyIdentityRuntime) Identity(ctx context.Context, id string) (domain.IdentityReport, error) {
	return domain.IdentityReport{SessionID: id, ActualEngine: "observed"}, nil
}

func TestIdentityReadSkipsLiveRefreshAndKeepsControl(t *testing.T) {
	b := &readOnlyIdentityRuntime{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	opened := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	run(t, w, domain.Command{Type: "session.quick"}, human)
	before := b.refreshes.Load()
	for _, p := range []domain.Principal{human, {Kind: "agent", ID: "independent-viewer", CredentialID: "observer"}} {
		for _, omit := range []bool{false, true} {
			report := run(t, w, domain.Command{Type: "profile.identity", ProfileID: opened.Session.ProfileID, OmitState: omit}, p)
			if report.Data.Identity == nil || report.Data.Identity.ActualEngine != "observed" || (report.State == nil) != omit {
				t.Fatal("missing identity or incorrect state envelope")
			}
			if b.refreshes.Load() != before {
				t.Fatalf("read refreshed %d live windows, which can change geometry", b.refreshes.Load()-before)
			}
			if report.State != nil {
				for _, s := range report.State.Sessions {
					if s.ID == opened.Session.ID && (s.Generation != opened.Lease.Generation || !reflect.DeepEqual(s.Owner, opened.Session.Owner) || s.Control != "agent") {
						t.Fatal("report changed session control")
					}
				}
			}
		}
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: opened.Session.ID, Lease: opened.Lease}, agent)
}
