package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
)

// The fixture itself counts requests. A hidden image or an aborted response is
// not enough to pass: the server must never see a blocked request.
func TestRealPageLoadingBeforeRequests(t *testing.T) {
	requireNativeChrome(t)
	var mu sync.Mutex
	visits := map[string]int{}
	reports := make(chan url.Values, 4)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		visits[r.Method+" "+r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><meta charset=utf-8>
   <img id="hero" alt="Photo" width="210" height="95" src="/pic/no-extension?v=42">
   <img id="logo" width="33" height="24" src="/logo?v=2">
   <div class="promo">Optional content</div><article>Research</article>
   <script src="/extras/ad.js?v=1"></script>
   <video src="/movie" width="240" height="160" preload="auto"></video>
   <iframe src="/frame"></iframe>
   <script>
   addEventListener('load',async()=>{
    const check=await fetch('/data/promo').then(()=>true,()=>false);
    const post=await fetch('/data/promo',{method:'POST',body:'local test'}).then(r=>r.ok);
    const size=hero.getBoundingClientRect();
    await fetch('/report?'+new URLSearchParams({width:size.width,height:size.height,
        hidden:document.querySelector('.promo').getClientRects().length===0,
        title:hero.alt,logo:logo.naturalWidth,image:hero.naturalWidth,
        script:!!window.promoRan,post,check}));
   });
   </script>`)
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><img src="/pic/in-frame">`)
		case "/report":
			select {
			case reports <- r.URL.Query():
			default:
			}
			w.WriteHeader(204)
		case "/movie":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write([]byte("local movie fixture"))
		case "/pic/no-extension", "/pic/in-frame", "/logo":
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="75" height="20"></svg>`)
		case "/extras/ad.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "window.promoRan=true")
		case "/data/promo":
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	})
	site := httptest.NewServer(handler)
	defer site.Close()
	ws := newHeadlessTestWorkspace(t)
	_, run := testCommands(t, ws)
	loading := &domain.PageLoading{Images: "placeholder", BlockMedia: true, Hide: []string{".promo"}, Rules: []domain.ResourceRule{
		{Resource: "image", Action: "allow", Pattern: site.URL + "/logo"},
		{Resource: "script", Action: "block", Pattern: site.URL + "/extras/*"},
		{Resource: "fetch", Action: "block", Pattern: site.URL + "/data/*"},
	}}
	start := func(config *domain.PageLoading) (string, url.Values) {
		t.Helper()
		sid := run(domain.Command{Type: "session.quick", URL: site.URL, Display: domain.DisplayHeadless, PageLoading: config}).Session.ID
		select {
		case v := <-reports:
			return sid, v
		case <-time.After(15 * time.Second):
			t.Fatal("page never completed")
		}
		return "", nil
	}
	expect := func(path string, n int) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if visits[path] != n {
			t.Errorf("%s reached the server %d times, want %d", path, visits[path], n)
		}
	}
	first, v := start(loading)
	if v.Get("title") != "Photo" || v.Get("width") != "210" || v.Get("height") != "95" || v.Get("logo") != "75" || v.Get("image") == "0" || v.Get("image") == "75" || v.Get("hidden") != "true" || v.Get("script") != "false" || v.Get("check") != "false" || v.Get("post") != "true" {
		t.Errorf("unexpected loading behavior: %s", v.Encode())
	}
	for _, path := range []string{"/pic/no-extension", "/pic/in-frame", "/movie", "/extras/ad.js", "/data/promo"} {
		expect("GET "+path, 0)
	}
	expect("GET /logo", 1)
	expect("POST /data/promo", 1)
	state, e := ws.State(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range state.Sessions {
		if s.ID == first && (s.Metrics.BlockedRequests < 3 || s.Metrics.PlaceholderImages != 2 || s.Metrics.LoadingErrors != 0) {
			t.Errorf("missing policy counts: %+v", s.Metrics)
		}
	}
	second, normal := start(nil)
	if normal.Get("image") != "75" || normal.Get("hidden") != "false" || normal.Get("script") != "true" || normal.Get("check") != "true" {
		t.Fatalf("normal profile inherited another window's loading rules: %s", normal.Encode())
	}
	for _, path := range strings.Fields("/pic/no-extension /pic/in-frame /extras/ad.js /data/promo") {
		expect("GET "+path, 1)
	}
	run(domain.Command{Type: "session.stop", SessionID: second})
	run(domain.Command{Type: "session.stop", SessionID: first})
}
