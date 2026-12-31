package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

func TestPageFilesWhenDecisionAndDiagnosticsQueuesFill(t *testing.T) {
	feed := &eventFeedPeer{events: make(chan *cdp.Event, 1)}
	defer close(feed.events)
	b := rod.New().Context(t.Context()).NoDefaultDevice().Monitor("").ControlURL("").Client(feed)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	events := b.Event()
	loading, err := newLoadingController(&domain.PageLoading{Images: "placeholder", Rules: []domain.ResourceRule{
		{Resource: "image", Action: "allow", Pattern: "https://demo.example/logo"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for range cap(loading.slots) {
		loading.slots <- struct{}{}
	}
	peer := &coordinatorPeer{}
	s := &running{loading: loading, sendCDP: peer.send,
		pages:          map[string]*pageState{"p": {page: &rod.Page{TargetID: "tab"}}},
		targetSessions: map[proto.TargetSessionID]*coordinatedTarget{"session": {info: &proto.TargetTargetInfo{Type: "page", TargetID: "tab"}}},
	}
	queue := make(chan queuedDiagnostic, 2)
	emit := func(event proto.Event) {
		t.Helper()
		raw, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		feed.events <- &cdp.Event{SessionID: "session", Method: event.ProtoEvent(), Params: raw}
		select {
		case m := <-events:
			s.queueDiagnostic(queue, m)
		case <-time.After(3 * time.Second):
			t.Fatal("missing browser event")
		}
	}
	// Both starts are still in the queue when the image is locally fulfilled.
	for _, id := range []proto.NetworkRequestID{"logo", "photo"} {
		emit(&proto.NetworkRequestWillBeSent{RequestID: id, FrameID: "tab", LoaderID: "L", Type: "Image",
			Request: &proto.NetworkRequest{Method: "GET", URL: "https://demo.example/" + string(id)}})
	}
	s.handleLoadingPause(targetSession{s, "session", t.Context()}, &proto.FetchRequestPaused{
		NetworkID: "photo", RequestID: "paused", ResourceType: "Image",
		Request: &proto.NetworkRequest{Method: "GET", URL: "https://demo.example/photo"},
	}, queue)
	if len(peer.calls) != 1 || peer.calls[0] != "Fetch.fulfillRequest" || s.metrics.LoadingErrors != 1 {
		t.Fatal("expected an unacknowledged local placeholder")
	}
	for len(queue) > 0 {
		s.diagnosticEvent(<-queue)
	}
	for _, id := range []proto.NetworkRequestID{"photo", "logo"} {
		emit(&proto.NetworkResponseReceived{RequestID: id, Type: "Image", Response: &proto.NetworkResponse{Status: 200, Headers: proto.NetworkHeaders{"Content-Encoding": gson.New("gzip")}}})
		emit(&proto.NetworkDataReceived{RequestID: id, DataLength: 45})
		for len(queue) > 0 {
			s.diagnosticEvent(<-queue)
		}
		emit(&proto.NetworkLoadingFinished{RequestID: id, EncodedDataLength: 87})
		s.diagnosticEvent(<-queue)
	}
	report := s.filesForDocument("p", &proto.PageFrame{LoaderID: "L", URL: "https://demo.example/"})
	if len(report.Items) != 2 || report.DroppedBefore == 0 {
		t.Fatalf("missing loss evidence: %+v", report)
	}
	for _, file := range report.Items {
		if strings.HasSuffix(file.URL, "/photo") {
			if file.ContentEncoding != "" || file.Outcome != "unconfirmed" || file.Status != 0 || file.TransferBytes != nil || file.BodyBytes != nil || file.DeclaredBytes != nil {
				t.Fatalf("synthetic image counted as network traffic: %+v", file)
			}
		} else if file.ContentEncoding != "gzip" || file.Outcome != "loaded" || file.TransferBytes == nil || *file.TransferBytes != 87 || file.BodyBytes == nil || *file.BodyBytes != 45 {
			t.Fatalf("lost unrelated file evidence: %+v", file)
		}
	}
}

func TestLostFileDecisionsStayBoundedAcrossMissingCompletions(t *testing.T) {
	loading, err := newLoadingController(&domain.PageLoading{Images: "placeholder"})
	if err != nil {
		t.Fatal(err)
	}
	s := &running{loading: loading}
	queue := make(chan queuedDiagnostic, 1)
	start := func() domain.DiagnosticEntry {
		s.queueDiagnostic(queue, &rod.Message{Method: "Network.requestWillBeSent"})
		event := <-queue
		return domain.DiagnosticEntry{PageID: "tab", Method: "GET", Type: "Image", FinishedAt: "done", Status: 200, Bytes: 87,
			File: domain.FileEvidence{DecisionEpoch: event.decisionEpoch, HasTransfer: true}}
	}
	uncertain := start()
	uncertain.RequestID = "0"
	confirmed := start()
	confirmed.File.Decision = domain.LoadingDecision{Action: "placeholder"}
	// Simulate losing the responses as well as the initial markers. A queue
	// reset must not turn the oldest local response into a genuine download.
	for i := range diagnosticEntries + 1 {
		loading.missed.record("tab", strconv.Itoa(i))
	}
	if len(loading.missed.requests) > diagnosticEntries {
		t.Fatal("unbounded fallback storage")
	}
	s.recoverFileDecision(&uncertain)
	if f := fileRow(uncertain); f.Outcome != "unconfirmed" || f.TransferBytes != nil {
		t.Fatalf("evicted marker became measured bytes: %+v", f)
	}
	s.recoverFileDecision(&confirmed)
	if f := fileRow(confirmed); f.Outcome != "placeholder" || f.TransferBytes == nil || *f.TransferBytes != 0 {
		t.Fatalf("lost a confirmed action: %+v", f)
	}
	later := start()
	later.RequestID = "other"
	s.recoverFileDecision(&later)
	if f := fileRow(later); f.Outcome != "loaded" || f.TransferBytes == nil || *f.TransferBytes != 87 {
		t.Fatalf("later request lost its measured transfer: %+v", f)
	}
}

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

func TestPageFileContentEncodingIsBoundedAndUnavailableIsNotIdentity(t *testing.T) {
	for _, test := range []struct{ value, want string }{
		{"gzip", "gzip"}, {" BR ", "br"}, {"deflate", "deflate"}, {"zstd", "zstd"}, {"identity", "identity"},
		{"gzip, br", "unknown"}, {"private-token", "unknown"}, {"", "unknown"},
	} {
		headers := proto.NetworkHeaders{"cOnTeNt-EnCoDiNg": gson.New(test.value), "Set-Cookie": gson.New("secret")}
		if got := responseContentEncoding(headers); got != test.want {
			t.Fatalf("encoding %q: %q", test.value, got)
		}
	}
	if got := responseContentEncoding(nil); got != "identity" {
		t.Fatal(got)
	}
	if got := responseContentEncoding(proto.NetworkHeaders{"Content-Encoding": gson.New("gzip"), "content-encoding": gson.New("br")}); got != "unknown" {
		t.Fatal(got)
	}
	for _, test := range []struct {
		name   string
		file   domain.FileEvidence
		failed bool
		want   string
	}{
		{name: "unavailable"},
		{name: "observed identity", file: domain.FileEvidence{ContentEncoding: "identity"}, want: "identity"},
		{name: "cached", file: domain.FileEvidence{ContentEncoding: "gzip", Cached: true}},
		{name: "service worker", file: domain.FileEvidence{ContentEncoding: "gzip", ServiceWorker: true}},
		{name: "blocked", file: domain.FileEvidence{ContentEncoding: "gzip", Decision: domain.LoadingDecision{Action: "block"}}},
		{name: "placeholder", file: domain.FileEvidence{ContentEncoding: "gzip", Decision: domain.LoadingDecision{Action: "placeholder"}}},
		{name: "failed", file: domain.FileEvidence{ContentEncoding: "gzip"}, failed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := fileRow(domain.DiagnosticEntry{Status: 200, FinishedAt: "done", File: test.file, Failed: test.failed})
			if row.ContentEncoding != test.want {
				t.Fatalf("row: %+v", row)
			}
		})
	}
}
