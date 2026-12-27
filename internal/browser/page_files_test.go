package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

func TestQueuedFileChunkLossAndOtherTabEviction(t *testing.T) {
	s := &running{}
	queue := make(chan queuedDiagnostic, 1)
	enqueue := func(method string) { s.queueDiagnostic(queue, &rod.Message{Method: method}) }
	enqueue("Network.requestWillBeSent")
	enqueue("Network.dataReceived") // Full queue drops the chunk before the request is processed.
	start := <-queue
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	enqueue("Network.loadingFinished")
	end := <-queue
	partial := domain.FileEvidence{HasBody: true, Delivered: 12, ChunkLossAtStart: start.lostChunks}
	end.confirmBody(&partial)
	if partial.HasBody || d.networkDropped == 0 {
		t.Fatal("dropped chunk became a known body")
	}
	enqueue("Network.requestWillBeSent")
	complete := domain.FileEvidence{HTTP: true, Loader: "load", HasBody: true, Delivered: 17, ChunkLossAtStart: (<-queue).lostChunks}
	enqueue("Network.loadingFinished")
	(<-queue).confirmBody(&complete)
	d.append(domain.DiagnosticEntry{PageID: "a", URL: "https://demo.example/asset", FinishedAt: "done", File: complete}, true)
	for range diagnosticEntries + 1 {
		d.append(domain.DiagnosticEntry{PageID: "b"}, true)
	}
	rows := s.filesForDocument("a", &proto.PageFrame{LoaderID: "load", URL: "https://demo.example"}).Items
	if len(rows) != 1 || rows[0].BodyBytes == nil || *rows[0].BodyBytes != 17 {
		t.Fatal("another tab's evictions invalidated a completed measurement")
	}
}

func TestFileActionsRequireConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource proto.NetworkResourceType
		overflow bool
		err      error
	}{
		{"confirmed", "Media", false, nil},
		{"failed", "Media", false, errors.New("not acknowledged")},
		{"saturated", "Media", true, nil},
		{"saturated placeholder", "Image", true, nil},
		{"confirmed placeholder", "Image", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, err := newLoadingController(&domain.PageLoading{BlockMedia: true, Images: "placeholder"})
			if err != nil {
				t.Fatal(err)
			}
			policy.slots = make(chan struct{}, 1)
			if tc.overflow {
				policy.slots <- struct{}{}
			}
			s := &running{
				loading:        policy,
				pages:          map[string]*pageState{"p": {page: &rod.Page{TargetID: "tab"}}},
				targetSessions: map[proto.TargetSessionID]*coordinatedTarget{"session": {info: &proto.TargetTargetInfo{Type: "page", TargetID: "tab"}}},
			}
			wantMethod, wantOutcome := "Fetch.failRequest", "blocked"
			if tc.resource == "Image" {
				wantMethod, wantOutcome = "Fetch.fulfillRequest", "placeholder"
			}
			s.sendCDP = func(_, method string, _ any) func(context.Context) ([]byte, error) {
				if method != wantMethod {
					t.Errorf("unexpected decision %s", method)
				}
				return func(context.Context) ([]byte, error) { return nil, tc.err }
			}
			queue := make(chan queuedDiagnostic, 2)
			e := &proto.FetchRequestPaused{NetworkID: "request", RequestID: "pause", ResourceType: tc.resource, Request: &proto.NetworkRequest{Method: "GET", URL: "https://demo.example/sample"}}
			s.handleLoadingPause(targetSession{s, "session", t.Context()}, e, queue)
			if !tc.overflow {
				select {
				case policy.slots <- struct{}{}:
				case <-time.After(5 * time.Second):
					t.Fatal("loading decision stalled")
				}
			}
			if len(queue) == 0 {
				t.Fatal("missing interception evidence")
			}
			d := s.diagnosticsLocked()
			entry := domain.DiagnosticEntry{RequestID: "request", PageID: "p", FinishedAt: "done", Failed: tc.resource == "Media"}
			if tc.resource == "Image" {
				entry.Status, entry.Bytes = 200, 45
				entry.File = domain.FileEvidence{HasBody: true, HasTransfer: true, Delivered: 45, Declared: new(int64(45))}
			}
			d.append(entry, true)
			s.diagnosticEvent(<-queue)
			pending := fileRow(d.pages["p"].network.items[0])
			if pending.Outcome != "unconfirmed" || pending.TransferBytes != nil || pending.BodyBytes != nil || pending.DeclaredBytes != nil || pending.Status != 0 {
				t.Fatal("interception without an acknowledgement exposed synthetic traffic")
			}
			if tc.err != nil || tc.overflow {
				if len(queue) != 0 || s.metrics.LoadingErrors != 1 {
					t.Fatal("unconfirmed decision reported as successful")
				}
				return
			}
			if len(queue) != 1 {
				t.Fatal("confirmed action absent")
			}
			s.diagnosticEvent(<-queue)
			got := fileRow(d.pages["p"].network.items[0])
			if got.Outcome != wantOutcome || got.TransferBytes == nil || *got.TransferBytes != 0 {
				t.Fatalf("late acknowledgement lost: %+v", got)
			}
		})
	}
}

func TestPageFilesRedactionKeepsByteTotals(t *testing.T) {
	s := &running{}
	d := s.diagnosticsLocked()
	d.redactor.Add("privatehost")
	credential := strings.Repeat("a", 43)
	url := "https://public.example/cdp/" + credential + "/asset.js"
	all := []string{url, "https://privatehost.example/file.js?hidden"}
	for _, raw := range all {
		e := domain.DiagnosticEntry{PageID: "a", URL: d.redactor.URL(raw), Method: "GET", Type: "Script", Bytes: 555, FinishedAt: "done"}
		e.File = domain.FileEvidence{Loader: "loader", HTTP: true, HasTransfer: true}
		d.append(e, true)
	}
	f := s.filesForDocument("a", &proto.PageFrame{LoaderID: "loader", URL: url})
	raw, _ := json.Marshal(f)
	if strings.Contains(string(raw), credential) || strings.Contains(string(raw), "privatehost") || len(f.Items) != 2 {
		t.Fatalf("expected both requests with protected URLs, got %d", len(f.Items))
	}
	for _, item := range f.Items {
		if item.BlockRule != nil || item.TransferBytes == nil || *item.TransferBytes != 555 {
			t.Fatal("a redacted row lost size or offered a rule")
		}
	}
}

func TestPageFileEvidenceDistinguishesZeroFromUnknown(t *testing.T) {
	entry := domain.DiagnosticEntry{
		Method: "GET", Type: "Script", Status: 200, FinishedAt: "done",
		File: domain.FileEvidence{Cached: true, HasTransfer: true, Declared: new(int64(900))},
	}
	cached := fileRow(entry)
	if cached.Outcome != "cached" || cached.TransferBytes == nil || *cached.TransferBytes != 0 || cached.BodyBytes != nil {
		t.Fatalf("cache metadata used as measured bytes: %+v", cached)
	}
	entry.File.HasBody = true
	entry.File.Delivered = 744
	if f := fileRow(entry); f.BodyBytes == nil || *f.BodyBytes != 744 {
		t.Fatalf("lost a measured body: %+v", f)
	}
	entry.File.HasTransfer = false
	entry.Failed = true
	if f := fileRow(entry); f.Outcome != "failed" || f.TransferBytes != nil || f.BodyBytes != nil {
		t.Fatalf("partial request reported as known: %+v", f)
	}
	entry.Failed = false
	entry.FinishedAt = ""
	if f := fileRow(entry); f.Outcome != "pending" || f.TransferBytes != nil || f.BodyBytes != nil {
		t.Fatalf("unfinished request reported as known: %+v", f)
	}
}
