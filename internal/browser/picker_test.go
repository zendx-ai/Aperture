package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestElementPickerCrossFrameShadowRowAndStaleReject(t *testing.T) {
	if testing.Short() {
		t.Skip("browser integration test")
	}
	var underlyingClicks atomic.Int64
	childSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><style>body{margin:0}#innerBtn{display:block;width:180px;height:48px}</style>
<button id="innerBtn" data-testid="cross-origin-btn" onclick="fetch('/clicked')">Inside Frame</button>`)
	}))
	defer childSrv.Close()

	forbiddenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><style>body{margin:0}#secret{display:block;width:180px;height:48px}</style>
<button id="secret">Secret Origin</button>`)
	}))
	defer forbiddenSrv.Close()

	var mainSrv *httptest.Server
	mainSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clicked" {
			underlyingClicks.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/nav2" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<!doctype html><div id="next">Navigated</div>`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, `<!doctype html><style>
body{margin:0;padding:0;font-family:sans-serif}
iframe{display:block;border:0;width:240px;height:60px}
.row-card{height:36px;padding:4px}
#shadowHost{display:block;height:50px}
#autoWrap{height:40px}
#spacer{height:900px}
</style>
<iframe id="child" src="%s"></iframe>
<iframe id="forbidden" src="%s"></iframe>
<div id="shadowHost"></div>
<button id="ember123456" data-testid="stable-action" onclick="fetch('/clicked')">Pick Me</button>
<input id="pw" type="password" value="hunter2" style="display:block;height:32px;width:180px"/>
<div id="cards">
  <article class="product-card"><h3 class="card-title">Item 1</h3><span class="price">$10</span></article>
  <article class="product-card"><h3 class="card-title">Item 2</h3><span class="price">$20</span></article>
  <article class="product-card"><h3 class="card-title">Item 3</h3><span class="price">$30</span></article>
  <article class="product-card"><h3 class="card-title">Item 4</h3><span class="price">$40</span></article>
  <article class="product-card"><h3 class="card-title">Item 5</h3><span class="price">$50</span></article>
  <article class="product-card"><h3 class="card-title">Item 6</h3><span class="price">$60</span></article>
  <article class="product-card"><h3 class="card-title">Item 7</h3><span class="price">$70</span></article>
  <article class="product-card"><h3 class="card-title">Item 8</h3><span class="price">$80</span></article>
  <article class="product-card"><h3 class="card-title">Item 9</h3><span class="price">$90</span></article>
  <article class="product-card"><h3 class="card-title">Item 10</h3><span class="price">$100</span></article>
</div>
<div id="spacer"></div>
<script>
const host = document.getElementById('shadowHost');
const sr = host.attachShadow({mode: 'open'});
sr.innerHTML = '<button class="shadow-btn" style="display:block;width:180px;height:40px">Shadow Action</button>';
window.addEventListener('click', (e) => {
  if (e.target && e.target.id === 'ember123456') fetch('/clicked');
});
</script>`, childSrv.URL, forbiddenSrv.URL)
	}))
	defer mainSrv.Close()

	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	humanCtx := domain.HumanInputContext(ctx)

	const sid = "pick-session"
	r, _, err := startSession(t, root, ctx, sid, domain.Profile{
		Engine:      "chromium",
		Interaction: "instant",
		Viewport:    domain.Viewport{Width: 1000, Height: 700},
		StartURL:    mainSrv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	preview, err := r.PreviewWithMeta(humanCtx, sid, domain.PreviewForPicker)
	if err != nil {
		t.Fatalf("PreviewWithMeta: %v", err)
	}
	if preview.PageID == "" || preview.DocKey == "" || preview.PreviewFrameID == "" {
		t.Fatalf("incomplete preview metadata: %+v", preview)
	}

	overview, err := r.PreviewWithMeta(humanCtx, sid, domain.PreviewForOverview)
	if err != nil || len(overview.Data) == 0 || overview.PageID != preview.PageID || overview.PreviewFrameID != "" || overview.DocKey != "" || overview.CSSWidth != 0 {
		t.Fatalf("overview needs page identity without a picker receipt: %v", err)
	}
	coordsOf := func(expr string) (float64, float64) {
		ev, err := r.Evaluate(ctx, sid, domain.EvaluateInput{World: domain.WorldPage, Expression: expr})
		if err != nil {
			t.Fatal(err)
		}
		var pt struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		}
		if err := json.Unmarshal(ev.Value, &pt); err != nil {
			t.Fatal(err)
		}
		return pt.X, pt.Y
	}

	// 1. Cross-origin iframe element pick returns frame chain and matchCount 1.
	ix, iy := coordsOf(`(() => { const r = document.getElementById('child').getBoundingClientRect(); return {x: r.left + 40, y: r.top + 20}; })()`)
	childOrigin, _ := domain.CanonicalOrigin(childSrv.URL)
	mainOrigin, _ := domain.CanonicalOrigin(mainSrv.URL)
	pickedFrame, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              ix,
			Y:              iy,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
		AllowedOrigins: []string{mainOrigin, childOrigin},
	})
	if err != nil {
		t.Fatalf("cross-origin iframe pick failed: %v", err)
	}
	if len(pickedFrame.Frames) != 1 || len(pickedFrame.Candidates) == 0 {
		t.Fatalf("expected frame chain and candidates, got %+v", pickedFrame)
	}
	c0 := pickedFrame.Candidates[0]
	if c0.Locator.Selector != `[data-testid="cross-origin-btn"]` || !c0.FramesUnique || c0.MatchCount != 1 {
		t.Fatalf("unexpected cross-origin candidate: %+v", c0)
	}

	// Execute saved Task collection using the cross-origin frame locator.
	captured, err := r.CapturePage(humanCtx, sid, domain.PageCaptureInput{
		AllowedOrigins: []string{mainOrigin, childOrigin},
		Limit:          5,
		Collection: domain.CollectionSpec{
			Rows:       c0.Locator.Selector,
			RowsFrames: c0.Locator.Frames,
			Fields: []domain.FieldSpec{
				{Name: "label", Type: "string", Source: domain.FieldSource{Read: "text"}, Required: true, Normalize: "trim"},
			},
			Next: domain.PaginationSpec{Kind: "none"},
		},
	})
	if err != nil || len(captured.Records) != 1 || *captured.Records[0].Fields["label"].Value != "Inside Frame" {
		t.Fatalf("cross-origin Task CapturePage failed: %+v, err=%v", captured, err)
	}

	// 2. Forbidden origin iframe is rejected before reading its DOM.
	fx, fy := coordsOf(`(() => { const r = document.getElementById('forbidden').getBoundingClientRect(); return {x: r.left + 40, y: r.top + 20}; })()`)
	if _, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              fx,
			Y:              fy,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
		AllowedOrigins: []string{mainOrigin, childOrigin},
	}); err == nil {
		t.Fatal("expected forbidden cross-origin iframe pick to fail")
	}

	// 3. Open shadow DOM pick returns shadow: "open" and resolves uniquely.
	sx, sy := coordsOf(`(() => { const r = document.getElementById('shadowHost').getBoundingClientRect(); return {x: r.left + 40, y: r.top + 18}; })()`)
	pickedShadow, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              sx,
			Y:              sy,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
		AllowedOrigins: []string{mainOrigin},
	})
	if err != nil {
		t.Fatalf("open shadow pick failed: %v", err)
	}
	if !pickedShadow.InShadow || len(pickedShadow.Candidates) == 0 || pickedShadow.Candidates[0].Locator.Shadow != "open" {
		t.Fatalf("expected open shadow candidate, got %+v", pickedShadow)
	}

	// 4. Test attribute outranks auto-generated ID (#ember123456) and structural path.
	bx, by := coordsOf(`(() => { const r = document.getElementById('ember123456').getBoundingClientRect(); return {x: r.left + 15, y: r.top + 10}; })()`)
	pickedBtn, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              bx,
			Y:              by,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
	})
	if err != nil {
		t.Fatalf("auto-id button pick failed: %v", err)
	}
	testIdx, autoIdx := -1, -1
	for i, c := range pickedBtn.Candidates {
		if c.Kind == "testid" && testIdx == -1 {
			testIdx = i
		}
		if c.Kind == "auto-id" && autoIdx == -1 {
			autoIdx = i
		}
	}
	if testIdx == -1 || autoIdx == -1 || testIdx >= autoIdx {
		t.Fatalf("expected testid candidate ranked before auto-id: candidates=%+v", pickedBtn.Candidates)
	}

	// 5. 10 repeating cards yield rowSuggestion with count 10, 3 previews, and relative field suggestions.
	rx, ry := coordsOf(`(() => { const r = document.querySelector('#cards article .card-title').getBoundingClientRect(); return {x: r.left + 10, y: r.top + 5}; })()`)
	pickedRow, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              rx,
			Y:              ry,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
	})
	if err != nil {
		t.Fatalf("repeating row pick failed: %v", err)
	}
	if len(pickedRow.RowSuggestions) == 0 || pickedRow.RowSuggestions[0].Count != 10 || len(pickedRow.RowSuggestions[0].Previews) != 3 || len(pickedRow.RowSuggestions[0].Fields) == 0 {
		t.Fatalf("expected rowSuggestion count 10 + 3 previews + fields, got %+v", pickedRow.RowSuggestions)
	}

	// 6. Stale preview after scrolling (and after navigation) must be rejected without touching the page.
	if _, err := r.Evaluate(ctx, sid, domain.EvaluateInput{World: domain.WorldPage, Expression: `window.scrollTo(0, 250); window.scrollY`}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: preview.PageID,
		Point: &domain.PickPoint{
			X:              bx,
			Y:              by,
			PageID:         preview.PageID,
			DocKey:         preview.DocKey,
			PreviewFrameID: preview.PreviewFrameID,
		},
	}); err == nil {
		t.Fatal("expected scrolled stale preview to be rejected")
	}

	// Fresh scrolled preview picks correctly using viewport coordinates.
	scrolledPreview, err := r.PreviewWithMeta(humanCtx, sid, domain.PreviewForPicker)
	if err != nil {
		t.Fatal(err)
	}
	card6X, card6Y := coordsOf(`(() => { const r = document.querySelectorAll('#cards article .card-title')[5].getBoundingClientRect(); return {x: r.left + 10, y: r.top + 5}; })()`)
	pickedScrolled, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: scrolledPreview.PageID,
		Point: &domain.PickPoint{
			X:              card6X,
			Y:              card6Y,
			PageID:         scrolledPreview.PageID,
			DocKey:         scrolledPreview.DocKey,
			PreviewFrameID: scrolledPreview.PreviewFrameID,
		},
	})
	if err != nil || !slices.ContainsFunc(pickedScrolled.RowSuggestions, func(rs domain.PickRowSuggestion) bool { return rs.Count == 10 }) {
		t.Fatalf("scrolled preview pick failed: picked=%+v err=%v", pickedScrolled, err)
	}

	// Non-human pick is refused.
	if _, err := r.Pick(ctx, sid, domain.PickInput{
		PageID: scrolledPreview.PageID,
		Point: &domain.PickPoint{
			X:              card6X,
			Y:              card6Y,
			PageID:         scrolledPreview.PageID,
			DocKey:         scrolledPreview.DocKey,
			PreviewFrameID: scrolledPreview.PreviewFrameID,
		},
	}); err == nil {
		t.Fatal("expected non-human pick to be refused")
	}

	// Underlying website never received any click event during picking.
	if got := underlyingClicks.Load(); got != 0 {
		t.Fatalf("picking triggered %d underlying website clicks; expected 0", got)
	}

	// 7. Navigation renders old scrolled preview stale too.
	if err := r.Act(humanCtx, sid, domain.BrowserAction{Type: "navigate", URL: mainSrv.URL + "/nav2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: scrolledPreview.PageID,
		Point: &domain.PickPoint{
			X:              card6X,
			Y:              card6Y,
			PageID:         scrolledPreview.PageID,
			DocKey:         scrolledPreview.DocKey,
			PreviewFrameID: scrolledPreview.PreviewFrameID,
		},
	}); err == nil {
		t.Fatal("expected navigated stale preview to be rejected")
	}

	// 8. Same-origin iframe point pick + observation Ref pick inside iframe + row-relative Within field pick.
	sameOriginMux := http.NewServeMux()
	sameOriginMux.HandleFunc("/child.html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><body style="margin:0"><button id="same-inner-btn" data-testid="same-origin-btn" style="width:120px;height:40px">Inner Button</button></body></html>`)
	})
	sameOriginMux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><body style="margin:0;padding:0">
		<iframe id="same-frame" src="/child.html" style="position:absolute;left:20px;top:30px;width:220px;height:80px;border:0"></iframe>
		<div id="grid" style="margin-top:140px">
		  <article class="item-row"><h4 class="item-title">One</h4></article>
		  <article class="item-row"><h4 class="item-title">Two</h4></article>
		</div>
		<div id="outside-el" style="margin-top:20px">Outside</div>
		</body></html>`)
	})
	sameSrv := httptest.NewServer(sameOriginMux)
	defer sameSrv.Close()

	if err := r.Act(humanCtx, sid, domain.BrowserAction{Type: "navigate", URL: sameSrv.URL + "/page"}); err != nil {
		t.Fatal(err)
	}
	samePreview, err := r.PreviewWithMeta(humanCtx, sid, domain.PreviewForPicker)
	if err != nil {
		t.Fatal(err)
	}
	samePicked, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: samePreview.PageID,
		Point: &domain.PickPoint{
			X:              60,
			Y:              50,
			PageID:         samePreview.PageID,
			DocKey:         samePreview.DocKey,
			PreviewFrameID: samePreview.PreviewFrameID,
		},
	})
	if err != nil {
		t.Fatalf("same-origin iframe point pick failed: %v", err)
	}
	if len(samePicked.Frames) != 1 || len(samePicked.Candidates) == 0 || samePicked.Candidates[0].Locator.Selector != `[data-testid="same-origin-btn"]` {
		t.Fatalf("expected same-origin iframe candidate + frame chain, got %+v", samePicked)
	}

	// Ref pick inside iframe must reconstruct frames chain (not drop bare observation frame index).
	obs, err := r.Observe(humanCtx, sid, samePreview.PageID)
	if err != nil {
		t.Fatal(err)
	}
	var frameBtnRef string
	for _, el := range obs.Elements {
		if el.Tag == "button" && len(el.Frame.Path) > 0 {
			frameBtnRef = el.Ref
			break
		}
	}
	if frameBtnRef == "" {
		t.Fatalf("expected iframe button ref in observation: %+v", obs.Elements)
	}
	refPicked, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: samePreview.PageID,
		Ref:    frameBtnRef,
	})
	if err != nil {
		t.Fatalf("ref pick inside iframe failed: %v", err)
	}
	if len(refPicked.Frames) != 1 || len(refPicked.Candidates) == 0 || refPicked.Candidates[0].Locator.Selector != `[data-testid="same-origin-btn"]` {
		t.Fatalf("expected ref pick inside iframe to reconstruct frame chain, got %+v", refPicked)
	}

	// Within row pick returns row-relative selector (and rejects element outside rows).
	pageObj, _ := r.get(sid)
	pg, _ := pageObj.current(samePreview.PageID)
	evalPt := func(expr string) (float64, float64) {
		val, err := pg.page.Eval(expr)
		if err != nil {
			t.Fatal(err)
		}
		return val.Value.Get("x").Num(), val.Value.Get("y").Num()
	}
	tx, ty := evalPt(`() => { const r = document.querySelector('#grid .item-row h4').getBoundingClientRect(); return {x: r.left + 8, y: r.top + 6}; }`)
	fieldPicked, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: samePreview.PageID,
		Within: &domain.TaskLocator{Selector: "#grid article.item-row"},
		Point: &domain.PickPoint{
			X: tx, Y: ty, PageID: samePreview.PageID, DocKey: samePreview.DocKey, PreviewFrameID: samePreview.PreviewFrameID,
		},
	})
	if err != nil {
		t.Fatalf("row-relative field pick failed: %v", err)
	}
	if len(fieldPicked.Candidates) == 0 || fieldPicked.Candidates[0].Locator.Selector != "h4.item-title" || fieldPicked.Candidates[0].MatchCount != 1 {
		t.Fatalf("expected row-relative candidate h4.item-title with matchCount=1 across rows, got %+v", fieldPicked.Candidates)
	}
	ox, oy := evalPt(`() => { const r = document.querySelector('#outside-el').getBoundingClientRect(); return {x: r.left + 8, y: r.top + 6}; }`)
	outPicked, err := r.Pick(humanCtx, sid, domain.PickInput{
		PageID: samePreview.PageID,
		Within: &domain.TaskLocator{Selector: "#grid article.item-row"},
		Point: &domain.PickPoint{
			X: ox, Y: oy, PageID: samePreview.PageID, DocKey: samePreview.DocKey, PreviewFrameID: samePreview.PreviewFrameID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(outPicked.Candidates) != 0 {
		t.Fatalf("expected empty candidates when picking outside configured row, got %+v", outPicked.Candidates)
	}
}
