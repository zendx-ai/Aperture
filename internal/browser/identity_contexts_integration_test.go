package browser

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const firstScriptIdentity = `const measure=async()=>{const o=Intl.DateTimeFormat().resolvedOptions(),v={timezone:o.timeZone,offset:new Date().getTimezoneOffset(),locale:o.locale,language:navigator.language};v.acceptLanguage=await(await fetch('/language',{cache:'no-store'})).text();return v};`

func identityFixture(cross *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		body := ""
		switch r.URL.Path {
		case "/language":
			body = r.Header.Get("Accept-Language")
		case "/worker.js":
			body = firstScriptIdentity + `measure().then(v=>postMessage(v))`
		case "/shared.js":
			body = firstScriptIdentity + `onconnect=e=>measure().then(v=>e.ports[0].postMessage(v))`
		case "/sw.js":
			body = firstScriptIdentity + `addEventListener('install',e=>e.waitUntil(skipWaiting()));addEventListener('activate',e=>e.waitUntil(clients.claim()));const first=measure();addEventListener('message',e=>e.waitUntil(first.then(v=>e.ports[0].postMessage(v))))`
		case "/frame", "/popup":
			body = `<script>` + firstScriptIdentity + `measure().then(v=>(opener||parent).postMessage({context:new URLSearchParams(location.search).get('context'),value:v},'*'))</script>`
		case "/top":
			body = `<pre id="results"></pre><button id="popup" onclick="window.open('/popup?context=popup')">Popup</button><script>` + firstScriptIdentity + `
const values={},names=['top','sameSiteFrame','crossSiteFrame','dedicatedWorker','sharedWorker','serviceWorker','popup'];
const put=(k,v)=>{values[k]=v;if(names.every(n=>values[n]))document.querySelector('#results').textContent=JSON.stringify(values)};
addEventListener('message',e=>e.data&&e.data.context&&put(e.data.context,e.data.value));
measure().then(v=>put('top',v));window.worker=new Worker('/worker.js');worker.onmessage=e=>put('dedicatedWorker',e.data);
window.shared=new SharedWorker('/shared.js');shared.port.onmessage=e=>put('sharedWorker',e.data);
navigator.serviceWorker.register('/sw.js').then(()=>navigator.serviceWorker.ready).then(g=>{const c=new MessageChannel();c.port1.onmessage=e=>put('serviceWorker',e.data);g.active.postMessage(0,[c.port2])}).catch(e=>put('serviceWorker',{error:String(e)}));
</script><iframe src="/frame?context=sameSiteFrame"></iframe><iframe src="` + *cross + `/frame?context=crossSiteFrame"></iframe>`
		default:
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
		}
		_, _ = io.WriteString(w, body)
	})
}

// Written for the parent's single headless qualification run. Do not execute
// this test from an implementer session on the user's machine.
func TestProfileIdentityOnFirstScriptInEveryContext(t *testing.T) {
	requireNativeChrome(t)
	cross := ""
	h := identityFixture(&cross)
	other := httptest.NewServer(h)
	defer other.Close()
	cross = strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
	top := httptest.NewServer(h)
	defer top.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, "every-context", domain.Profile{Engine: "chromium", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: top.URL + "/top", Interaction: "instant"})
	if err != nil {
		t.Fatal(err)
	}
	launched := time.Now()
	if err = r.Act(ctx, "every-context", domain.BrowserAction{Type: "click", Selector: "#popup"}); err != nil {
		t.Fatal(err)
	}
	type observed struct {
		Timezone                                string
		Offset                                  int
		Locale, Language, AcceptLanguage, Error string
	}
	var values map[string]observed
	for ctx.Err() == nil {
		capture, e := r.Extract(ctx, "every-context", domain.ExtractInput{Selector: "#results"})
		if e != nil {
			t.Fatal(e)
		}
		if len(capture.Records) > 0 && json.Unmarshal([]byte(capture.Records[0].Text), &values) == nil && len(values) == 7 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Millisecond):
		}
	}
	if len(values) != 7 {
		t.Fatalf("missing first-script results: %+v", values)
	}
	// A paused service worker used to delay its own start by about 6 s.
	t.Logf("all 7 contexts reported %s after launch", time.Since(launched).Round(time.Millisecond))
	for name, v := range values {
		if v.Timezone != "Pacific/Honolulu" || v.Offset != 600 || v.Locale != "de-DE" || v.Language != "de-DE" || !strings.HasPrefix(v.AcceptLanguage, "de-DE") || v.Error != "" {
			t.Errorf("%s identity: %+v", name, v)
		}
	}
	info, err := r.Info(ctx, "every-context")
	if err != nil {
		t.Fatal(err)
	}
	if info.Identity.Coverage != "complete" || len(info.Identity.Gaps) != 0 {
		t.Fatalf("configured contexts reported identity gaps: %+v", info.Identity)
	}
}

func TestHeadlessViewportUsesRealBoundsAndVirtualDisplay(t *testing.T) {
	requireNativeChrome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	host := hostMainDisplay(ctx)
	r := testRuntime(t, root)
	r.hostDisplay = func(context.Context) domain.DisplayConfiguration { return host }
	info, err := r.Launch(ctx, sessionLaunch(root, "native-geometry", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 720}}))
	if err != nil {
		t.Fatal(err)
	}
	g := info.Geometry
	if g == nil || !g.Verified || abs(g.Observed.InnerWidth-1280) > 2 || abs(g.Observed.InnerHeight-720) > 2 {
		t.Fatalf("viewport not verified: %+v", g)
	}
	w := int(math.Round(float64(host.Physical.Width) / host.ScaleFactor))
	h := int(math.Round(float64(host.Physical.Height) / host.ScaleFactor))
	if g.VirtualDisplay == nil || *g.VirtualDisplay != host || g.Observed.ScreenWidth != w || g.Observed.ScreenHeight != h || g.Observed.DevicePixelRatio != host.ScaleFactor {
		t.Fatalf("screen does not match the host display: host=%+v geometry=%+v", host, g)
	}
}

func TestHeadlessDisplayKeepsPhysicalPixelsScaleAndWorkAreaDistinct(t *testing.T) {
	requireNativeChrome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r := testRuntime(t, root)
	r.hostDisplay = func(context.Context) domain.DisplayConfiguration {
		return domain.DisplayConfiguration{Physical: domain.Viewport{Width: 2560, Height: 1600}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1280, Height: 760}, Top: 20, Source: "host"}
	}
	info, err := r.Launch(ctx, sessionLaunch(root, "scaled-screen", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 720}}))
	if err != nil {
		t.Fatal(err)
	}
	g := info.Geometry
	if g == nil || !g.Verified || g.VirtualDisplay == nil || g.VirtualDisplay.Physical.Width != 2560 || g.VirtualDisplay.ScaleFactor != 2 || g.Observed.ScreenWidth != 1280 || g.Observed.ScreenHeight != 800 || g.Observed.DevicePixelRatio != 2 || g.Observed.AvailWidth != 1280 || g.Observed.AvailHeight != 760 {
		t.Fatalf("physical display, DPR, or work area changed: %+v", g)
	}
}

func TestOtherBrowserContextRemainsExcludedAfterCoordinatorDetach(t *testing.T) {
	requireNativeChrome(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<title>Excluded child</title>")
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, "excluded-opener", domain.Profile{Engine: "chromium", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}})
	if err != nil {
		t.Fatal(err)
	}
	// A separate browser context is outside this profile even when its opener
	// and popup both use ordinary web URLs.
	active, err := os.ReadFile(filepath.Join(root, "profile", "DevToolsActivePort"))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Fields(string(active))
	if len(parts) < 2 {
		t.Fatal("missing private test endpoint")
	}
	peer := rod.New().Context(ctx).NoDefaultDevice().ControlURL("ws://127.0.0.1:" + parts[0] + parts[1])
	if err = peer.Connect(); err != nil {
		t.Fatal(err)
	}
	otherContext, err := (proto.TargetCreateBrowserContext{}).Call(peer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = (proto.TargetDisposeBrowserContext{BrowserContextID: otherContext.BrowserContextID}).Call(peer)
	}()
	created, err := (proto.TargetCreateTarget{URL: fixture.URL, BrowserContextID: otherContext.BrowserContextID, Background: true}).Call(peer)
	if err != nil {
		t.Fatal(err)
	}
	for {
		info, err := (proto.TargetGetTargetInfo{TargetID: created.TargetID}).Call(peer)
		if err != nil {
			t.Fatal(err)
		}
		if !info.TargetInfo.Attached {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("excluded opener was not detached")
		case <-time.After(20 * time.Millisecond):
		}
	}
	opener, err := peer.PageFromTarget(created.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	// Chrome's popup blocker drops window.open without user activation, and
	// the returned Window cannot be serialized by value.
	if _, err = opener.Context(ctx).Evaluate(rod.Eval(`url=>{window.open(url)}`, fixture.URL+"/excluded-child").ByUser()); err != nil {
		t.Fatal(err)
	}
	found := false
	for !found {
		list, err := (proto.TargetGetTargets{}).Call(peer)
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range list.TargetInfos {
			if strings.Contains(target.URL, "/excluded-child") {
				found = true
			}
		}
		if !found {
			select {
			case <-ctx.Done():
				t.Fatal("excluded opener created no child")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	info, err := r.Info(ctx, "excluded-opener")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range info.Pages {
		if strings.Contains(page.URL, "/excluded-child") {
			t.Fatal("excluded ancestry was lost after detaching its opener")
		}
	}
}

func TestConfiguredPopupSurvivesItsOpenerClosing(t *testing.T) {
	requireNativeChrome(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Go sniffs a body starting with <button as text/plain.
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/popup" {
			_, _ = io.WriteString(w, "<title>Surviving popup</title><p>The popup remains readable.</p>")
			return
		}
		_, _ = io.WriteString(w, `<button id="popup" onclick="window.open('/popup')">Open popup</button>`)
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, first, err := startSession(t, root, ctx, "surviving-popup", domain.Profile{Engine: "chromium", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: fixture.URL, Interaction: "instant"})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, "surviving-popup", domain.BrowserAction{Type: "click", Selector: "#popup"}); err != nil {
		t.Fatal(err)
	}
	popup := ""
	for popup == "" {
		info, err := r.Info(ctx, "surviving-popup")
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range info.Pages {
			if p.Title == "Surviving popup" {
				popup = p.ID
			}
		}
		if popup == "" {
			select {
			case <-ctx.Done():
				t.Fatal("popup never became readable")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if err = r.Act(ctx, "surviving-popup", domain.BrowserAction{Type: "closePage", PageID: *first.ActivePageID}); err != nil {
		t.Fatal(err)
	}
	info, err := r.Info(ctx, "surviving-popup")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Pages) != 1 || info.Pages[0].ID != popup {
		t.Fatalf("closing the opener discarded its live popup: %+v", info.Pages)
	}
	observed, err := r.Observe(ctx, "surviving-popup", popup)
	if err != nil || !strings.Contains(observed.Text, "The popup remains readable.") {
		t.Fatalf("surviving popup observation: %+v, %v", observed, err)
	}
}

// Written, not run. The parent includes these in its approved browser batch.
func TestShortLivedWorkersAndFramesKeepSessionAlive(t *testing.T) {
	requireNativeChrome(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<p id="alive">Session survives transient contexts.</p><script>
const source=URL.createObjectURL(new Blob(['postMessage(1)'],{type:'text/javascript'}));
for(let i=0;i<200;i++){const worker=new Worker(source);worker.terminate();const frame=document.createElement('iframe');frame.src='http://localhost:'+location.port+'/frame';document.body.append(frame);frame.remove()}
URL.revokeObjectURL(source);
</script>`)
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, "transient-contexts", domain.Profile{Engine: "chromium", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: fixture.URL})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		observation, err := r.Observe(ctx, "transient-contexts", "")
		if err != nil || !strings.Contains(observation.Text, "Session survives transient contexts.") {
			t.Fatalf("transient context closed the session/top page: %+v, %v", observation, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestStartURLKeepsNavigationAndLoadDeadlines(t *testing.T) {
	requireNativeChrome(t)
	for _, slow := range []string{"commit", "load"} {
		t.Run(slow, func(t *testing.T) {
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				if slow == "commit" && request.URL.Path == "/" || slow == "load" && request.URL.Path == "/slow" {
					select {
					case <-time.After(11 * time.Second):
					case <-request.Context().Done():
						return
					}
				}
				if request.URL.Path == "/slow" {
					_, _ = io.WriteString(w, `<p>Subresource loaded.</p>`)
					return
				}
				_, _ = io.WriteString(w, `<title>Slow page loaded</title><p>Load completed.</p><iframe src="/slow"></iframe>`)
			}))
			defer fixture.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			root := t.TempDir()
			prepareTestDirectories(t, root)
			_, info, err := startSession(t, root, ctx, "slow-"+slow, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 720}, StartURL: fixture.URL})
			if err != nil || len(info.Pages) == 0 || info.Pages[0].Title != "Slow page loaded" {
				t.Fatalf("start URL did not retain its deadline: %+v, %v", info, err)
			}
		})
	}
}

func TestWorkerCrossSiteIframeKeepsTopPage(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("parent-owned worker qualification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, "worker-frame", domain.Profile{Engine: "fingerprint", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}})
	if err != nil {
		t.Fatal(err)
	}
	// The worker needs two resolvable sites. localhost addresses the container,
	// so use the Docker host name and its actual IPv4 address instead.
	addresses, err := docker(ctx, 5*time.Second, "exec", containerName("worker-frame"), "getent", "ahostsv4", "host.docker.internal")
	if err != nil || len(strings.Fields(addresses)) == 0 {
		t.Fatalf("Docker host address unavailable: %v", err)
	}
	host := strings.Fields(addresses)[0]
	if net.ParseIP(host) == nil {
		t.Fatal("Docker host did not return an IP address")
	}
	serve := func(handler http.Handler) *httptest.Server {
		server := httptest.NewUnstartedServer(handler)
		server.Listener.Close()
		listener, err := net.Listen("tcp4", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		server.Listener = listener
		server.Start()
		t.Cleanup(server.Close)
		return server
	}
	other := serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<script>parent.postMessage(Intl.DateTimeFormat().resolvedOptions().timeZone,'*')</script>`)
	}))
	otherURL, _ := url.Parse(other.URL)
	cross := "http://" + net.JoinHostPort(host, otherURL.Port())
	fixture := serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<p id="result">Waiting</p><script>addEventListener('message',e=>document.querySelector('#result').textContent=e.data)</script><iframe src="`+cross+`"></iframe>`)
	}))
	fixtureURL, _ := url.Parse(fixture.URL)
	fixtureURL.Host = net.JoinHostPort("host.docker.internal", fixtureURL.Port())
	if err := r.Act(ctx, "worker-frame", domain.BrowserAction{Type: "navigate", URL: fixtureURL.String()}); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		observation, err := r.Observe(ctx, "worker-frame", "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(observation.Text, "Pacific/Honolulu") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("worker iframe did not retain the top page and profile timezone")
}

func TestUserCreatedNewTabReceivesIdentityBeforeNavigation(t *testing.T) {
	requireNativeChrome(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/language" {
			_, _ = io.WriteString(w, request.Header.Get("Accept-Language"))
			return
		}
		_, _ = io.WriteString(w, `<script>`+firstScriptIdentity+`window.first=measure()</script>`)
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	r, _, err := startSession(t, root, ctx, "user-new-tab", domain.Profile{Engine: "chromium", Locale: "de-DE", Timezone: "Pacific/Honolulu", Viewport: domain.Viewport{Width: 1280, Height: 720}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.get("user-new-tab")
	if err != nil {
		t.Fatal(err)
	}
	created, err := (proto.TargetCreateTarget{URL: "chrome://newtab/", Background: true}).Call(s.browser.Context(ctx))
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.pageFromTarget(ctx, created.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	if err := page.Context(ctx).Navigate(fixture.URL); err != nil {
		t.Fatal(err)
	}
	if err := page.Context(ctx).WaitLoad(); err != nil {
		t.Fatal(err)
	}
	result, err := page.Context(ctx).Evaluate(rod.Eval(`() => window.first`).ByPromise())
	if err != nil {
		t.Fatal(err)
	}
	var identity struct{ Timezone, Locale, Language, AcceptLanguage string }
	if err := result.Value.Unmarshal(&identity); err != nil || identity.Timezone != "Pacific/Honolulu" || identity.Locale != "de-DE" || identity.Language != "de-DE" || !strings.HasPrefix(identity.AcceptLanguage, "de-DE") {
		t.Fatalf("new tab ran before profile identity: %+v, %v", identity, err)
	}
}
