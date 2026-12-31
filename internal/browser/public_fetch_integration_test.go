package browser

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestPublicFetchThroughWorkspace(t *testing.T) {
	requireNativeChrome(t)
	var requested, conditional, normal atomic.Int32
	canceled := make(chan struct{})
	var updated, disconnected atomic.Bool
	const body = `{"product":"local sample","available":true}`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Set-Cookie", "sample=local; Path=/; HttpOnly")
			io.WriteString(w, `<!doctype html><title>Local sample</title><link rel="icon" href="data:,"><main>Inventory</main>`)
			return
		}
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=180")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Vary", "Accept-Encoding")
		if r.URL.Path == "/malformed" {
			_, _ = w.Write([]byte{0xff, 0xff, 0xff})
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-time.After(4 * time.Second):
			}
			return
		}
		if r.URL.Path == "/partial-post" {
			if r.Method == "POST" {
				disconnected.Store(true)
				w.Header().Set("Content-Length", "200")
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				io.WriteString(w, "partial")
				return
			}
			if disconnected.Load() {
				io.WriteString(w, "2")
			} else {
				io.WriteString(w, "1")
			}
			return
		}
		if r.URL.Path == "/mutable" {
			if r.Method == "POST" {
				updated.Store(true)
				w.WriteHeader(204)
				return
			}
			if updated.Load() {
				io.WriteString(w, `{"version":2}`)
			} else {
				io.WriteString(w, `{"version":1}`)
			}
			return
		}
		if r.URL.Path == "/unicode" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, "αβγδε")
			return
		}
		if r.URL.Path == "/original" {
			if r.Header.Get("Cookie") != "" {
				normal.Add(1)
			}
			io.WriteString(w, body)
			return
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Error("anonymous read included credential or referrer")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/item":
			requested.Add(1)
		case "/validate":
			w.Header().Set("Cache-Control", "public, max-age=0")
			w.Header().Set("ETag", `"first"`)
			if r.Header.Get("If-None-Match") == `"first"` {
				conditional.Add(1)
				w.Header().Set("Cache-Control", "public, max-age=60")
				w.WriteHeader(304)
				return
			}
		case "/private":
			w.Header().Set("Cache-Control", "private, max-age=60")
		case "/cookie":
			w.Header().Set("Set-Cookie", "must-not-reuse=yes; HttpOnly")
		case "/vary":
			w.Header().Set("Vary", "Cookie")
		case "/error":
			w.WriteHeader(429)
			io.WriteString(w, body)
			return
		case "/interstitial":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<title>Verify you are human</title>")
			return
		case "/redirect":
			http.Redirect(w, r, "/item", http.StatusFound)
			return
		case "/bounded":
			io.WriteString(w, "αβγδε")
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		_, _ = io.WriteString(z, body)
		_ = z.Close()
	}))
	t.Cleanup(site.Close)
	ws := newHeadlessTestWorkspace(t)
	ctx, run := testCommands(t, ws)
	open := func() string {
		t.Helper()
		c := run(domain.Command{Type: "session.quick", Display: domain.DisplayHeadless, URL: site.URL + "/", Engine: "chromium", AllowedOrigins: &[]string{site.URL}, OmitState: true})
		return c.Session.ID
	}
	a := open()
	mk := func(id, path string, public bool, limit int) domain.Command {
		input := domain.FetchInput{URL: site.URL + path}
		if public {
			input.Cache = "public"
		}
		if limit != 0 {
			input.MaxBytes = &limit
		}
		raw, _ := json.Marshal(input)
		return domain.Command{Type: "session.fetch", SessionID: id, Input: raw, OmitState: true}
	}
	read := func(id, path, want string) *domain.FetchResult {
		t.Helper()
		r := run(mk(id, path, true, 0)).Fetch
		if r == nil || r.CacheStatus != want {
			t.Fatalf("%s: expected %s, got %+v", path, want, r)
		}
		return r
	}
	if response := run(mk(a, "/original", false, 0)).Fetch; response.Body != body || response.CacheStatus != "" || normal.Load() != 1 {
		t.Fatal("original credentialed read changed")
	}
	unicode := run(mk(a, "/unicode", false, 5)).Fetch
	if !unicode.Truncated || unicode.Body != "αβ" || unicode.Bytes != 4 || unicode.ContentEncoding != "identity" {
		t.Fatalf("ordinary bounded response split a UTF-8 character: bytes=%d, truncated=%v, encoding=%q", unicode.Bytes, unicode.Truncated, unicode.ContentEncoding)
	}
	first := read(a, "/item", "miss")
	if first.ContentEncoding != "gzip" || first.Body != body || first.EncodedBytes == nil {
		t.Fatalf("first public response: %+v", first)
	}
	b := open()
	hit := read(b, "/item", "hit")
	if hit.Body != body || requested.Load() != 1 || hit.SavedBytes != *first.EncodedBytes {
		t.Fatalf("cross-session hit: %+v, requests %d", hit, requested.Load())
	}
	read(b, "/validate", "miss")
	read(a, "/validate", "revalidated")
	read(a, "/validate", "hit")
	if conditional.Load() != 1 {
		t.Fatal("missing validator")
	}
	for _, path := range []string{"/private", "/cookie", "/vary", "/error", "/interstitial"} {
		read(a, path, "bypass")
		read(b, path, "bypass")
	}
	partial := run(mk(a, "/bounded", true, 5)).Fetch
	if !partial.Truncated || partial.Body != "αβ" || partial.Bytes != 4 || partial.CacheStatus != "bypass" {
		t.Fatalf("partial read: %+v", partial)
	}
	for _, path := range []string{"/redirect", "/item?", "/item?test=1", "/item#test"} {
		if _, err := ws.Execute(ctx, mk(a, path, true, 0), domain.Principal{Kind: "human", ID: "test-operator"}); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	stats := run(domain.Command{Type: "cache.stats", OmitState: true}).CacheStats
	if stats.Hits != 2 || stats.Revalidated != 1 || stats.Bypassed != 11 || stats.Entries != 2 || stats.StoredBytes == 0 || stats.SavedBytes <= 0 {
		t.Fatalf("stats: %+v", stats)
	}
	if _, err := ws.Execute(ctx, mk(a, "/malformed", true, 0), domain.Principal{Kind: "human", ID: "test-operator"}); err == nil {
		t.Fatal("accepted malformed data")
	}
	select {
	case <-canceled:
	case <-time.After(1500 * time.Millisecond):
		t.Error("invalid response still downloading")
	}
	read(a, "/mutable", "miss")
	post := mk(b, "/mutable", false, 0)
	post.Input, _ = json.Marshal(domain.FetchInput{URL: site.URL + "/mutable", Method: "POST", Body: "change"})
	if result := run(post).Fetch; result.Status != 204 {
		t.Fatal("ordinary POST failed")
	}
	if refreshed := read(a, "/mutable", "miss"); refreshed.Body != `{"version":2}` {
		t.Fatal("stale content after successful update")
	}
	read(a, "/partial-post", "miss")
	post.Input, _ = json.Marshal(domain.FetchInput{URL: site.URL + "/partial-post", Method: "POST", Body: "change"})
	if _, err := ws.Execute(ctx, post, domain.Principal{Kind: "human", ID: "test-operator"}); err == nil || !disconnected.Load() {
		t.Fatal("expected incomplete POST reply after the response began")
	}
	if refreshed := read(a, "/partial-post", "miss"); refreshed.Body != "2" {
		t.Fatal("cached data survived interrupted write result")
	}
	// Repopulate the entry if broader origin invalidation has removed it.
	run(mk(a, "/item", true, 0))
	policy, _ := json.Marshal(map[string]any{"pageLoading": domain.PageLoading{Rules: []domain.ResourceRule{{Action: "block", Resource: "fetch", Pattern: "*"}}}})
	run(domain.Command{Type: "session.pageLoading", SessionID: b, Input: policy, OmitState: true})
	if _, err := ws.Execute(ctx, mk(b, "/item", true, 0), domain.Principal{Kind: "human", ID: "test-operator"}); err == nil {
		t.Fatal("cache hit ignored a blocking load rule")
	}
}
