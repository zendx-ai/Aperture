package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestRealPublicResponseCapture(t *testing.T) {
	requireNativeChrome(t)
	const (
		id         = "capture-public"
		secret     = "fixture-secret-marker"
		cookie     = "fixture-cookie-marker"
		auth       = "fixture-auth-marker"
		publicJSON = `{"name":"public"}`
	)
	// URL paths and credentials here are synthetic. Chrome's configured proxy
	// disables its implicit loopback exception. This fixture answers both local
	// origins directly and never forwards requests, including background traffic.
	const excluded = "http://127.0.0.1:18081"
	var (
		mu         sync.Mutex
		requests   = make(map[string]int)
		firstAuth  string
		lastCookie string
		done       = make(chan struct{}, 1)
	)
	document := fmt.Sprintf(`<!doctype html><title>Public response</title><script>
async function fixture() {
  for (const p of ["/public", "/duplicate", "/budget", "/large", "/secret", "/%s", "/query?%s", "/private", "/redirect", "/set-cookie", "/cookie"]) {
    await (await fetch(p)).text();
  }
  await (await fetch("/auth", {headers:{Authorization:"Bearer %s"}})).text();
  await (await fetch("%s/excluded")).text();
  await fetch("/done");
}
fixture();
</script>`, secret, secret, auth, excluded)
	var origin string
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Scheme != "http" || ("http://"+r.URL.Host != origin && "http://"+r.URL.Host != excluded) {
			http.Error(w, "synthetic proxy denies forwarding", http.StatusForbidden)
			return
		}
		mu.Lock()
		requests[r.URL.Path]++
		if r.URL.Path == "/auth" {
			firstAuth = r.Header.Get("Authorization")
		}
		if r.URL.Path == "/cookie" {
			lastCookie = r.Header.Get("Cookie")
		}
		mu.Unlock()
		w.Header().Set("Cache-Control", "public, max-age=600")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, document)
		case "/html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, publicCaptureHTML)
		case "/public", "/duplicate", "/query":
			io.WriteString(w, publicJSON)
		case "/budget":
			io.WriteString(w, `"`+strings.Repeat("b", 830)+`"`)
		case "/large":
			io.WriteString(w, `"`+strings.Repeat("a", 850)+`"`)
		case "/secret", "/" + secret:
			io.WriteString(w, `"`+secret+`"`)
		case "/private":
			w.Header().Set("Cache-Control", "public, private")
			io.WriteString(w, `"private fixture"`)
		case "/redirect":
			w.Header().Set("Location", "/redirected")
			w.WriteHeader(http.StatusFound)
		case "/redirected":
			io.WriteString(w, `"redirect fixture"`)
		case "/set-cookie":
			w.Header().Set("Set-Cookie", "fixture="+cookie+"; Path=/cookie")
			io.WriteString(w, `"sets a fixture cookie"`)
		case "/cookie":
			io.WriteString(w, `"`+cookie+`"`)
		case "/auth":
			io.WriteString(w, `"`+auth+`"`)
		case "/excluded":
			w.Header().Set("Access-Control-Allow-Origin", "*")
			io.WriteString(w, `"excluded fixture"`)
		case "/done":
			w.WriteHeader(http.StatusNoContent)
			select {
			case done <- struct{}{}:
			default:
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	origin = "http://" + proxy.Listener.Addr().String()
	proxy.Start()
	defer proxy.Close()

	const perBody = 840
	if len(document)+len(publicJSON) > perBody {
		t.Fatalf("fixture does not cross the intended budget: document bytes=%d", len(document))
	}
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{
		ID: "capture-public-profile", Engine: "chromium", Locale: "en-US", Timezone: "UTC",
		Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: "about:blank",
	}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{origin}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "all", MaxBodyBytesPerResponse: perBody, MaxTotalBytes: perBody}
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: origin + "/html"}); err != nil {
		t.Fatal(err)
	}
	waitForCaptureDiagnostic(t, ctx, r, id, origin+"/html")
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: origin}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("synthetic fixture did not finish; requests: %v", requests)
	}
	// Wait for the asynchronous diagnostic worker and register the marker after
	// the requests to exercise redaction again at the export boundary.
	waitForCaptureDiagnostic(t, ctx, r, id, origin+"/done")
	r.RememberDiagnosticSecrets(id, secret)
	stats, err := r.CaptureEvidence(ctx, id, false)
	if err != nil || !stats.Stats.Enabled || stats.Stats.Requests < 13 || !stats.Stats.Totals.Encoded.Complete ||
		len(stats.Stats.ByPage) != 2 || stats.Stats.ByResource["fetch"].Encoded.KnownCount < 10 ||
		len(stats.Records) != 0 || len(stats.Bodies) != 0 {
		t.Fatalf("stats-only capture: %+v, %v", stats, err)
	}

	got, err := r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	records := make(map[string]domain.CaptureRecord)
	for _, record := range got.Records {
		records[record.URL] = record
	}
	for path, want := range map[string]struct{ state, reason string }{
		"/":           {"skipped_by_policy", "redacted_content"},
		"/public":     {"complete", ""},
		"/duplicate":  {"complete", ""},
		"/large":      {"truncated", "response_limit"},
		"/budget":     {"truncated", "total_limit"},
		"/secret":     {"skipped_by_policy", "redacted_content"},
		"/private":    {"skipped_by_policy", "public_response_unconfirmed"},
		"/redirected": {"skipped_by_policy", "redirect"},
		"/set-cookie": {"skipped_by_policy", "public_response_unconfirmed"},
		"/cookie":     {"skipped_by_policy", "public_response_unconfirmed"},
		"/auth":       {"skipped_by_policy", "public_response_unconfirmed"},
	} {
		record := records[origin+path]
		if record.State != want.state || record.Reason != want.reason {
			t.Errorf("%s: got %+v, want %s/%s", path, record, want.state, want.reason)
		}
	}
	first, second := records[origin+"/public"], records[origin+"/duplicate"]
	if first.SHA256 == "" || first.SHA256 != second.SHA256 || first.StoredBytes != int64(len(publicJSON)) ||
		first.MIMEType != "application/json" || (first.Representation != "decoded_text" && first.Representation != "bytes") ||
		string(got.Bodies[first.SHA256]) != publicJSON {
		t.Errorf("public JSON and deduplication: %+v, %+v", first, second)
	}
	serialized, err := json.Marshal(got.Records)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{secret, cookie, auth, "/query", "/excluded"} {
		if strings.Contains(string(serialized), marker) {
			t.Errorf("capture records expose a fixture marker or excluded address %q", marker)
		}
	}
	mu.Lock()
	for _, path := range []string{"/", "/public", "/duplicate", "/large", "/excluded", "/auth", "/cookie"} {
		if requests[path] != 1 {
			t.Errorf("%s made %d upstream requests", path, requests[path])
		}
	}
	if firstAuth != "Bearer "+auth || lastCookie != "fixture="+cookie {
		t.Error("synthetic authorization and cookie flags did not reach the fixture")
	}
	mu.Unlock()

	html := records[origin+"/html"]
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	if html.State != "complete" || html.MIMEType != "text/html" || string(got.Bodies[html.SHA256]) != publicCaptureHTML {
		t.Fatalf("historical public HTML: %+v, proof=%+v", html, captureTestProof(s, html))
	}

	// Evict Chrome's body buffer independently of Aperture's diagnostic
	// history. The export must report missing bytes without an upstream retry.
	target := proto.TargetSessionID(captureTestProof(s, records[origin+"/public"]).TargetSession)
	if target == "" {
		t.Fatal("missing original target for test body eviction")
	}
	if err := (proto.NetworkDisable{}).Call(targetSession{s, target, ctx}); err != nil {
		t.Fatal(err)
	}
	got, err = r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	var evicted domain.CaptureRecord
	for _, record := range got.Records {
		if record.URL == origin+"/public" {
			evicted = record
		}
	}
	if evicted.State != "body_unavailable" || evicted.SHA256 != "" {
		t.Fatalf("evicted bytes: %+v", evicted)
	}
	s.diagnosticNetworkDrops.Add(1)
	got, err = r.CaptureEvidence(ctx, id, true)
	if err != nil || got.Stats.DroppedBefore == 0 || got.Stats.Totals.Encoded.Complete || len(got.Bodies) != 0 {
		t.Fatalf("capture after authoritative network loss: %+v, %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests["/public"] != 1 || requests["/html"] != 1 {
		t.Fatal("export retried an upstream request")
	}
}

const publicCaptureHTML = "<!doctype html><title>Plain fixture</title><h1>Public HTML</h1>"

func captureTestProof(s *running, record domain.CaptureRecord) domain.FileCaptureEvidence {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	for _, page := range s.diagnostics.pages {
		for _, row := range page.network.items {
			if fmt.Sprint(row.ID) == record.RequestID && row.File.Capture != nil {
				return *row.File.Capture
			}
		}
	}
	return domain.FileCaptureEvidence{}
}

func waitForCaptureDiagnostic(t *testing.T, ctx context.Context, r *Runtime, id, address string) {
	t.Helper()
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	for {
		rows, err := r.Network(ctx, id, domain.DiagnosticQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows.Items {
			if row.URL == address && row.FinishedAt != "" {
				return
			}
		}
		select {
		case <-timer.C:
		case <-ctx.Done():
			t.Fatalf("missing terminal diagnostic for %s", address)
		}
	}
}

func TestCaptureStatsIncludeDropsAndUnscopedHTTPRows(t *testing.T) {
	const id = "capture-stats"
	s := &running{}
	r := &Runtime{sessions: map[string]*running{id: s}}
	d := s.diagnosticsLocked()
	for i := range diagnosticEntries + 1 {
		d.append(domain.DiagnosticEntry{
			PageID: "page-one", URL: "http://example.test", Type: "Document", FinishedAt: now(), Bytes: int64(i),
			File: domain.FileEvidence{HTTP: true, HasTransfer: true},
		}, true)
	}
	d.append(domain.DiagnosticEntry{
		PageID: "page-two", URL: "https://example.test/other", Type: "Fetch",
		File: domain.FileEvidence{HTTP: true},
	}, true)
	d.append(domain.DiagnosticEntry{PageID: "page-two", URL: "blob:synthetic", Type: "Fetch"}, true)
	s.diagnosticNetworkDrops.Add(2)
	got, err := r.CaptureEvidence(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	stats := got.Stats
	if stats.Enabled || len(got.Records) != 0 || len(got.Bodies) != 0 || stats.Requests != diagnosticEntries+1 ||
		stats.DroppedBefore != d.next || stats.Totals.Encoded.KnownCount != diagnosticEntries ||
		stats.Totals.Encoded.PendingCount != 1 || stats.Totals.Encoded.Complete ||
		stats.ByPage["page-one"].Encoded.KnownCount != diagnosticEntries || stats.ByPage["page-one"].Encoded.Complete ||
		stats.ByResource["document"].Encoded.KnownBytes != diagnosticEntries*(diagnosticEntries+1)/2 ||
		stats.ByResource["fetch"].Encoded.PendingCount != 1 {
		t.Fatalf("retained transfer stats: %+v", stats)
	}
}

func TestCaptureExportRequiresExplicitOriginsAndCapsRecords(t *testing.T) {
	const (
		id     = "capture-gates"
		origin = "https://public.test"
	)
	s := &running{input: domain.RuntimeLaunch{Capture: &domain.CapturePolicy{Enabled: true}}}
	r := &Runtime{sessions: map[string]*running{id: s}}
	d := s.diagnosticsLocked()
	for i := range domain.CaptureRecordLimit + 2 {
		d.append(domain.DiagnosticEntry{
			PageID: fmt.Sprintf("page-%d", i%2), URL: fmt.Sprintf("%s/fixture/%d", origin, i), Method: "GET",
			Type: "Document", Status: 200, FinishedAt: now(),
			File: domain.FileEvidence{HTTP: true, Capture: &domain.FileCaptureEvidence{Candidate: true, MIME: "text/html"}},
		}, true)
	}
	off, err := r.CaptureEvidence(t.Context(), id, true)
	if err != nil || off.Stats.Enabled || len(off.Records) != 0 || off.Stats.Requests != domain.CaptureRecordLimit+2 {
		t.Fatalf("without explicit allowed origins: %+v, %v", off, err)
	}
	s.input.AllowedOrigins = []string{origin}
	got, err := r.CaptureEvidence(t.Context(), id, true)
	if err != nil || !got.Stats.Enabled || len(got.Records) != domain.CaptureRecordLimit ||
		got.Stats.Requests != domain.CaptureRecordLimit+2 || !got.Truncated || len(got.Bodies) != 0 {
		t.Fatalf("metadata-only record cap: %+v, %v", got.Stats, err)
	}
	for _, record := range got.Records {
		if record.State != "skipped_by_policy" || record.Reason != "body_policy" || record.SHA256 != "" {
			t.Fatalf("unexpected metadata-only record: %+v", record)
		}
	}
}
