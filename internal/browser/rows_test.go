package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestRealLiveRowPages(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><main>
    <article hidden class="entry">Hidden</article>
    <article class="entry" style="height:10px"> </article>
    <article class="entry"><a href="/a">First</a><span style="opacity:0">Confidential</span></article>
    <article class="entry"><a href="/a">First</a></article>
    <article class="entry"><textarea autocomplete="current-password">Secret</textarea>Last</article>
    <article class="huge">`+strings.Repeat("x", 7999)+`🗒️</article>
    <iframe srcdoc="<div class='entry'>Child</div>"></iframe>
    <button id="change" onclick="document.querySelector('a').textContent='Updated';document.querySelector('article').remove()">Change</button>
  </main>`)
	}))
	defer site.Close()
	ws := newHeadlessTestWorkspace(t)
	ctx, _ := testCommands(t, ws)
	agent := domain.Principal{Kind: "agent", ID: "rows-test", CredentialID: "test-grant"}
	started, err := ws.Execute(ctx, domain.Command{Type: "session.quick", URL: site.URL, Display: domain.DisplayHeadless, AllowedOrigins: &[]string{site.URL}}, agent)
	if err != nil {
		t.Fatal(err)
	}
	sid, lease := started.Data.Session.ID, started.Data.Lease
	read := func(selector string, offset, limit int) *domain.RowPage {
		t.Helper()
		raw, err := json.Marshal(domain.RowQuery{Selector: selector, Offset: offset, Limit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		result, err := ws.Execute(ctx, domain.Command{Type: "session.rows", SessionID: sid, Lease: lease, Input: raw, OmitState: true}, agent)
		if err != nil {
			t.Fatal(err)
		}
		rows := result.Data.Rows
		if result.State != nil || result.Data.Collection != nil || rows == nil || rows.Generation != lease.Generation || rows.Items == nil || rows.PageID == "" || rows.SourceURL != site.URL+"/" || rows.CapturedAt == "" {
			t.Fatalf("missing row page or unexpected state: %+v", rows)
		}
		return rows
	}
	invalidations := ws.SubscribeEvents("", agent, func(e workspace.WorkspaceEvent, _ domain.Principal) (workspace.WorkspaceEvent, bool) {
		return e, e.Type == "state" && e.Data["command"] == "session.rows"
	})
	defer invalidations.Close()
	first := read(".entry", 0, 2)
	select {
	case <-invalidations.Events():
		t.Fatal("transient read triggered a workspace refresh")
	default:
	}
	if first.Matched != 5 || first.Scanned != 4 || first.NextOffset == nil || *first.NextOffset != 4 || len(first.Items) != 2 {
		t.Fatalf("incorrect first window: %+v", first)
	}
	for _, item := range first.Items {
		if item.Text != "First" || item.Href == nil || *item.Href != site.URL+"/a" || item.Truncated {
			t.Fatalf("visibility or duplicate handling: %+v", item)
		}
	}
	last := read("main > article.entry", *first.NextOffset, 2)
	if last.Matched != 5 || last.Scanned != 1 || last.NextOffset != nil || len(last.Items) != 1 || last.Items[0].Text != "Last" {
		t.Fatalf("bad continuation or sensitive text: %+v", last)
	}
	empty := read(".entry", 30, 2)
	if empty.NextOffset != nil || len(empty.Items) != 0 || empty.Scanned != 0 || empty.Matched != 5 {
		t.Fatalf("out of range: %+v", empty)
	}
	clipped := read(".huge", 0, 1)
	if len(clipped.Items) != 1 || !clipped.Items[0].Truncated || clipped.Items[0].Text != strings.Repeat("x", 7999) {
		t.Error("missing truncation or broken Unicode boundary")
	}
	_, err = ws.Execute(ctx, domain.Command{Type: "session.act", SessionID: sid, Lease: lease, RequestID: "update-rows", Action: &domain.BrowserAction{Type: "click", Selector: "#change"}, OmitState: true}, agent)
	if err != nil {
		t.Fatal(err)
	}
	updated := read(".entry", 0, 1)
	if updated.Matched != 4 || len(updated.Items) != 1 || updated.Items[0].Text != "Updated" {
		t.Fatalf("stale content: %+v", updated)
	}
	state, err := ws.State(ctx)
	if err != nil || len(state.Collections) != 0 {
		t.Fatalf("a live read created a saved collection: %v", err)
	}
}

func TestRowReadBoundsAndVisibility(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><main>
   <section style="opacity:0"><p class="test">Transparent ancestor</p></section>
   <p class="test" style="visibility:hidden">Hidden</p>
   <p class="test" style="height:0">Zero area</p>
   <a class="test" href="https://test-user:password@example.test/public">Visit</a>
   <p class="test"><span style="opacity:0"><a href="/private">Hidden</a></span><a href="/visible">Visible</a></p>
   <p class="test"><a href="/too-long">Too long</a></p>
   <div class="protected">Public<span autocomplete="one-time-code"><a class="nested" href="/protected">Private</a></span><a href="/public">Link</a></div>
   <form><input name="parentElement" type="password"><p class="label">Public form instructions</p></form>
   <form autocomplete="one-time-code"><input name="nodeType"><p class="protected-label">Private form</p></form>
   <form><input name="getAttribute"><p class="ordinary-label">Ordinary form</p></form>
   <article id="review-group" class="grouped">Before<form autocomplete="one-time-code"><button name="nextSibling">Protected caption</button><input value="Protected input"></form>After</article>
   <article class="grouped">Head<form><input type="password" name="firstChild"><p>Middle</p></form>Tail</article>
   <form class="form-root"><input name="nodeType" type="password"><p>Form instructions</p></form>
   <section id="many"></section>
   <script>
   document.querySelector('a[href="/too-long"]').href="/"+'x'.repeat(9000);
   document.querySelector('#many').innerHTML='<span class="match" hidden>skip</span>'.repeat(5000)+'<p class="match">Last</p>'+
      Array.from({length:100},(_,i)=>'<div class="long">'+i+':'+ 'z'.repeat(7900)+'</div>').join('')
   </script></main>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx := t.Context()
	r, _, err := startSession(t, root, ctx, "bounded-rows", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	read := func(selector string, offset int) domain.RowPage {
		t.Helper()
		rows, err := r.Rows(ctx, "bounded-rows", domain.RowQuery{Selector: selector, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	visible := read(".test", 0)
	if visible.Matched != 6 || len(visible.Items) != 3 || visible.Items[0].Href == nil || *visible.Items[0].Href != "https://example.test/public" || visible.Items[1].Href == nil || *visible.Items[1].Href != site.URL+"/visible" || visible.Items[1].Text != "Visible" || visible.Items[2].Href != nil || !visible.Items[2].Truncated {
		t.Errorf("incorrect visibility, link privacy or bounds, %d of %d", len(visible.Items), visible.Matched)
	}
	protected := read(".protected", 0)
	if len(protected.Items) != 1 || protected.Items[0].Text != "Public Link" || protected.Items[0].Href == nil || *protected.Items[0].Href != site.URL+"/public" {
		t.Error("row included a link or text from a protected subtree")
	}
	if nested := read(".nested", 0); nested.Matched != 1 || len(nested.Items) != 0 {
		t.Error("a direct selector read through a protected ancestor")
	}
	if label := read(".label", 0); len(label.Items) != 1 || label.Items[0].Text != "Public form instructions" {
		t.Error("a named form field replaced the actual container")
	}
	if data := read(".protected-label", 0); data.Matched != 1 || len(data.Items) != 0 {
		t.Error("failed to honor the containing form's protected setting")
	}
	if data := read(".ordinary-label", 0); len(data.Items) != 1 || data.Items[0].Text != "Ordinary form" {
		t.Error("ordinary named fields prevented inspecting public content")
	}
	grouped := read(".grouped", 0)
	if len(grouped.Items) != 2 || grouped.Items[0].Text != "Before After" || grouped.Items[1].Text != "Head Middle Tail" {
		t.Error("named controls changed the public text of an enclosing record")
	}
	if form := read(".form-root", 0); len(form.Items) != 1 || form.Items[0].Text != "Form instructions" {
		t.Error("a form root with named controls omitted its public instructions")
	}
	observation, err := r.Observe(ctx, "bounded-rows", "", domain.ObserveOptions{Scope: &domain.ObservationScope{Selector: "#review-group"}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(observation)
	if err != nil || strings.Contains(string(wire), "Protected caption") || strings.Contains(string(wire), "Protected input") || !strings.Contains(observation.Text, "Before After") {
		t.Fatal("row and observation disagree about the protected part of the same group")
	}
	hidden := read(".match", 0)
	if hidden.NextOffset == nil || *hidden.NextOffset != 5000 || hidden.Scanned != 5000 || len(hidden.Items) != 0 {
		t.Fatal("empty page must advance through hidden matches")
	}
	last := read(".match", *hidden.NextOffset)
	if last.NextOffset != nil || last.Scanned != 1 || len(last.Items) != 1 || last.Items[0].Text != "Last" {
		t.Fatal("bounded scan skipped its continuation")
	}
	part := read(".long", 0)
	if part.NextOffset == nil || len(part.Items) == 0 || *part.NextOffset != len(part.Items) {
		t.Fatal("expected a resumable response size limit")
	}
	rest := read(".long", *part.NextOffset)
	if len(rest.Items)+len(part.Items) != 100 || !strings.HasPrefix(rest.Items[0].Text, fmt.Sprint(len(part.Items))+":") || rest.NextOffset != nil {
		t.Fatal("the first row over the response budget was lost or repeated")
	}
}

func TestLiveRowsAndObservationsRespectComponentBoundaries(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><section id="review">
    <form autocomplete="one-time-code"><div id="protected-host"></div></form>
    <div id="public-host"></div>
    <div id="distributed">Private slot text <span class="distributed"><a href="/private">Private link</a></span></div>
    <a class="distributed" href="/public">Visible link</a>
    <form data-record><input name="contains"><span data-record>Keep once</span></form>
    </section>
    <div id="budget"><button>Before</button><div id="projected">`+strings.Repeat("<span></span>", domain.ObservationMaxCandidates+1)+`</div><button>Beyond</button></div>
    <div id="exact">`+strings.Repeat("<span hidden></span>", domain.ObservationMaxCandidates-2)+`<button>Last</button></div>
    <script>
    const mount=(id,html)=>{const root=document.getElementById(id).attachShadow({mode:"open"});root.innerHTML=html;return root};
    const nested=mount("protected-host",'<div id="inner"></div>');
    nested.querySelector("#inner").attachShadow({mode:"open"}).innerHTML='<input value="Private component"><button>Private button</button>';
    mount("public-host",'<input value="Visible component">');
    mount("distributed",'<form autocomplete="cc-number"><slot></slot></form>');
    mount("projected",'<form autocomplete="one-time-code"><slot></slot></form>');
    </script>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx := t.Context()
	const id = "component-rows"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("component and slot contents", func(t *testing.T) {
		view, err := r.Observe(ctx, id, "", domain.ObserveOptions{Scope: &domain.ObservationScope{Selector: "#review"}})
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(view)
		if err != nil || strings.Contains(string(wire), "Private ") || !strings.Contains(string(wire), "Visible component") || !strings.Contains(view.Text, "Visible link") {
			t.Fatal("protected component content escaped or a public sibling was lost")
		}
	})
	t.Run("distributed links", func(t *testing.T) {
		page, err := r.Rows(ctx, id, domain.RowQuery{Selector: ".distributed"})
		if err != nil || page.Matched != 2 || len(page.Items) != 1 || page.Items[0].Text != "Visible link" || page.Items[0].Href == nil || *page.Items[0].Href != site.URL+"/public" {
			t.Fatal("distributed rows did not respect their surrounding control", err)
		}
	})
	t.Run("default selection with named fields", func(t *testing.T) {
		capture, err := r.Extract(ctx, id, domain.ExtractInput{})
		if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "Keep once" {
			t.Fatal("nested matches inside the form must be collected once", err)
		}
	})
	t.Run("filtered candidates count toward the traversal limit", func(t *testing.T) {
		for _, tc := range []struct {
			selector, button string
			limited          bool
		}{{"#budget", "Before", true}, {"#exact", "Last", false}} {
			view, err := r.Observe(ctx, id, "", domain.ObserveOptions{Scope: &domain.ObservationScope{Selector: tc.selector}, InteractiveOnly: new(true)})
			if err != nil || view.Coverage == nil || slices.Contains(view.Coverage.LimitedBy, "candidates") != tc.limited || len(view.Elements) != 1 || view.Elements[0].Name != tc.button {
				t.Errorf("%s: incorrect observation boundary, elements=%d, coverage=%v, err=%v", tc.selector, len(view.Elements), view.Coverage, err)
			}
		}
	})
}

func TestLiveRowsRecheckOriginAndDocument(t *testing.T) {
	requireNativeChrome(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<!doctype html><article>Allowed page %s</article>`, r.URL.Path)
	}))
	defer origin.Close()
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><article>Other origin</article>`)
	}))
	defer outside.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx := t.Context()
	r, _, err := startSession(t, root, ctx, "live-rows-scope", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, StartURL: origin.URL + "/start"})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, "live-rows-scope", []string{origin.URL}); err != nil {
		t.Fatal(err)
	}
	read := func() (domain.RowPage, error) {
		return r.Rows(ctx, "live-rows-scope", domain.RowQuery{Selector: "article"})
	}
	first, err := read()
	if err != nil || len(first.Items) != 1 || first.Items[0].Text != "Allowed page /start" {
		t.Fatal("initial rows", err)
	}
	navigate := func(url string) {
		t.Helper()
		if e := r.Act(domain.HumanInputContext(ctx), "live-rows-scope", domain.BrowserAction{Type: "navigate", URL: url}); e != nil {
			t.Fatal(e)
		}
	}
	navigate(origin.URL + "/next")
	second, err := read()
	if err != nil || second.Revision == first.Revision || len(second.Items) != 1 || second.Items[0].Text != "Allowed page /next" {
		t.Fatal("row reader carried over old document", err)
	}
	stale := domain.WithExpectedTarget(ctx, domain.ExpectedTarget{Generation: 1, PageID: first.PageID, Revision: first.Revision})
	if data, err := r.Rows(stale, "live-rows-scope", domain.RowQuery{Selector: "article"}); reviewBrowserCode(err) != "stale_target" || len(data.Items) != 0 {
		t.Fatal("stale target returned content", err)
	}
	navigate(outside.URL)
	if data, err := read(); reviewBrowserCode(err) != "scope_violation" || len(data.Items) != 0 || data.SourceURL != "" {
		t.Fatal("cross-origin read returned content", err)
	}
}

// The active document may answer before the last target in a session
// commits. Its CDP target must still exist at the end of that wait.
func TestLiveRowsRejectClosedTargetDuringFinalScopeCheck(t *testing.T) {
	const origin = "https://example.test"
	checked := make(chan struct{})
	listings := 0
	peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, _ any) ([]byte, error) {
		switch method {
		case "Target.attachToTarget":
			return []byte(`{"sessionId":"child-session"}`), nil
		case "Runtime.callFunctionOn":
			return []byte(`{"result":{"type":"object","value":{"items":[{"text":"old"}],"sourceUrl":"https://example.test/","matched":1,"scanned":1}}}`), nil
		case "Page.getFrameTree":
			return []byte(`{"frameTree":{"frame":{"id":"child","loaderId":"current","securityOrigin":"https://example.test","url":"https://example.test/"}}}`), nil
		case "Runtime.evaluate":
			select {
			case <-checked:
			default:
				close(checked)
			}
			return []byte(`{"result":{"type":"boolean","value":true}}`), nil
		case "Target.getTargets":
			listings++
			if listings == 1 {
				return []byte(`{"targetInfos":[{"targetId":"child","type":"page","url":"https://example.test/"},{"targetId":"other","type":"page","url":""}]}`), nil
			}
			select {
			case <-checked:
				return []byte(`{"targetInfos":[{"targetId":"other","type":"page","url":"https://example.test/new"}]}`), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []byte(`{}`), nil
	}}
	s, target := coordinatorFixture(t, peer, "page", origin)
	// The fixture's call recorder is single-threaded. Return the document
	// replies directly while the browser channel lists targets in parallel.
	s.sendCDP = func(session, method string, args any) func(context.Context) ([]byte, error) {
		return func(ctx context.Context) ([]byte, error) { return peer.call(ctx, session, method, args) }
	}
	page, err := s.browser.PageFromTarget(target.info.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	p := s.addPage(page)
	p.topFrame = "child"
	p.pageEnabled[target.session] = true
	p.documents[p.topFrame] = frameDocument{frame: p.topFrame, target: page.TargetID, session: target.session, origin: origin, url: origin + "/", epoch: 1, backend: 17, world: 10, loaderID: "current"}
	s.runOrigins = map[string]bool{origin: true}
	r := &Runtime{sessions: map[string]*running{"read": s}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	rows, err := r.Rows(ctx, "read", domain.RowQuery{Selector: "p"})
	if p.eventsCancel != nil {
		p.eventsCancel()
	}
	if listings != 2 || reviewBrowserCode(err) != "page_closed" || len(rows.Items) != 0 || rows.SourceURL != "" {
		t.Fatalf("expected closed target after two listings, got listings=%d, rows=%d, error=%v", listings, len(rows.Items), err)
	}
}
