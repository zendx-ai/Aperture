package browser

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestRealReviewedLocalOverrides(t *testing.T) {
	requireNativeChrome(t)
	reports := make(chan string, 12)
	var changed atomic.Bool
	const html = "<!doctype html><title>Original</title><script src=/app.js></script><script src=/not-an-offer.js></script>"
	const script = "document.title+=' script';fetch('/result?title='+encodeURIComponent(document.title))"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "script-src 'self'")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Aperture-Overrides", "allow")
			io.WriteString(w, html)
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			w.Header().Set("X-Aperture-Overrides", "allow")
			if changed.Load() {
				io.WriteString(w, strings.Replace(script, " script", " changed", 1))
			} else {
				io.WriteString(w, script)
			}
		case "/not-an-offer.js":
			w.Header().Set("Content-Type", "application/javascript")
			io.WriteString(w, "/* private script must never enter the editor */")
		case "/result":
			reports <- r.URL.Query().Get("title")
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	w := newHeadlessTestWorkspace(t)
	ctx, run := testCommands(t, w)
	input := &domain.PageLoading{OverrideOrigin: site.URL}
	sid := run(domain.Command{Type: "session.quick", Display: domain.DisplayHeadless, URL: site.URL, PageLoading: input}).Session.ID
	expectTitle := func(want string) {
		t.Helper()
		select {
		case actual := <-reports:
			if actual != want {
				t.Fatalf("saw %q, expected %q", actual, want)
			}
		case <-time.After(12 * time.Second):
			t.Fatalf("did not see %q", want)
		}
	}
	expectTitle("Original script")
	op := func(name string, args map[string]any) domain.Command {
		if args == nil {
			args = map[string]any{}
		}
		args["operation"] = name
		data, e := json.Marshal(args)
		if e != nil {
			t.Fatal(e)
		}
		return domain.Command{Type: "session.overrides", SessionID: sid, OmitState: true, Input: data}
	}
	type entry struct {
		ID, URL, Resource string
		Enabled           bool
		Applied           int
		State             string
	}
	type panel struct {
		Resources []entry
		Preview   *struct {
			ID, Before, After string
			Matches           int
		}
	}
	read := func(c domain.Command) panel {
		t.Helper()
		v := run(c)
		raw, _ := json.Marshal(v)
		var wrapped struct{ Overrides panel }
		if json.Unmarshal(raw, &wrapped) != nil || len(wrapped.Overrides.Resources) != 2 || strings.Contains(string(raw), "private script") {
			t.Fatalf("unexpected override metadata: %.300s", raw)
		}
		return wrapped.Overrides
	}
	list := op("list", nil)
	entries := read(list)
	get := func(p panel, kind string) entry {
		t.Helper()
		for _, record := range p.Resources {
			if record.Resource == kind {
				return record
			}
		}
		t.Fatalf("missing %s", kind)
		return entry{}
	}
	js, doc := get(entries, "script"), get(entries, "document")
	if js.ID == doc.ID || js.URL != site.URL+"/app.js" || doc.URL != site.URL+"/" || entries.Preview != nil {
		t.Fatal("resource scope mismatch")
	}
	reject := func(cmd domain.Command) {
		t.Helper()
		if _, err := w.Execute(ctx, cmd, domain.Principal{Kind: "human", ID: "test-operator"}); err == nil {
			t.Fatalf("expected rejection of %s", cmd.Input)
		}
	}
	reject(op("enable", map[string]any{"previewId": js.ID}))
	reject(op("preview", map[string]any{"sourceId": doc.ID, "mode": "replace", "find": "Missing", "content": "No match"}))
	preview := read(op("preview", map[string]any{"sourceId": doc.ID, "mode": "replace", "find": "Original", "content": "Revised"})).Preview
	if preview == nil || preview.Before != html || preview.After != strings.Replace(html, "Original", "Revised", 1) || preview.Matches != 1 {
		t.Fatalf("invalid replace preview: %+v", preview)
	}
	reload := func(n string) {
		t.Helper()
		run(domain.Command{Type: "session.act", SessionID: sid, RequestID: "test-reload-" + n, Action: &domain.BrowserAction{Type: "reload"}})
	}
	reload("original")
	expectTitle("Original script")
	enable := op("enable", map[string]any{"previewId": preview.ID})
	if !get(read(enable), "document").Enabled {
		t.Fatal("HTML rule not enabled")
	}
	reject(enable)
	modified := strings.Replace(script, " script", " mapped", 1)
	jsPreview := read(op("preview", map[string]any{"sourceId": js.ID, "mode": "map", "content": modified})).Preview
	if jsPreview == nil || jsPreview.Before != script || jsPreview.After != modified {
		t.Fatal("wrong file mapping")
	}
	if !get(read(op("enable", map[string]any{"previewId": jsPreview.ID})), "script").Enabled {
		t.Fatal("script not enabled")
	}
	reload("both")
	expectTitle("Revised mapped")
	applied := read(list)
	if get(applied, "script").Applied != 1 || get(applied, "document").Applied != 1 {
		t.Fatalf("wrong counts: %+v", applied.Resources)
	}
	// Including the same script on a different test site gets its unmodified
	// response and must leave the original site's approved mapping intact.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<title>Other</title><script src="`+site.URL+`/app.js"></script>`)
		case "/result":
			reports <- r.URL.Query().Get("title")
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer other.Close()
	visit := func(id, url string) {
		t.Helper()
		run(domain.Command{Type: "session.act", SessionID: sid, RequestID: "test-visit-" + id, Action: &domain.BrowserAction{Type: "navigate", URL: url}})
	}
	visit("other", other.URL)
	expectTitle("Other script")
	if !get(read(list), "script").Enabled {
		t.Fatal("another origin disabled the approved script")
	}
	visit("back", site.URL)
	expectTitle("Revised mapped")
	changed.Store(true)
	reload("changed")
	expectTitle("Revised changed")
	now := get(read(list), "script")
	if now.ID == js.ID || now.Enabled || now.State != "changed" {
		t.Fatalf("replacement survived a changed source: %+v", now)
	}
	read(op("disable", map[string]any{"sourceId": doc.ID}))
	reload("disabled")
	expectTitle("Original changed")
	state, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(state)
	if strings.Contains(string(body), "document.title+=") || strings.Contains(string(body), preview.ID) {
		t.Fatal("private source or activation handle leaked into workspace state")
	}
	reviewAgain := read(op("preview", map[string]any{"sourceId": doc.ID, "mode": "replace", "find": "Original", "content": "Private draft"})).Preview
	read(op("enable", map[string]any{"previewId": reviewAgain.ID}))
	// Even if the same person takes control, the generation changes. A new
	// controller may not inherit private response text or enabled edits.
	run(domain.Command{Type: "session.takeover", SessionID: sid})
	cleared := run(list).Overrides
	if cleared == nil || len(cleared.Resources) != 0 {
		t.Fatal("controller inherited test responses")
	}
	reject(op("source", map[string]any{"sourceId": doc.ID}))
	reload("after-handoff")
	expectTitle("Original changed")
	run(domain.Command{Type: "session.stop", SessionID: sid})
}

func TestRealOverrideRequestCannotCrossTakeover(t *testing.T) {
	requireNativeChrome(t)
	requested, release, received := make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<title>Delayed fixture</title><script>setTimeout(()=>{const s=document.createElement("script");s.src="/later.js";document.head.append(s)},800)</script>`)
		case "/later.js":
			requested <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("X-Aperture-Overrides", "allow")
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			io.WriteString(w, `fetch("/received")`)
		case "/received":
			received <- struct{}{}
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	w := newHeadlessTestWorkspace(t)
	_, run := testCommands(t, w)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	sid := run(domain.Command{Type: "session.quick", Display: domain.DisplayHeadless, URL: site.URL, PageLoading: &domain.PageLoading{OverrideOrigin: site.URL}}).Session.ID
	select {
	case <-requested:
	case <-time.After(15 * time.Second):
		t.Fatal("delayed script never requested")
	}
	run(domain.Command{Type: "session.takeover", SessionID: sid})
	close(release)
	select {
	case <-received:
	case <-time.After(15 * time.Second):
		t.Fatal("original script did not run")
	}
	result := run(domain.Command{Type: "session.overrides", SessionID: sid, Input: json.RawMessage(`{"operation":"list"}`), OmitState: true}).Overrides
	if result == nil || len(result.Resources) != 0 {
		t.Fatal("earlier controller's request populated the new catalog")
	}
	run(domain.Command{Type: "session.stop", SessionID: sid})
}
