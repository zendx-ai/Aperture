package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

func TestRealNativeBrowserWorkspaceFlow(t *testing.T) {
	if os.Getenv("APERTURE_TEST_RECORDING") == "1" && !recordingAvailable() {
		t.Fatal("APERTURE_TEST_RECORDING requires ffmpeg or APERTURE_FFMPEG_PATH")
	}
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Practice</title><main><input id="draft"><button id="publish" onclick="document.querySelector('#result').textContent='Published '+document.querySelector('#draft').value">Publish</button><p id="result"></p><article data-record><a href="/source">中文 source</a></article></main>`))
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, info, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	if info.Version == "" || info.ActivePageID == nil {
		t.Fatalf("incomplete runtime info: %+v", info)
	}
	if info.Metrics.Requests == 0 || info.Metrics.ResponseBytes == 0 {
		t.Fatalf("network metrics were not collected: %+v", info.Metrics)
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(ob.Text, "中文 source") {
		t.Fatalf("observation missed source: %+v", ob)
	}
	var draftRef string
	for _, element := range ob.Elements {
		if element.Tag == "input" {
			draftRef = element.Ref
		}
	}
	if draftRef == "" {
		t.Fatalf("missing input ref: %+v", ob.Elements)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Ref: draftRef, Revision: &ob.Revision, Text: "Hello 中文 👋"}); e != nil {
		t.Fatal(e)
	}
	before, e := r.DraftDigest(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if before == "" {
		t.Fatal("empty digest")
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#publish", Revision: &ob.Revision}); e != nil {
		t.Fatal(e)
	}
	verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#result", Text: "Hello 中文 👋"})
	if e != nil || !verified.Confirmed {
		t.Fatalf("verification: %+v, %v", verified, e)
	}
	records, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "[data-record]"})
	if e != nil || len(records) != 1 || records[0].SourceURL == "" {
		t.Fatalf("records: %+v, %v", records, e)
	}
	shot, e := r.Screenshot(ctx, id)
	if e != nil || len(shot) < 1000 {
		t.Fatalf("screenshot: %d bytes, %v", len(shot), e)
	}
	if recordingAvailable() {
		if _, e = r.Record(ctx, id, true); e != nil {
			t.Fatal(e)
		}
		time.Sleep(500 * time.Millisecond)
		asset, e := r.Record(ctx, id, false)
		if e != nil || asset == nil || asset.Bytes < 100 {
			t.Fatalf("recording: %+v, %v", asset, e)
		}
	}
	if _, e = r.Stop(ctx, id); e != nil {
		t.Fatal(e)
	}
}

func TestRealPagesAndUpload(t *testing.T) {
	for _, engine := range []string{"chromium", "fingerprint"} {
		t.Run(engine, func(t *testing.T) {
			if engine == "fingerprint" {
				if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
					t.Skip("set APERTURE_TEST_FINGERPRINT=1 to test worker uploads")
				}
				if status := fingerprintAvailability(context.Background()); !status.available {
					t.Fatalf("fingerprint worker unavailable: %s", status.reason)
				}
			} else {
				requireNativeChrome(t)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<!doctype html><title>Upload</title><input id="upload" type="file" onchange="document.querySelector('#file-name').textContent=this.files[0].name"><p id="file-name"></p>`))
			}))
			defer server.Close()
			root := t.TempDir()
			prepareTestDirectories(t, root)
			fileID := "92f84ee5-69db-4523-9c57-8da8a3c87171"
			if err := os.WriteFile(filepath.Join(root, "uploads", fileID), []byte("中文 document"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "uploads", fileID+".json"), []byte(`{"name":"report.txt","mimeType":"text/plain"}`), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			runtime := testRuntime(t, root)
			sessionID := "upload-" + engine
			input := sessionLaunch(root, sessionID, domain.Profile{Engine: domain.EngineKind(engine), Seed: 1440, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL})
			if _, err := runtime.Launch(ctx, input); err != nil {
				t.Fatal(err)
			}
			initial, err := runtime.Observe(ctx, sessionID, "")
			if err != nil {
				t.Fatal(err)
			}
			var fileRef string
			for _, element := range initial.Elements {
				if element.Tag == "input" {
					fileRef = element.Ref
				}
			}
			if fileRef == "" {
				t.Fatal("file input reference missing")
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "newPage", URL: server.URL + "/second"}); err != nil {
				t.Fatal(err)
			}
			pages, err := runtime.Info(ctx, sessionID)
			if err != nil || len(pages.Pages) != 2 || pages.ActivePageID == nil || *pages.ActivePageID == initial.PageID {
				t.Fatalf("new page not active: %+v, %v", pages, err)
			}
			secondPage := *pages.ActivePageID
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "click", Ref: fileRef}); err == nil || !strings.Contains(err.Error(), "reference") {
				t.Fatalf("old-page reference was accepted on new page: %v", err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "switchPage", PageID: initial.PageID}); err != nil {
				t.Fatal(err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "upload", Selector: "#upload", FileID: fileID}); err != nil {
				t.Fatal(err)
			}
			timeout := 3000
			verified, err := runtime.Verify(ctx, sessionID, domain.Verification{Selector: "#file-name", Text: "report.txt", TimeoutMS: &timeout})
			if err != nil || !verified.Confirmed {
				t.Fatalf("upload was not visible: %+v, %v", verified, err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "closePage", PageID: secondPage}); err != nil {
				t.Fatal(err)
			}
			pages, err = runtime.Info(ctx, sessionID)
			if err != nil || len(pages.Pages) != 1 || pages.ActivePageID == nil || *pages.ActivePageID != initial.PageID {
				t.Fatalf("page cleanup failed: %+v, %v", pages, err)
			}
			if _, err := runtime.Stop(ctx, sessionID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeAuthenticatedProxyNoDirectFallback(t *testing.T) {
	requireNativeChrome(t)
	var viaProxy atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<title>Through proxy</title><p>Fetched</p>"))
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("test-user:test-secret")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(407)
			return
		}
		viaProxy.Add(1)
		u, e := url.Parse(r.URL.String())
		if e != nil {
			w.WriteHeader(400)
			return
		}
		u.Host = "127.0.0.1:" + strings.Split(strings.TrimPrefix(target.URL, "http://127.0.0.1:"), "/")[0]
		request, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
		response, e := http.DefaultClient.Do(request)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer response.Body.Close()
		_, _ = io.Copy(w, response.Body)
	}))
	defer proxy.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: target.URL}, func(in *domain.RuntimeLaunch) {
		in.Proxy = &domain.ProxyConfig{Server: proxy.URL, Username: "test-user", Password: "test-secret"}
	})
	if e != nil {
		t.Fatal(e)
	}
	if viaProxy.Load() == 0 {
		t.Fatal("navigation bypassed configured proxy")
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil || ob.Title != "Through proxy" {
		t.Fatalf("proxy observation %+v: %v", ob, e)
	}
}

func TestNewestObservationReferencesSurviveBoundedEviction(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>References</title><p id="count">0</p><main id="buttons"></main><script>document.querySelector('#buttons').innerHTML=Array.from({length:160},(_,i)=>'<button onclick="document.querySelector(\'#count\').textContent=String(Number(document.querySelector(\'#count\').textContent)+1)">Item '+i+'</button>').join('')</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	var first, last domain.Observation
	for i := 0; i < 5; i++ {
		ob, err := r.Observe(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(ob.Elements) != 150 {
			t.Fatalf("observation %d returned %d refs", i, len(ob.Elements))
		}
		if i == 0 {
			first = ob
		}
		last = ob
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: first.Elements[0].Ref, Revision: &first.Revision}); e == nil {
		t.Fatal("old ref remained after bounded eviction")
	}
	for _, ref := range last.Elements[10:30] {
		if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref.Ref, Revision: &last.Revision}); e != nil {
			t.Fatalf("new observation ref was evicted: %v", e)
		}
	}
	result, e := r.Verify(ctx, id, domain.Verification{Selector: "#count", Text: "20"})
	if e != nil || !result.Confirmed {
		t.Fatalf("latest refs did not act: %+v %v", result, e)
	}
}

func TestVerificationDeadlineCancellationAndPublicURL(t *testing.T) {
	requireNativeChrome(t)
	var ready atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/ready" {
			if ready.Load() {
				_, _ = io.WriteString(w, "ready")
			}
			return
		}
		if r.URL.Path == "/target" {
			_, _ = io.WriteString(w, `<title>Target</title><p>arrived</p>`)
			return
		}
		destination := "http://fixture-user:fixture-pass@" + r.Host + "/target?q=1#part"
		_, _ = io.WriteString(w, `<title>Verification</title><a id="go" href="`+destination+`">Go</a><p id="late"></p><script>async function poll(){if(await(await fetch('/ready')).text()==='ready')document.querySelector('#late').textContent='Ready after ten seconds';else setTimeout(poll,50)}poll()</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	long := 13000
	start := time.Now()
	// Anchor readiness to the verification call, not page startup. Browser
	// launch/ownership/metrics work may legitimately consume part of a page timer.
	readyTimer := time.AfterFunc(10500*time.Millisecond, func() { ready.Store(true) })
	defer readyTimer.Stop()
	verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#late", Text: "Ready after ten seconds", TimeoutMS: &long})
	if e != nil || !verified.Confirmed || time.Since(start) < 10*time.Second {
		t.Fatalf("accepted 13s verification deadline was truncated: %+v %v elapsed=%s", verified, e, time.Since(start))
	}
	zero := 0
	start = time.Now()
	immediate, e := r.Verify(ctx, id, domain.Verification{Text: "absent immediate marker", TimeoutMS: &zero})
	if e != nil || immediate.Confirmed || time.Since(start) > 2*time.Second {
		t.Fatalf("zero-time verification did not make one bounded check: %+v %v elapsed=%s", immediate, e, time.Since(start))
	}
	verifyCtx, stop := context.WithCancel(ctx)
	go func() { time.Sleep(200 * time.Millisecond); stop() }()
	thirty := 30000
	start = time.Now()
	_, e = r.Verify(verifyCtx, id, domain.Verification{Text: "never appears", TimeoutMS: &thirty})
	var coded *Error
	if !errors.As(e, &coded) || coded.Code != "ACTION_CANCELLED" || time.Since(start) > 2*time.Second {
		t.Fatalf("verification cancellation: %v elapsed=%s", e, time.Since(start))
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#go"}); e != nil {
		t.Fatal(e)
	}
	safe := server.URL + "/target?q=1#part"
	result, e := r.Verify(ctx, id, domain.Verification{URLIncludes: safe, Text: "arrived"})
	if e != nil || !result.Confirmed {
		t.Fatalf("public URL did not verify: %+v %v", result, e)
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil || ob.URL != safe {
		t.Fatalf("observation did not redact URL credentials: %+v %v", ob, e)
	}
}

func TestEngineVersionReadsDuringNativeLaunch(t *testing.T) {
	requireNativeChrome(t)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r := testRuntime(t, root)
	r.availabilityMu.Lock()
	r.availabilityAt = time.Now()
	r.availability = availability{reason: "worker unavailable in concurrency test"}
	r.availabilityMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan struct{})
	readErrors := make(chan error, 1)
	go func() {
		for {
			select {
			case <-done:
				readErrors <- nil
				return
			default:
			}
			if _, e := r.Engines(ctx); e != nil {
				readErrors <- e
				return
			}
		}
	}()
	id := uuid.NewString()
	info, e := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: "about:blank"}))
	close(done)
	if e != nil {
		t.Fatal(e)
	}
	if e = <-readErrors; e != nil {
		t.Fatal(e)
	}
	engines, e := r.Engines(ctx)
	if e != nil || engines[0].Version == nil || *engines[0].Version != info.Version {
		t.Fatalf("engine version diverged from launched browser: %+v %v", engines, e)
	}
}

func TestCancelledInspectionKeepsLivePage(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<title>Still live</title><button id="act">Act</button>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	for _, inspect := range []func(context.Context) error{func(c context.Context) error { _, err := r.Info(c, id); return err }, func(c context.Context) error { _, err := r.Observe(c, id, ""); return err }} {
		started := time.Now()
		err := inspect(cancelled)
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != "ACTION_CANCELLED" || time.Since(started) > 2*time.Second {
			t.Fatalf("cancelled inspection misclassified: %v elapsed=%s", err, time.Since(started))
		}
	}
	if _, e = r.Info(ctx, id); e != nil {
		t.Fatalf("fresh inspection could not reuse live session: %v", e)
	}
	before, e := r.Observe(ctx, id, "")
	if e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "reload"}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: before.Elements[0].Ref, Revision: &before.Revision}); e == nil {
		t.Fatal("page navigation failed to revoke old reference after canceled inspection")
	}
	after, e := r.Observe(ctx, id, "")
	if e != nil || after.Revision <= before.Revision {
		t.Fatalf("page events ended with canceled inspection: before=%d after=%d err=%v", before.Revision, after.Revision, e)
	}
}

func TestCancelledFirstPageSetupRetriesOnFreshInspection(t *testing.T) {
	requireNativeChrome(t)
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: "about:blank"})
	if e != nil {
		t.Fatal(e)
	}
	s, _ := r.get(id)
	created, e := (proto.TargetCreateTarget{URL: "about:blank"}).Call(s.browser.Context(ctx))
	if e != nil {
		t.Fatal(e)
	}
	page, e := s.pageFromTarget(ctx, created.TargetID)
	if e != nil {
		t.Fatal(e)
	}
	stale, stop := context.WithCancel(ctx)
	stop()
	_, setupErr := s.addPage(stale, page)
	if setupErr == nil {
		t.Fatal("canceled page setup succeeded")
	}
	s.mu.Lock()
	published := false
	for _, known := range s.pages {
		if known.page.TargetID == created.TargetID {
			published = true
		}
	}
	s.mu.Unlock()
	if published {
		t.Fatal("failed page setup poisoned session pages")
	}
	info, e := r.Info(ctx, id)
	if e != nil || len(info.Pages) != 2 {
		t.Fatalf("fresh inspection did not retry page setup: %+v %v", info, e)
	}
}
