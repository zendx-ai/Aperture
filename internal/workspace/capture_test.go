package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

type captureFixture struct {
	*fakeBrowser
	exports   atomic.Int32
	entered   chan struct{}
	resume    chan struct{}
	infoCalls atomic.Int32
}

func (b *captureFixture) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	b.infoCalls.Add(1)
	return b.fakeBrowser.Info(ctx, id)
}

func (b *captureFixture) CaptureEvidence(ctx context.Context, id string, export bool) (*domain.ResponseEvidence, error) {
	result := &domain.ResponseEvidence{Stats: domain.CaptureStats{SessionID: id, Requests: 1, Enabled: true}}
	if !export {
		return result, nil
	}
	b.exports.Add(1)
	if b.entered != nil {
		close(b.entered)
		select {
		case <-b.resume:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	body := []byte("synthetic-example-body")
	sum := sha256.Sum256(body)
	key := hex.EncodeToString(sum[:])
	result.Records = []domain.CaptureRecord{{PageID: "page-1", RequestID: "1", Method: "GET", URL: "https://example.test/article", Resource: "document", Status: 200, MIMEType: "text/plain", State: "complete", Representation: "decoded_text", StoredBytes: int64(len(body)), SHA256: key}}
	result.Bodies = map[string][]byte{key: body}
	return result, nil
}

func openCaptureFixture(t *testing.T) (*workspace.Workspace, *captureFixture, *domain.Session, *domain.Lease) {
	t.Helper()
	b := &captureFixture{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	start := domain.Command{Type: "session.quick", Capture: &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents", Variant: "test"}}
	if _, err := w.Execute(t.Context(), start, agent); code(err) != "validation_error" || len(b.launches) != 0 {
		t.Fatalf("unscoped capture started: %v", err)
	}
	start.AllowedOrigins = &[]string{"https://example.test"}
	data := run(t, w, start, agent).Data
	if data.Session.Capture == nil || len(b.launches) != 1 || b.launches[0].Capture == nil || b.launches[0].Capture.MaxBodyBytesPerResponse != 1<<20 {
		t.Fatal("session or browser is missing the approved capture policy")
	}
	return w, b, data.Session, data.Lease
}

func TestCaptureExportLookupAndDeletion(t *testing.T) {
	w, b, session, lease := openCaptureFixture(t)
	stats := run(t, w, domain.Command{Type: "session.capture.stats", SessionID: session.ID, OmitState: true}, agent).Data.CaptureStats
	if stats == nil || stats.Requests != 1 || b.exports.Load() != 0 {
		t.Fatalf("stats initiated a body read: %+v", stats)
	}
	export := domain.Command{Type: "session.capture.export", RequestID: "public-evidence", SessionID: session.ID, Lease: lease, OmitState: true}
	if _, err := w.Execute(t.Context(), export, domain.Principal{Kind: "agent", ID: "other"}); err == nil || b.exports.Load() != 0 {
		t.Fatalf("export without control: %v", err)
	}
	first := run(t, w, export, agent).Data
	if first.Artifact == nil || first.CaptureSummary == nil || first.CaptureSummary.Complete != 1 || first.OperationID == "" || first.Artifact.Kind != domain.CaptureArtifactKind || first.Artifact.Owner.ID != session.ID {
		t.Fatalf("export result: %+v", first)
	}
	replay := run(t, w, export, agent).Data
	if replay.Artifact.ID != first.Artifact.ID || replay.OperationID != first.OperationID || replay.CaptureSummary.Complete != 1 || b.exports.Load() != 1 {
		t.Fatal("export replay regenerated evidence")
	}
	a := first.Artifact
	if authority, err := w.ArtifactAuthority(a.ID); err != nil || authority != domain.AuthorityAdmin {
		t.Fatalf("artifact authority: %v %v", authority, err)
	}
	path, _, mime, err := w.ArtifactFile(a.ID)
	if err != nil || mime != "application/gzip" {
		t.Fatalf("artifact: %v %v", mime, err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("capture permissions: %v %v", info, err)
	}
	state, err := w.State(t.Context())
	public, _ := json.Marshal(state)
	if err != nil || strings.Contains(string(public), "synthetic-example-body") || strings.Contains(string(public), "/article") || strings.Contains(string(public), "bodyBase64") || strings.Contains(string(public), path) {
		t.Fatal("leaked private capture content")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID, Lease: lease}, agent)
	// An unrelated live session must not be contacted by a raw offline lookup.
	run(t, w, domain.Command{Type: "session.quick"}, agent)
	n := b.infoCalls.Load()
	query := domain.CaptureLookup{Method: "GET", URL: "https://example.test/article", Resource: "document", Variant: "test"}
	lookup := domain.Command{Type: "capture.lookup", ArtifactID: a.ID, Input: raw(query)}
	hit := run(t, w, lookup, agent)
	if hit.Data.CapturedResponse == nil || hit.Data.CapturedResponse.BodyBase64 != base64.StdEncoding.EncodeToString([]byte("synthetic-example-body")) || hit.State != nil || b.infoCalls.Load() != n {
		t.Fatal("offline lookup changed the workspace or lost response bytes")
	}
	query.Variant = "different"
	lookup.Input = raw(query)
	if _, err := w.Execute(t.Context(), lookup, agent); code(err) != "cache_miss" || b.infoCalls.Load() != n || b.exports.Load() != 1 {
		t.Fatalf("miss reached browser or failed to report a miss: %v", err)
	}
	run(t, w, domain.Command{Type: "artifact.delete", ArtifactID: a.ID}, agent)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("archive not removed")
	}
	if _, err = w.Execute(t.Context(), lookup, agent); code(err) != "artifact_not_found" {
		t.Fatalf("deleted evidence remained readable: %v", err)
	}
}

func TestCaptureExportRevokedBeforeCommit(t *testing.T) {
	w, b, session, lease := openCaptureFixture(t)
	b.entered = make(chan struct{})
	b.resume = make(chan struct{})
	done := make(chan error, 1)
	cmd := domain.Command{Type: "session.capture.export", SessionID: session.ID, RequestID: "capture-revoked", Lease: lease, OmitState: true}
	go func() { _, err := w.Execute(t.Context(), cmd, agent); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("did not attempt the export: %v", err)
	case <-b.entered:
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: session.ID, OmitState: true}, human)
	close(b.resume)
	if err := <-done; err == nil {
		t.Fatal("revoked export published")
	}
	cmd.Lease = nil
	if _, err := w.Execute(t.Context(), cmd, human); code(err) != "capture_expired" {
		t.Fatalf("new controller exported prior responses: %v", err)
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Artifacts) != 0 {
		t.Fatal("stale export left an artifact")
	}
}

func TestCaptureBudgetSpansRetainedExports(t *testing.T) {
	b := &captureFixture{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := domain.Command{Type: "session.quick", AllowedOrigins: &[]string{"https://example.test"}, Capture: &domain.CapturePolicy{Enabled: true, CaptureBodies: "all", MaxTotalBytes: int64(len("synthetic-example-body"))}}
	data := run(t, w, start, agent).Data
	c := domain.Command{Type: "session.capture.export", SessionID: data.Session.ID, RequestID: "first", Lease: data.Lease, OmitState: true}
	a := run(t, w, c, agent).Data.Artifact
	c.RequestID = "second"
	if _, err := w.Execute(t.Context(), c, agent); code(err) != "capture_quota" {
		t.Fatalf("second retained export exceeded session quota: %v", err)
	}
	run(t, w, domain.Command{Type: "artifact.delete", ArtifactID: a.ID}, agent)
	if next := run(t, w, c, agent).Data.Artifact; next == nil || next.ID == a.ID {
		t.Fatal("explicit deletion did not free the budget")
	}
}

func seedCaptureQuota(t *testing.T, dir string) domain.Artifact {
	t.Helper()
	seed, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	previous := domain.Artifact{ID: "earlier-export", Kind: domain.CaptureArtifactKind, Bytes: domain.CaptureWorkspaceLimit, Owner: &domain.ArtifactOwner{Kind: "session", ID: "previous-session"}}
	if err := db.Set("artifact", previous.ID, previous, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return previous
}

func TestCaptureWorkspaceQuotaRetainsPriorEvidence(t *testing.T) {
	// Seed the stored byte accounting without creating a 256 MiB test file.
	dir := t.TempDir()
	previous := seedCaptureQuota(t, dir)
	w, err := workspace.New(dir, &captureFixture{fakeBrowser: newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick", AllowedOrigins: &[]string{"https://example.test"}, Capture: &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents"}}, agent).Data
	export := domain.Command{Type: "session.capture.export", SessionID: start.Session.ID, Lease: start.Lease, RequestID: "full-workspace", OmitState: true}
	if _, err := w.Execute(t.Context(), export, agent); code(err) != "capture_quota" {
		t.Fatalf("workspace limit not enforced: %v", err)
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Artifacts) != 1 || state.Artifacts[0].ID != previous.ID {
		t.Fatal("refusal changed retained evidence")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "artifacts")); err != nil || len(entries) != 0 {
		t.Fatalf("quota failure left a staged file: %v %v", entries, err)
	}
	run(t, w, domain.Command{Type: "artifact.delete", ArtifactID: previous.ID}, agent)
	if result := run(t, w, export, agent); result.Data.Artifact == nil {
		t.Fatal("explicit deletion did not free workspace quota")
	}
}

func TestProxyCaptureRejectsPrivateManifestFields(t *testing.T) {
	b := newArchiveBrowser()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	const user, pass = "synthetic-proxy-user", "fixture-password"
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Archive", "proxyLine": "http://" + user + ":" + pass + "@proxy.test:8123", "startUrl": "about:blank"})}, human).Data.Profile
	for _, tc := range []struct{ label, origin string }{
		{pass, "https://example.test"},
		{base64.RawURLEncoding.EncodeToString([]byte(user + ":" + pass)), "https://example.test"},
		{"public", "https://" + user + ".example.test"},
		{"public", "http://proxy.test:8123"},
	} {
		policy := &domain.CapturePolicy{Enabled: true, Variant: tc.label}
		origins := []string{"https://example.test"}
		if tc.origin != origins[0] {
			origins = append(origins, tc.origin)
		}
		config := taskConfig(profile.ID)
		config.Capture, config.AllowedOrigins = policy, origins
		for _, cmd := range []domain.Command{
			{Type: "task.save", RequestID: "test", Input: raw(map[string]any{"name": "Archive", "config": config})},
			{Type: "session.start", ProfileID: profile.ID, Capture: policy, AllowedOrigins: &origins},
		} {
			_, err = w.Execute(t.Context(), cmd, human)
			if code(err) != "validation_error" || strings.Contains(err.Error(), user) || strings.Contains(err.Error(), pass) {
				t.Errorf("%s allowed private metadata or returned a sensitive error, code %q", cmd.Type, code(err))
			}
		}
	}
	if len(b.launches) != 0 {
		t.Fatal("private metadata reached a launch")
	}
}
