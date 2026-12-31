package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestDirectStaticSSRFAndHostAllowlistFailClosed(t *testing.T) {
	var hits int
	var mu sync.Mutex
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`)
	}))
	defer target.Close()

	policy, err := domain.DirectStaticPageLoading().Compile()
	if err != nil {
		t.Fatal(err)
	}
	// Production transport (nil dialer -> safeDirectStaticDialContext) must fail closed on loopback.
	for _, rawURL := range []string{target.URL + "/a.svg", "http://[::1]:1/b.svg"} {
		out := fetchDirectStatic(t.Context(), newDirectStaticTransport(nil), policy, &proto.NetworkRequest{
			Method: "GET",
			URL:    rawURL,
		}, proto.NetworkResourceTypeImage)
		if !out.failClosed || out.fulfill || out.fallbackProxy {
			t.Fatalf("expected failClosed for %s, got %+v", rawURL, out)
		}
	}
	mu.Lock()
	if hits != 0 {
		mu.Unlock()
		t.Fatalf("SSRF guard leaked %d request(s) to loopback target", hits)
	}
	mu.Unlock()

	// Host allowlist must reject redirects to unapproved hosts (fail closed).
	disallowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		_, _ = fmt.Fprint(w, "should never run")
	}))
	defer disallowed.Close()
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.example.test/x.svg", http.StatusFound)
	}))
	defer allowed.Close()
	au, _ := url.Parse(allowed.URL)
	hostPolicy, err := (&domain.PageLoading{
		DirectStatic: &domain.DirectStaticPolicy{
			Enabled: true,
			Hosts:   []string{au.Hostname()},
		},
	}).Compile()
	if err != nil {
		t.Fatal(err)
	}
	loopbackTransport := newDirectStaticTransport((&net.Dialer{Timeout: 5 * time.Second}).DialContext)
	out := fetchDirectStatic(t.Context(), loopbackTransport, hostPolicy, &proto.NetworkRequest{
		Method: "GET",
		URL:    allowed.URL + "/redir.svg",
	}, proto.NetworkResourceTypeImage)
	if !out.failClosed || out.fulfill || out.fallbackProxy {
		t.Fatalf("expected redirect outside host allowlist to failClosed, got %+v", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("redirect target received %d hit(s)", hits)
	}
}

func TestDirectStaticRealBrowserProxySplitFallbackAndLiveToggle(t *testing.T) {
	requireNativeChrome(t)
	type seenReq struct {
		path, cookie, auth, referer string
	}
	var mu sync.Mutex
	proxyHits := map[string]int{}
	originHits := map[string][]seenReq{}
	recordOrigin := func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		originHits[r.URL.Path] = append(originHits[r.URL.Path], seenReq{
			path:    r.URL.Path,
			cookie:  r.Header.Get("Cookie"),
			auth:    r.Header.Get("Authorization"),
			referer: r.Header.Get("Referer"),
		})
	}
	reports := make(chan url.Values, 4)
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="32"><rect width="64" height="32" fill="#1a73e8"/></svg>`
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordOrigin(r)
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/page":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "secret-cookie", Path: "/"})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, `<!doctype html><meta charset=utf-8>
<link rel="stylesheet" href="/app.css">
<img id="direct" src="/direct.svg">
<img id="pinned" src="/pinned.svg">
<img id="gated" src="/gated.svg">
<script>
addEventListener('load', async () => {
  const api = await fetch('/api/data').then(r => r.json()).catch(() => ({ok:false}));
  const css = getComputedStyle(document.body).getPropertyValue('--ds-ok').trim();
  await fetch('/report?' + new URLSearchParams({
    direct: direct.naturalWidth,
    pinned: pinned.naturalWidth,
    gated: gated.naturalWidth,
    api: api.ok,
    css,
  }));
});
</script>`)
		case "/direct.svg", "/pinned.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = fmt.Fprint(w, svg)
		case "/gated.svg":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "secret-cookie" {
				http.Error(w, "cookie required", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = fmt.Fprint(w, svg)
		case "/app.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = fmt.Fprint(w, `body { --ds-ok: 1; }`)
		case "/api/data":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		case "/report":
			select {
			case reports <- r.URL.Query():
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxyHits[r.URL.Path]++
		mu.Unlock()
		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		for k, vv := range r.Header {
			if strings.EqualFold(k, "Proxy-Connection") {
				continue
			}
			for _, v := range vv {
				outReq.Header.Add(k, v)
			}
		}
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxy.Close()

	resetCounts := func() {
		mu.Lock()
		defer mu.Unlock()
		clear(proxyHits)
		clear(originHits)
		for len(reports) > 0 {
			<-reports
		}
	}

	root := t.TempDir()
	prepareTestDirectories(t, root)
	r := testRuntime(t, root)
	// Test-only dialer so loopback fixtures can be fetched directly while keeping
	// safeDirectStaticDialContext intact in production.
	r.directStaticDial = (&net.Dialer{Timeout: 5 * time.Second}).DialContext

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ctx = domain.HumanInputContext(ctx)

	loading := &domain.PageLoading{
		DirectStatic: &domain.DirectStaticPolicy{
			Enabled:   true,
			Resources: []string{"image", "stylesheet", "font", "media"},
		},
		Rules: []domain.ResourceRule{
			{Action: "allow", Resource: "image", Pattern: origin.URL + "/pinned.svg"},
		},
	}
	in := sessionLaunch(root, "ds-proxied", domain.Profile{
		Engine:      "chromium",
		Locale:      "en-US",
		Timezone:    "UTC",
		Viewport:    domain.Viewport{Width: 960, Height: 640},
		Interaction: "instant",
		StartURL:    origin.URL + "/page",
		PageLoading: loading,
	}, func(l *domain.RuntimeLaunch) {
		l.Proxy = &domain.RuntimeProxy{Server: proxy.URL}
	})
	if _, err := r.Launch(ctx, in); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Stop(context.Background(), in.SessionID) }()

	waitReport := func() url.Values {
		t.Helper()
		select {
		case v := <-reports:
			return v
		case <-time.After(15 * time.Second):
			t.Fatal("fixture page did not report completion")
			return nil
		}
	}

	v := waitReport()
	if v.Get("direct") != "64" || v.Get("pinned") != "64" || v.Get("gated") != "64" || v.Get("api") != "true" || v.Get("css") != "1" {
		t.Fatalf("unexpected page state: %s", v.Encode())
	}

	mu.Lock()
	if proxyHits["/page"] != 1 || proxyHits["/api/data"] != 1 || proxyHits["/pinned.svg"] != 1 {
		t.Errorf("expected /page, /api/data, /pinned.svg through proxy, got proxyHits=%v", proxyHits)
	}
	if proxyHits["/direct.svg"] != 0 || proxyHits["/app.css"] != 0 {
		t.Errorf("expected /direct.svg and /app.css to bypass proxy, got proxyHits=%v", proxyHits)
	}
	if proxyHits["/gated.svg"] != 1 {
		t.Errorf("expected /gated.svg 403 fallback through proxy, got proxyHits=%v", proxyHits)
	}
	for _, path := range []string{"/direct.svg", "/app.css"} {
		if len(originHits[path]) != 1 {
			t.Errorf("expected 1 origin hit for %s, got %d", path, len(originHits[path]))
			continue
		}
		req := originHits[path][0]
		if req.cookie != "" || req.auth != "" {
			t.Errorf("direct request %s leaked credentials: cookie=%q auth=%q", path, req.cookie, req.auth)
		}
		if req.referer != origin.URL+"/" {
			t.Errorf("direct request %s referer = %q, want origin-only %q", path, req.referer, origin.URL+"/")
		}
	}
	if len(originHits["/api/data"]) != 1 || originHits["/api/data"][0].cookie != "sid=secret-cookie" {
		t.Errorf("expected proxied /api/data to retain session cookie, got %+v", originHits["/api/data"])
	}
	mu.Unlock()

	info, err := r.Info(ctx, in.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Metrics.DirectStaticRequests < 2 || info.Metrics.DirectStaticBytes <= 0 || info.Metrics.DirectStaticErrors != 1 {
		t.Fatalf("unexpected DirectStatic metrics: %+v", info.Metrics)
	}

	var files *domain.PageFiles
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		files, err = r.PageFiles(ctx, in.SessionID, "")
		if err == nil && files != nil {
			var foundDirect bool
			for _, item := range files.Items {
				if strings.HasSuffix(item.URL, "/direct.svg") && item.Outcome == "direct" {
					foundDirect = true
				}
			}
			if foundDirect {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if files == nil {
		t.Fatal("PageFiles returned nil")
	}
	var directRow *domain.PageFile
	for i := range files.Items {
		if strings.HasSuffix(files.Items[i].URL, "/direct.svg") {
			directRow = &files.Items[i]
			break
		}
	}
	if directRow == nil || directRow.Outcome != "direct" || directRow.DirectBytes == nil || *directRow.DirectBytes <= 0 || directRow.TransferBytes == nil || *directRow.TransferBytes != 0 {
		raw, _ := json.Marshal(files.Items)
		t.Fatalf("expected direct row for /direct.svg, got %s", raw)
	}

	// Live toggle off -> reload -> static files return to proxy.
	if _, err := r.SetPageLoading(ctx, in.SessionID, nil); err != nil {
		t.Fatal(err)
	}
	resetCounts()
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "navigate", URL: origin.URL + "/page"}); err != nil {
		t.Fatal(err)
	}
	_ = waitReport()
	mu.Lock()
	if proxyHits["/direct.svg"] != 1 || proxyHits["/app.css"] != 1 {
		t.Errorf("after clearing live policy, expected /direct.svg and /app.css through proxy, got %v", proxyHits)
	}
	mu.Unlock()

	// Live toggle back on with direct-static preset -> reload -> static files bypass proxy again.
	if _, err := r.SetPageLoading(ctx, in.SessionID, domain.DirectStaticPageLoading()); err != nil {
		t.Fatal(err)
	}
	resetCounts()
	if err := r.Act(ctx, in.SessionID, domain.BrowserAction{Type: "navigate", URL: origin.URL + "/page"}); err != nil {
		t.Fatal(err)
	}
	_ = waitReport()
	mu.Lock()
	if proxyHits["/direct.svg"] != 0 || proxyHits["/app.css"] != 0 {
		t.Errorf("after re-enabling direct-static live, expected /direct.svg and /app.css to bypass proxy, got %v", proxyHits)
	}
	mu.Unlock()
}

func TestDirectStaticUnproxiedSessionDoesNotBypass(t *testing.T) {
	requireNativeChrome(t)
	reports := make(chan url.Values, 2)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<!doctype html><img id="p" src="/pic.svg"><script>addEventListener('load',()=>fetch('/report?w='+p.naturalWidth))</script>`)
		case "/pic.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"></svg>`)
		case "/report":
			reports <- r.URL.Query()
			w.WriteHeader(204)
		}
	}))
	defer origin.Close()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, "ds-unproxied", domain.Profile{
		Engine:      "chromium",
		Locale:      "en-US",
		Timezone:    "UTC",
		Viewport:    domain.Viewport{Width: 800, Height: 600},
		Interaction: "instant",
		StartURL:    origin.URL + "/page",
		PageLoading: domain.DirectStaticPageLoading(),
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-reports:
		if v.Get("w") != "32" {
			t.Fatalf("unexpected image width: %s", v.Encode())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("unproxied page did not finish")
	}
	info, err := r.Info(ctx, "ds-unproxied")
	if err != nil {
		t.Fatal(err)
	}
	if info.Metrics.DirectStaticRequests != 0 || info.Metrics.DirectStaticErrors != 0 {
		t.Fatalf("unproxied session should not perform direct-static fetches: %+v", info.Metrics)
	}
}
