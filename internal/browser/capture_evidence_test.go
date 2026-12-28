package browser

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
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

	// A renderer reset alone can leave a durable body available. Close the
	// original tab to retire both buffers while keeping diagnostic history.
	// The export must report missing bytes without any upstream retry.
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "closePage", PageID: first.PageID}); err != nil {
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

func TestRealPublicResponseCaptureThroughAuthenticatedRelay(t *testing.T) {
	requireNativeChrome(t)
	const (
		id         = "capture-relay"
		user       = "synthetic-relay-user"
		password   = "synthetic-relay-pass!"
		website    = "synthetic-website-auth"
		cookie     = "synthetic-website-cookie"
		headerOnly = "synthetic-raw-header"
		public     = `<!doctype html><title>Public fixture</title><link rel="icon" href="data:,">Public text`
	)
	credential := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
	encodedPassword := base64.RawURLEncoding.EncodeToString([]byte(password))
	wrappedCredential := base64.StdEncoding.EncodeToString([]byte("reflected value " + password + " in a synthetic message"))
	encodedRequestPath := "/reflected/" + strings.ReplaceAll(url.PathEscape(password), "-", "%2D")
	reflectedTokenPath := "/reflected/" + url.PathEscape(credential)
	paths, err := json.Marshal([]string{"/raw", "/basic", "/encoded", "/wrapped", "/gzip", encodedRequestPath, reflectedTokenPath, "/private"})
	if err != nil {
		t.Fatal(err)
	}
	exercise := fmt.Sprintf(`<!doctype html><link rel="icon" href="data:,"><script>
async function exercise() {
  for (const path of %s) await (await fetch(path)).text();
  await (await fetch('/auth', {headers:{Authorization:'Bearer %s'}})).text();
  await (await fetch('/set-cookie')).text();
  await (await fetch('/cookie')).text();
  try { await (await fetch('/refusal')).text(); } catch (error) {}
  await fetch('/done');
}
exercise();
</script>`, paths, website)
	var direct atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		direct.Add(1)
		http.Error(w, "the fixture does not serve direct requests", http.StatusForbidden)
	}))
	t.Cleanup(origin.Close)

	var mu sync.Mutex
	authenticated, challenges := map[string]int{}, map[string]int{}
	var websiteAuthSeen, websiteCookieSeen bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || "http://"+r.URL.Host != origin.URL || r.URL.Scheme != "http" {
			http.Error(w, "the fixture never forwards requests", http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.Path
		if path == "/refusal" || r.Header.Get("Proxy-Authorization") != "Basic "+credential {
			challenges[path]++
			w.Header().Set("Proxy-Authenticate", `Basic realm="synthetic fixture"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		authenticated[path]++
		w.Header().Set("Cache-Control", "public, max-age=600")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		switch path {
		case "/public":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Fixture-Raw", headerOnly)
			io.WriteString(w, public)
		case "/exercise":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, exercise)
		case "/raw":
			io.WriteString(w, password)
		case "/basic":
			io.WriteString(w, strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic "))
		case "/encoded":
			io.WriteString(w, encodedPassword)
		case "/wrapped":
			io.WriteString(w, wrappedCredential)
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			io.WriteString(gz, strings.ReplaceAll(password, "-", "&#x2D;"))
			_ = gz.Close()
		case "/private":
			w.Header().Set("Cache-Control", "private")
			io.WriteString(w, "private cache fixture")
		case "/auth":
			websiteAuthSeen = r.Header.Get("Authorization") == "Bearer "+website
			io.WriteString(w, website)
		case "/set-cookie":
			w.Header().Set("Set-Cookie", "fixture="+cookie+"; Path=/cookie")
			io.WriteString(w, "sets a fixture cookie")
		case "/cookie":
			websiteCookieSeen = r.Header.Get("Cookie") == "fixture="+cookie
			io.WriteString(w, cookie)
		case "/done":
			w.WriteHeader(http.StatusNoContent)
		default:
			io.WriteString(w, "public text at a reflected credential address")
		}
	}))
	t.Cleanup(proxy.Close)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{
		ID: "capture-relay-profile", Engine: "chromium", Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: "about:blank",
	}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{origin.URL}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "all"}
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL, Username: user, Password: password}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: origin.URL + "/public"}); err != nil {
		t.Fatal(err)
	}
	waitForCaptureDiagnostic(t, ctx, r, id, origin.URL+"/public")
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: origin.URL + "/exercise"}); err != nil {
		t.Fatal(err)
	}
	waitForCaptureDiagnostic(t, ctx, r, id, origin.URL+"/done")
	network, err := r.Network(ctx, id, domain.DiagnosticQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.PageFiles(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	for source, report := range map[string]any{"diagnostics": network, "page files": files} {
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		for _, reflected := range []string{password, credential, encodedRequestPath, reflectedTokenPath} {
			if strings.Contains(string(data), reflected) {
				t.Errorf("%s retained a reflected proxy credential", source)
			}
		}
	}
	mu.Lock()
	requestsBefore, challengesBefore := maps.Clone(authenticated), maps.Clone(challenges)
	mu.Unlock()

	got, err := r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	records := make(map[string]domain.CaptureRecord)
	for _, record := range got.Records {
		records[record.URL] = record
	}
	for path, want := range map[string]string{
		"/public": "complete", "/raw": "redacted_content", "/basic": "redacted_content", "/encoded": "redacted_content",
		"/wrapped": "redacted_content", "/gzip": "redacted_content",
		"/private": "public_response_unconfirmed", "/auth": "public_response_unconfirmed",
		"/set-cookie": "public_response_unconfirmed", "/cookie": "public_response_unconfirmed",
	} {
		record := records[origin.URL+path]
		if record.State != want && record.Reason != want {
			t.Errorf("%s: state %q, reason %q, want %q", path, record.State, record.Reason, want)
		}
	}
	if record := records[origin.URL+"/public"]; len(got.Bodies) != 1 || string(got.Bodies[record.SHA256]) != public {
		t.Error("the anonymous public document should be the only stored body")
	}
	for _, path := range []string{encodedRequestPath, reflectedTokenPath} {
		if _, exists := records[origin.URL+path]; exists {
			t.Error("a reflected credential address was retained")
		}
	}
	if records[origin.URL+"/refusal"].State == "complete" {
		t.Error("the refused proxy request produced a usable record")
	}
	serialized, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{user, password, website, cookie, headerOnly, credential, encodedPassword, wrappedCredential, proxy.URL} {
		if strings.Contains(string(serialized), marker) {
			t.Error("private fixture material found in capture results")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !maps.Equal(requestsBefore, authenticated) || !maps.Equal(challengesBefore, challenges) {
		t.Error("capture initiated additional upstream requests")
	}
	for _, path := range []string{"/public", "/exercise", "/raw", "/basic", "/encoded", "/wrapped", "/gzip", "/private", "/auth", "/set-cookie", "/cookie", "/done"} {
		if authenticated[path] != 1 {
			t.Errorf("%s made %d authenticated requests, want one", path, authenticated[path])
		}
	}
	if authenticated["/reflected/"+password] != 1 || authenticated["/reflected/"+credential] != 1 {
		t.Error("the fixture did not receive both reflected credential addresses")
	}
	if challenges["/public"] == 0 || challenges["/refusal"] == 0 || authenticated["/refusal"] != 0 || direct.Load() != 0 {
		t.Error("expected challenged success, challenged refusal and zero direct requests")
	}
	if !websiteAuthSeen || !websiteCookieSeen {
		t.Error("the fixture did not receive the website authorization and cookie")
	}
}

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

func TestRealPublicCaptureAcrossNavigations(t *testing.T) {
	requireNativeChrome(t)
	const id = "archive-pages"
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "public")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>Catalogue</title><link rel="icon" href="data:,"><h1>%s</h1>`, req.URL.Path)
	}))
	t.Cleanup(origin.Close)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{ID: id, Engine: "chromium", StartURL: "about:blank", Viewport: domain.Viewport{Width: 1280, Height: 720}}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{origin.URL}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents"}
		in.Run = true
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/start", "/next"} {
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: origin.URL + path}); err != nil {
			t.Fatal(err)
		}
		waitForCaptureDiagnostic(t, ctx, r, id, origin.URL+path)
	}
	got, err := r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 2 || hits.Load() != 2 {
		t.Fatalf("%d requests, %d records", hits.Load(), len(got.Records))
	}
	for _, rec := range got.Records {
		if rec.State != "complete" || !strings.Contains(string(got.Bodies[rec.SHA256]), strings.TrimPrefix(rec.URL, origin.URL)) {
			t.Errorf("page %s %s: %s", strings.TrimPrefix(rec.URL, origin.URL), rec.State, rec.Reason)
		}
	}
}

func TestRealRunCaptureDuplicateDetailAtLimit(t *testing.T) {
	requireNativeChrome(t)
	const id = "archive-dedup"
	const body = "<!doctype html><title>Catalogue</title><link rel=icon href=data:,><h1>Shared detail</h1>"
	var hits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "public")
		io.WriteString(w, body)
	}))
	t.Cleanup(site.Close)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	rt, _, err := startSession(t, root, ctx, id, domain.Profile{ID: id, Engine: "chromium", StartURL: "about:blank", Viewport: domain.Viewport{Width: 1280, Height: 720}}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{site.URL}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents", MaxTotalBytes: int64(len(body))}
		in.Run = true
	})
	if err != nil {
		t.Fatal(err)
	}
	buffer := rt.NewRunCapture(id)
	if buffer == nil {
		t.Fatal("missing Run buffer")
	}
	defer buffer.Close()
	for _, path := range []string{"/one", "/two"} {
		if err := rt.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: site.URL + path}); err != nil {
			t.Fatal(err)
		}
		waitForCaptureDiagnostic(t, ctx, rt, id, site.URL+path)
		page, err := rt.PageInfo(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		buffer.RetainPage(ctx, page.ID)
		if err := rt.Act(ctx, id, domain.BrowserAction{Type: "closePage", PageID: page.ID}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := buffer.Evidence(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 || len(snapshot.Records) != 2 || len(snapshot.Bodies) != 1 || snapshot.Records[0].State != "complete" || snapshot.Records[1].State != "complete" || snapshot.Records[0].SHA256 != snapshot.Records[1].SHA256 || snapshot.Truncated {
		t.Fatalf("expected two addresses and one complete body, got %d visits, %d records, %d bodies, truncated=%v", hits.Load(), len(snapshot.Records), len(snapshot.Bodies), snapshot.Truncated)
	}
}
