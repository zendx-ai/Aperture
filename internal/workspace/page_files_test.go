package workspace_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type snapshotFilesBrowser struct {
	*fakeBrowser
	snapshot func() *domain.PageFiles
}

func (b *snapshotFilesBrowser) PageFiles(context.Context, string, string) (*domain.PageFiles, error) {
	return b.snapshot(), nil
}

func fileTestWorkspace(t *testing.T, snapshot func() *domain.PageFiles) (*workspace.Workspace, domain.Command) {
	t.Helper()
	w, err := workspace.New(t.TempDir(), &snapshotFilesBrowser{newFake(), snapshot})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	session := run(t, w, domain.Command{Type: "session.quick"}, agent).Data.Session
	return w, domain.Command{Type: "session.files", SessionID: session.ID, OmitState: true}
}

func TestPageFileAccountingAcrossDisplayLimit(t *testing.T) {
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		return &domain.PageFiles{DroppedBefore: 4, Items: []domain.PageFile{
			{ID: 1, URL: "asset-loaded", Resource: "script", Outcome: "loaded", TransferBytes: new(int64(17)), BodyBytes: new(int64(25))},
			{ID: 2, URL: "asset-blocked", Resource: "script", Outcome: "blocked", TransferBytes: new(int64(0))},
			{ID: 3, URL: "asset-placeholder", Resource: "image", Outcome: "placeholder", TransferBytes: new(int64(0))},
			{ID: 4, URL: "asset-cache", Resource: "image", Outcome: "cached", TransferBytes: new(int64(0)), BodyBytes: new(int64(40))},
			{ID: 5, URL: "asset-failed", Resource: "fetch", Outcome: "failed", DeclaredBytes: new(int64(99))},
			{ID: 6, URL: "asset-local-pending", Resource: "fetch", Outcome: "unconfirmed", InFlight: true},
			{ID: 7, URL: "other", Resource: "other", Outcome: "loaded", TransferBytes: new(int64(100))},
		}}
	})
	read.Find, read.Limit = "ASSET", new(1)
	got := run(t, w, read, agent).Data.Files
	if got.Total != 7 || got.Matched != 6 || !got.Truncated || len(got.Items) != 1 || got.Items[0].ID != 1 || got.Wait != nil {
		t.Fatalf("incorrect result window: %+v", got)
	}
	if got.KnownTransferBytes != 17 || got.UnknownTransfers != 2 || got.DroppedBefore != 4 {
		t.Fatalf("incorrect legacy transfer fields: %+v", got)
	}
	want := domain.TransferTotals{
		Encoded:      domain.EncodedTransferTotals{KnownBytes: 17, KnownCount: 4, PendingCount: 1, UnknownFinishedCount: 1},
		Decoded:      domain.DecodedTransferTotals{MeasuredBytes: 65, MeasuredCount: 2, UnknownCount: 4},
		BlockedCount: 1, PlaceholderCount: 1, CacheCount: 1, FailedCount: 1,
	}
	if got.Totals != want {
		t.Fatalf("totals got %+v, want %+v", got.Totals, want)
	}
	if got.TotalEncodedBytes != (domain.TotalEncodedBytes{Known: 17, LowerBound: 17, Pending: 1, Unknown: 1, Complete: false}) {
		t.Fatalf("totalEncodedBytes contract = %+v", got.TotalEncodedBytes)
	}
	image := got.ByResource["image"]
	script := got.ByResource["script"]
	if len(got.ByResource) != 3 || image.Encoded.KnownCount != 2 || image.Decoded.MeasuredBytes != 40 || image.Encoded.Complete ||
		script.Encoded.KnownBytes != 17 || script.BlockedCount != 1 || script.Encoded.Complete {
		t.Fatalf("incomplete resource totals: %+v", got.ByResource)
	}
}

func TestPageFilesWaitRequiresStableUnfilteredSnapshot(t *testing.T) {
	calls := 0
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		calls++
		extra := domain.PageFile{ID: 2, URL: "unmatched", Resource: "fetch", Outcome: "pending"}
		if calls >= 3 {
			extra.Outcome = "failed"
		}
		return &domain.PageFiles{PageID: "tab", Items: []domain.PageFile{
			{ID: 1, URL: "matched-script", Resource: "script", Outcome: "loaded", TransferBytes: new(int64(22))},
			extra,
		}}
	})
	read.Find, read.TimeoutMS = "matched-script", new(2000)
	got := run(t, w, read, agent).Data.Files
	if calls < 4 || got.Wait == nil || !got.Wait.Settled || got.Wait.TimedOut || got.Truncated || !got.Totals.Encoded.Complete || got.Totals.Encoded.KnownBytes != 22 {
		t.Fatalf("wait sampled %d times and returned %+v", calls, got)
	}
}

func TestPageFilesWaitTimeoutRetainsUnknownEvidence(t *testing.T) {
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		return &domain.PageFiles{PageID: "tab", Items: []domain.PageFile{
			{URL: "loading", Resource: "fetch", Outcome: "unconfirmed", InFlight: true},
		}}
	})
	read.TimeoutMS = new(20)
	got := run(t, w, read, agent).Data.Files
	if got.Wait == nil || !got.Wait.TimedOut || got.Wait.Settled || got.Totals.Encoded.Complete || got.Totals.Encoded.PendingCount != 1 || got.Totals.Encoded.UnknownFinishedCount != 0 {
		t.Fatalf("timeout overstated evidence: %+v", got)
	}
}

func TestPageFilesWaitRejectsSameURLReload(t *testing.T) {
	calls := 0
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		calls++
		loader := "first"
		if calls > 1 {
			loader = "second"
		}
		return &domain.PageFiles{PageID: "tab", Revision: 1, URL: "https://site.invalid/", DocumentLoader: loader}
	})
	read.TimeoutMS = new(1500)
	got, err := w.Execute(t.Context(), read, agent)
	if code(err) != "stale_observation" || got.Data.Files != nil {
		t.Fatalf("wait crossed a reload: %v, %+v", err, got.Data.Files)
	}
}

func TestPageFilesWaitReleasesQueueAndRechecksControl(t *testing.T) {
	entered := make(chan struct{}, 1)
	var calls atomic.Int32
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
		}
		return &domain.PageFiles{PageID: "tab", Items: []domain.PageFile{{Outcome: "pending"}}}
	})
	read.TimeoutMS = new(10000)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := w.Execute(ctx, read, agent); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("file inspection failed to start")
	}
	immediate := read
	immediate.TimeoutMS = nil
	if reply, err := w.Execute(ctx, immediate, agent); err != nil || reply.Data.Files == nil || reply.Data.Files.Wait != nil {
		t.Fatalf("single read could not run during the wait: %v", err)
	}
	_, err := w.Execute(ctx, domain.Command{Type: "session.takeover", SessionID: read.SessionID, OmitState: true}, human)
	if err != nil {
		t.Fatalf("control change failed during wait: %v", err)
	}
	select {
	case err := <-done:
		if code(err) != "stale_observation" {
			t.Fatalf("wait accepted the control change: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("file wait did not release the session queue")
	}
}

func TestPageFilesWaitHonorsCancellation(t *testing.T) {
	entered := make(chan struct{}, 1)
	w, read := fileTestWorkspace(t, func() *domain.PageFiles {
		select {
		case entered <- struct{}{}:
		default:
		}
		return &domain.PageFiles{PageID: "tab", Items: []domain.PageFile{{Outcome: "pending"}}}
	})
	read.TimeoutMS = new(10000)
	ctx, limit := context.WithTimeout(t.Context(), 2*time.Second)
	defer limit()
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := w.Execute(wait, read, agent); done <- err }()
	select {
	case <-entered:
		cancel()
	case <-ctx.Done():
		t.Fatal("file inspection failed to start")
	}
	select {
	case err := <-done:
		if code(err) != "action_cancelled" {
			t.Fatalf("cancelled file wait returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal("file wait ignored cancellation")
	}
}

func TestPageFilesContentEncodingTotalsCoverMatchesBeforeLimit(t *testing.T) {
	for _, dropped := range []int64{0, 2} {
		w, read := fileTestWorkspace(t, func() *domain.PageFiles {
			return &domain.PageFiles{DroppedEvents: dropped, Items: []domain.PageFile{
				{URL: "match-a", Status: 200, ContentKind: "html", Outcome: "loaded", ContentEncoding: "gzip", TransferBytes: new(int64(20)), BodyBytes: new(int64(100))},
				{URL: "match-b", Status: 200, ContentKind: "json", Outcome: "loaded", ContentEncoding: "gzip", TransferBytes: new(int64(10)), BodyBytes: new(int64(50))},
				{URL: "match-c", Outcome: "loaded", ContentEncoding: "identity", TransferBytes: new(int64(5))},
				{URL: "match-d", Outcome: "failed"},
				{URL: "other", Outcome: "loaded", ContentEncoding: "br", TransferBytes: new(int64(999))},
			}}
		})
		read.Find, read.Limit = "match", new(1)
		got := run(t, w, read, agent).Data.Files
		gzip := got.ByContentEncoding["gzip"]
		if got.ByContentKind["json"].Encoded.KnownBytes != 10 || got.ByContentKind["html"].Decoded.MeasuredBytes != 100 ||
			got.ByHTTPStatus["200"].Encoded.KnownCount != 2 || got.ByHTTPStatus["200"].Encoded.Complete != (dropped == 0) {
			t.Fatal("content or status groups lost a matching row or evidence gap")
		}
		if len(got.ByContentEncoding) != 3 || gzip.Encoded.KnownBytes != 30 || gzip.Encoded.KnownCount != 2 || gzip.Decoded.MeasuredBytes != 150 || gzip.Encoded.Complete != (dropped == 0) || !got.Truncated || got.Matched != 4 {
			t.Fatalf("snapshot: %+v", got)
		}
		unknown := got.ByContentEncoding["unknown"]
		if unknown.FailedCount != 1 || unknown.Encoded.UnknownFinishedCount != 1 || unknown.Encoded.Complete {
			t.Fatalf("unknown: %+v", unknown)
		}
	}
}
