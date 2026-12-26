package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
)

func TestRealExtractUsefulBoundedRecords(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if request.URL.Path == "/frame" {
			fmt.Fprint(w, `<p class="frame-only" data-record>Frame content</p>`)
			return
		}
		if request.URL.Path == "/xml" {
			w.Header().Set("Content-Type", "application/xhtml+xml; charset=utf-8")
			fmt.Fprint(w, `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Form</title></head><body>
				<input type="PassWord" aria-label="Key" value="SYNTHETIC-PRIVATE-FIELD" />
				<input type="text" aria-label="Search" value="Public search" />
			</body></html>`)
			return
		}
		fmt.Fprint(w, `<!doctype html><main><article><p>Nested paragraph</p><ul><li>Nested item</li></ul></article><p>Standalone paragraph</p></main><section id="rows"><div class="row" style="height:20px"> </div><div class="row" hidden>Hidden</div><a class="row" style="display:block;height:20px" href="/link"></a><div class="row">Useful 中文</div></section><div id="long">`+strings.Repeat("x", 7999)+`😀tail</div>`)
		fmt.Fprint(w, `<iframe src="/frame"></iframe>
        <div class="private-row" style="height:20px"><span hidden>Hidden content</span></div>
        <div style="opacity:0"><span class="private-row">Transparent text</span></div>
        <section class="private-row"><a hidden href="/hidden">Hidden anchor</a><a href="mailto:local@example.invalid">Email</a><a href="/visible">Visible link</a></section>
        <section class="private-row">Public <textarea aria-label="Personal" autocomplete="one-time-code">PRIVATE-FIXTURE</textarea><span style="opacity:0">Invisible</span></section>
        <input id="code" aria-label="Login" type="text" autocomplete="one-time-code" value="Other-Fixture">
        <section class="drawing">Visible diagram<svg><filter id="fx"><feColorMatrix type="saturate" values="0.2"/></filter></svg></section>
        <section class="shadow-host">Published<span style="opacity:0">Invisible</span><span id="host"></span></section>
        <script>document.querySelector('#host').attachShadow({mode:'open'}).innerHTML='<span>Private shadow</span>'</script>
        <input id="q" aria-label="Search" type="search" value="Public search">`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, "extract-quality", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("empty rows do not consume limit and links survive", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: ".row", Limit: new(2)})
		if err != nil || len(capture.Records) != 2 {
			t.Fatalf("useful records: %+v, %v", capture.Records, err)
		}
		if capture.Records[0].Text != "" || capture.Records[0].Href == nil || *capture.Records[0].Href != server.URL+"/link" || capture.Records[1].Text != "Useful 中文" {
			t.Fatalf("field fidelity: %+v", capture.Records)
		}
		for _, row := range capture.Records {
			if row.SourceURL != server.URL+"/" || row.CapturedAt == "" {
				t.Fatalf("missing provenance: %+v", row)
			}
		}
	})
	t.Run("ignore hidden descendants and prefer the first visible web link", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: ".private-row"})
		if err != nil || len(capture.Records) != 2 {
			t.Fatalf("visible row count %d, %v", len(capture.Records), err)
		}
		if capture.Records[0].Href == nil || *capture.Records[0].Href != server.URL+"/visible" || !strings.Contains(capture.Records[0].Text, "Visible link") || strings.Contains(capture.Records[0].Text, "Hidden") {
			t.Fatal("wrong link or hidden text included")
		}
		if capture.Records[1].Text != "Public" {
			t.Fatal("private or transparent text included")
		}
	})
	t.Run("SVG controls and open shadow trees are not record fields", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: ".drawing,.shadow-host"})
		if err != nil || len(capture.Records) != 2 || capture.Records[0].Text != "Visible diagram" || capture.Records[1].Text != "Published" {
			t.Fatalf("article extraction crossed a boundary or lost visible text, rows=%d error=%v", len(capture.Records), err)
		}
	})
	t.Run("mark sensitive controls without exposing the value", func(t *testing.T) {
		observation, err := r.Observe(ctx, "extract-quality", "", domain.ObserveOptions{InteractiveOnly: new(true)})
		if err != nil {
			t.Fatal(err)
		}
		matches := 0
		for _, el := range observation.Elements {
			if el.Name != "Login" && el.Name != "Search" {
				continue
			}
			encoded, err := json.Marshal(el)
			if err != nil {
				t.Fatal(err)
			}
			flagged := strings.Contains(string(encoded), `"sensitive":true`)
			if el.Name == "Login" && (!flagged || el.Value != "") {
				t.Error("one-time input must be marked sensitive and redacted")
			}
			if el.Name == "Search" && (flagged || el.Value != "Public search") {
				t.Error("ordinary search field changed")
			}
			matches++
		}
		if matches != 2 {
			t.Fatalf("observed %d of two expected fields", matches)
		}
	})
	t.Run("default records omit nested duplicates", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{})
		if err != nil || len(capture.Records) != 2 || !strings.Contains(capture.Records[0].Text, "Nested item") || capture.Records[1].Text != "Standalone paragraph" {
			t.Fatalf("default records: %+v, %v", capture.Records, err)
		}
	})
	t.Run("explicit overlapping selectors remain explicit", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: "article,article p,article li"})
		if err != nil || len(capture.Records) != 3 {
			t.Fatalf("explicit records: %+v, %v", capture.Records, err)
		}
	})
	t.Run("top document boundary and invalid selectors", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: ".frame-only"})
		if err != nil || len(capture.Records) != 0 {
			t.Fatalf("frame content leaked into top document: %+v, %v", capture.Records, err)
		}
		if _, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: "["}); err == nil {
			t.Fatal("invalid selector succeeded")
		}
	})
	t.Run("clipping preserves Unicode", func(t *testing.T) {
		capture, err := r.Extract(ctx, "extract-quality", domain.ExtractInput{Selector: "#long"})
		if err != nil || len(capture.Records) != 1 {
			t.Fatalf("clipped records: %d, %v", len(capture.Records), err)
		}
		encoded, err := json.Marshal(capture.Records[0])
		if err != nil || !strings.Contains(string(encoded), `"truncated":true`) {
			t.Error("bounded record lost truncation evidence")
		}
		if !utf8.ValidString(capture.Records[0].Text) || strings.ContainsRune(capture.Records[0].Text, utf8.RuneError) || capture.Records[0].Text != strings.Repeat("x", 7999) {
			t.Fatalf("clipping split a Unicode character: suffix %q", capture.Records[0].Text[len(capture.Records[0].Text)-10:])
		}
	})
	t.Run("redact XHTML password controls", func(t *testing.T) {
		if err := r.Act(ctx, "extract-quality", domain.BrowserAction{Type: "navigate", URL: server.URL + "/xml"}); err != nil {
			t.Fatal(err)
		}
		o, err := r.Observe(ctx, "extract-quality", "")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(o)
		if err != nil || strings.Contains(string(data), "SYNTHETIC-PRIVATE-FIELD") {
			t.Fatal("XHTML password escaped redaction")
		}
		var private, public bool
		for _, e := range o.Elements {
			private = private || e.Name == "Key" && e.Sensitive && e.Value == ""
			public = public || e.Name == "Search" && !e.Sensitive && e.Value == "Public search"
		}
		if !private || !public {
			t.Fatal("XHTML password and public text fields must be distinguished")
		}
	})
}
