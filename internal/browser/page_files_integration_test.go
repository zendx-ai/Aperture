package browser

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestRealSiteRulesAndPageFiles(t *testing.T) {
	requireNativeChrome(t)
	var sharedHits, posterHits atomic.Int32
	const image = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="15"/>`
	large := strings.Repeat("sample asset ", 1600)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		switch r.URL.Path {
		case "/shared.js":
			sharedHits.Add(1)
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "window.promotion = true;")
		case "/poster":
			posterHits.Add(1)
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, image)
		case "/logo":
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, image)
		case "/feed.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(large)))
			io.WriteString(w, large)
		case "/stream":
			w.Header().Set("Content-Type", "text/plain")
			w.(http.Flusher).Flush()
			io.WriteString(w, large[:9100])
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<img src="/poster?frame-secret">`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer files.Close()
	arrived := make(chan string, 10)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<title>Read</title><img src="%[1]s/logo"><img src="%[1]s/poster?asset-secret"><script src="%[1]s/shared.js?script-secret"></script><iframe src="%[1]s/frame"></iframe>
<script>onload=async()=>{for(const name of ["feed.bin","stream"])await(await fetch("%[1]s/"+name+"?feed-secret")).arrayBuffer();fetch("/done?promo="+(window.promotion===true))}</script>`, files.URL)
		case "/done":
			arrived <- r.URL.Query().Get("promo")
			w.WriteHeader(204)
		case "/fresh":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<title>Fresh</title>New document")
		default:
			w.WriteHeader(404)
		}
	})
	one, two := httptest.NewServer(handler), httptest.NewServer(handler)
	defer one.Close()
	defer two.Close()
	policy := &domain.PageLoading{Images: "placeholder", Rules: []domain.ResourceRule{
		{Site: &one.URL, Action: "allow", Resource: "image", Pattern: files.URL + "/logo"},
		{Site: &one.URL, Action: "block", Resource: "any", Pattern: files.URL + "/shared.js"},
		{Site: &one.URL, Action: "block", Resource: "image", Pattern: files.URL + "/poster"},
		{Site: &two.URL, Action: "allow", Resource: "image", Pattern: files.URL + "/poster"},
	}}
	ws := newHeadlessTestWorkspace(t)
	_, run := testCommands(t, ws)
	start := run(domain.Command{Type: "session.quick", URL: one.URL + "/?page-secret", Display: domain.DisplayHeadless, PageLoading: policy}).Session
	sid := start.ID
	wait := func(want string) {
		t.Helper()
		select {
		case v := <-arrived:
			if v != want {
				t.Fatalf("promotion ran=%s, want %s", v, want)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("fixture did not finish")
		}
	}
	wait("false")
	if sharedHits.Load() != 0 || posterHits.Load() != 0 {
		t.Fatal("scoped rule let the shared asset through")
	}
	type item struct {
		URL, Resource, Outcome   string
		TransferBytes, BodyBytes *int64
		BlockRule                *domain.ResourceRule
	}
	type listing struct {
		Site, PageID, URL string
		Total, Matched    int
		Items             []item
	}
	list := func(term string, limit int) listing {
		t.Helper()
		reply := run(domain.Command{Type: "session.files", SessionID: sid, PageID: *start.ActivePageID, Find: term, Limit: &limit, OmitState: true})
		buf, err := json.Marshal(reply)
		if err != nil || strings.Contains(string(buf), "-secret") || strings.Contains(string(buf), large[:50]) {
			t.Fatal("unredacted file metadata")
		}
		var result struct{ Files listing }
		if json.Unmarshal(buf, &result) != nil || result.Files.PageID != *start.ActivePageID {
			t.Fatal("wrong page")
		}
		return result.Files
	}
	find := func(data listing, suffix string) item {
		t.Helper()
		for _, x := range data.Items {
			if strings.HasSuffix(x.URL, suffix) {
				return x
			}
		}
		t.Fatalf("missing file %q from %+v", suffix, data.Items)
		return item{}
	}
	filesAt := func(site string) listing {
		t.Helper()
		for until := time.Now().Add(6 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			all := list("", 500)
			for _, x := range all.Items {
				if strings.HasSuffix(x.URL, "/stream") && x.Outcome == "loaded" && all.Site == site {
					return all
				}
			}
		}
		t.Fatal("network history never settled")
		return listing{}
	}
	all := filesAt(one.URL)
	if all.URL != one.URL+"/" || len(all.Items) < 7 || all.Items[0].URL != files.URL+"/feed.bin" {
		t.Fatalf("unexpected current files: %+v", all)
	}
	for _, suffix := range []string{"/shared.js", "/poster"} {
		entry := find(all, suffix)
		if entry.Outcome != "blocked" || entry.TransferBytes == nil || *entry.TransferBytes != 0 || entry.BodyBytes != nil {
			t.Fatalf("wrong block record: %+v", entry)
		}
	}
	first := all.Items[0]
	if first.TransferBytes == nil || *first.TransferBytes < int64(len(large)) || first.BodyBytes == nil || *first.BodyBytes != int64(len(large)) || first.BlockRule == nil || first.BlockRule.Site == nil || *first.BlockRule.Site != one.URL || first.BlockRule.Pattern != files.URL+"/feed.bin" {
		t.Fatalf("wrong size or rule: %+v", first)
	}
	if stream := find(all, "/stream"); stream.BodyBytes == nil || *stream.BodyBytes != 9100 {
		t.Fatalf("wrong chunked body: %+v", stream)
	}
	if small := list("SHARED.JS", 1); small.Total != all.Total || small.Matched != 1 || len(small.Items) != 1 {
		t.Fatalf("filter: %+v", small)
	}
	visit := func(url string) {
		run(domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "navigate", URL: url}})
	}
	visit(two.URL)
	wait("true")
	if sharedHits.Load() != 1 || posterHits.Load() != 2 {
		t.Fatalf("other site missed the shared file: script=%d images=%d", sharedHits.Load(), posterHits.Load())
	}
	later := filesAt(two.URL)
	if x := find(later, "/shared.js"); x.Outcome != "loaded" || x.TransferBytes == nil || *x.TransferBytes <= 0 {
		t.Fatalf("wrong loaded record: %+v", x)
	}
	if x := find(later, "/logo"); x.Outcome != "placeholder" || x.TransferBytes == nil || *x.TransferBytes != 0 {
		t.Fatalf("wrong placeholder record: %+v", x)
	}
	visit(two.URL + "/fresh")
	fresh := list("", 500)
	if fresh.URL != two.URL+"/fresh" || find(fresh, "/fresh").BlockRule != nil {
		t.Fatal("current document is missing or blockable")
	}
	for _, x := range fresh.Items {
		if strings.HasPrefix(x.URL, files.URL) {
			t.Fatal("earlier document leaked into the file list")
		}
	}
	run(domain.Command{Type: "session.stop", SessionID: sid})
}

func TestRealPageFilesWaitUsesObservedRequests(t *testing.T) {
	requireNativeChrome(t)
	const payload = "synthetic response for transfer accounting"
	var hits atomic.Int32
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><script>fetch("/held.txt").then(r => r.text())</script>`)
		case "/held.txt":
			hits.Add(1)
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-release:
			}
			io.WriteString(w, payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	ws := newHeadlessTestWorkspace(t)
	ctx, run := testCommands(t, ws)
	session := run(domain.Command{Type: "session.quick", URL: server.URL, Display: domain.DisplayHeadless}).Session
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("the synthetic request did not start")
	}
	cmd := domain.Command{Type: "session.files", SessionID: session.ID, Find: "held.txt", TimeoutMS: new(120), OmitState: true}
	awaiting := run(cmd).Files
	if awaiting.Wait == nil || !awaiting.Wait.TimedOut || awaiting.Wait.Settled || awaiting.Totals.Encoded.PendingCount != 1 || awaiting.Totals.Encoded.Complete {
		t.Fatalf("in-flight body reported as settled: %+v", awaiting)
	}
	close(release)
	cmd.TimeoutMS = new(3000)
	completed := run(cmd).Files
	if completed.Wait == nil || !completed.Wait.Settled || completed.Wait.TimedOut || completed.Totals.Encoded.KnownBytes < int64(len(payload)) ||
		!completed.Totals.Encoded.Complete || completed.ByResource["fetch"].Decoded.MeasuredBytes != int64(len(payload)) {
		t.Fatalf("completed body accounting: %+v", completed)
	}
	if hits.Load() != 1 {
		t.Fatalf("accounting fetched the resource again: %d requests", hits.Load())
	}
	run(domain.Command{Type: "session.stop", SessionID: session.ID})
}
