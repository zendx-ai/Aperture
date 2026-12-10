package browser

import (
	"aperture/internal/domain"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCaptureResultValidationRejectsUntrustedShapeAndBoundsValues(t *testing.T) {
	source := domain.FieldSource{Selector: ".id", Read: "text"}
	in := domain.PageCaptureInput{Limit: 1, Collection: domain.CollectionSpec{Fields: []domain.FieldSpec{{Name: "id", Source: source}}}}
	value := "one"

	for _, test := range []struct {
		name    string
		capture domain.PageCapture
	}{
		{
			name: "record count",
			capture: domain.PageCapture{Records: []domain.CapturedRecord{
				{Fields: map[string]domain.CapturedField{"id": {Value: &value}}},
				{Fields: map[string]domain.CapturedField{"id": {Value: &value}}},
			}},
		},
		{
			name:    "unknown field",
			capture: domain.PageCapture{Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {Value: &value}, "poison": {Value: &value}}}}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateCaptureResult(&test.capture, in); err == nil {
				t.Fatal("accepted a capture shape the fixed page script cannot return")
			}
		})
	}

	oversized := strings.Repeat("界", 30000)
	capture := domain.PageCapture{Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {Value: &oversized, Source: domain.FieldSource{Selector: "#forged", Read: "attribute"}}}}}}
	if err := validateCaptureResult(&capture, in); err != nil {
		t.Fatal(err)
	}
	field := capture.Records[0].Fields["id"]
	if field.Value == nil || len(*field.Value) > captureFieldByteLimit || !utf8.ValidString(*field.Value) {
		t.Fatalf("field was not safely byte-bounded: %d bytes", len(*field.Value))
	}
	if !field.Truncated || !capture.Truncated || !strings.Contains(strings.Join(capture.Issues, ","), "field_truncated:id") {
		t.Fatalf("truncation evidence was lost: %+v", capture)
	}
	if !reflect.DeepEqual(field.Source, source) {
		t.Fatalf("page-controlled provenance survived validation: %+v", field.Source)
	}
}

func TestCaptureValidationDerivesSchemaAndKeepsBoundedPrefix(t *testing.T) {
	source := domain.FieldSource{Selector: ".id", Read: "text"}
	in := domain.PageCaptureInput{Limit: 200, Collection: domain.CollectionSpec{Fields: []domain.FieldSpec{{Name: "id", Source: source, Required: true}}}}
	// A required value the page omits fails the schema whatever the page claims.
	missing := domain.PageCapture{SchemaMatched: true, Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {MissingReason: "not_found"}}}}}
	if err := validateCaptureResult(&missing, in); err != nil || missing.SchemaMatched {
		t.Fatalf("page-claimed schema match survived a missing required value: %v %+v", err, missing)
	}
	silent := domain.PageCapture{SchemaMatched: true, Records: []domain.CapturedRecord{{Fields: map[string]domain.CapturedField{"id": {}}}}}
	if err := validateCaptureResult(&silent, in); err == nil {
		t.Fatal("accepted a missing value without missing evidence")
	}
	// Multi-byte text inside the page's character budget can exceed the byte
	// cap; the leading records are kept with explicit truncation.
	big := strings.Repeat("界", 20000)
	records := make([]domain.CapturedRecord, 100)
	for i := range records {
		records[i] = domain.CapturedRecord{Fields: map[string]domain.CapturedField{"id": {Value: &big}}}
	}
	large := domain.PageCapture{SchemaMatched: true, Records: records}
	if err := validateCaptureResult(&large, in); err != nil {
		t.Fatalf("whole page discarded at the byte cap: %v", err)
	}
	if len(large.Records) == 0 || len(large.Records) == len(records) || !large.Truncated || !strings.Contains(strings.Join(large.Issues, ","), "capture_size_limit") {
		t.Fatalf("byte cap did not keep an explicit bounded prefix: %d records, %+v", len(large.Records), large.Issues)
	}
}

func TestCaptureRenderedFieldsAndExactBinding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><input id="query"><main id="rows"></main><script>setTimeout(()=>{document.querySelector('main').innerHTML='<article><span class="id">000012345678901234567890</span><span class="name">中文 👋</span><a href="/detail/1">Details</a></article><article hidden><span class="id">hidden</span></article>';document.body.dataset.ready='yes'},70)</script>`))
	}))
	defer server.Close()
	r := testRuntime(t, t.TempDir())
	root := t.TempDir()
	id := uuid.NewString()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: server.URL}))
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{server.URL}); err != nil {
		t.Fatal(err)
	}
	capture, err := r.CapturePage(ctx, id, domain.PageCaptureInput{AllowedOrigins: []string{server.URL}, Limit: 10, Ready: &domain.PageCondition{Selector: "body[data-ready=yes]", State: "visible", TimeoutMS: 3000}, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Selector: ".id", Read: "text"}, Required: true, Normalize: "none"}, {Name: "name", Type: "string", Source: domain.FieldSource{Selector: ".name", Read: "text"}, Required: true, Normalize: "none"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !capture.SchemaMatched || len(capture.Records) != 1 || capture.Records[0].Fields["id"].Value == nil || *capture.Records[0].Fields["id"].Value != "000012345678901234567890" || *capture.Records[0].Fields["name"].Value != "中文 👋" {
		t.Fatalf("rendered capture lost exact field identity: %+v", capture)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#query", Text: "000012345678901234567890 中文 👋"}); err != nil {
		t.Fatal(err)
	}
	value, err := r.ReadBindingTarget(ctx, id, domain.BindingTarget{Selector: "#query", PageID: capture.PageID, Revision: &capture.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if value.Value != "000012345678901234567890 中文 👋" {
		t.Fatalf("exact readback changed value: %+v", value)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: "https://example.com"}); err == nil {
		t.Fatal("run navigated outside its configured origin")
	}
}

func TestCapturePaginationAndFailureEvidence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/login":
			_, _ = fmt.Fprint(w, `<p id="login">Sign in</p>`)
		case "/empty":
			_, _ = fmt.Fprint(w, `<p id="empty">No matches</p>`)
		case "/unknown":
			_, _ = fmt.Fprint(w, `<p>Layout changed</p>`)
		case "/schema":
			_, _ = fmt.Fprint(w, `<article><span class="id">one</span><span class="id">two</span></article>`)
		case "/long":
			_, _ = fmt.Fprint(w, `<article><span class="id"></span></article><script>document.querySelector('.id').textContent='x'.repeat(70000)</script>`)
		default:
			kind := r.URL.Query().Get("kind")
			if r.URL.Query().Get("page") == "2" {
				_, _ = fmt.Fprint(w, `<article><span class="id">2</span></article>`)
				return
			}
			_, _ = fmt.Fprint(w, `<main><article><span class="id">1</span></article></main>`)
			if kind == "next-link" {
				_, _ = fmt.Fprint(w, `<a id="next" href="/?page=2">Next</a>`)
			} else if kind == "load-more" {
				_, _ = fmt.Fprint(w, `<button id="next" onclick="document.querySelector('main').insertAdjacentHTML('beforeend','<article><span class=id>2</span></article>');this.disabled=true">More</button>`)
			} else {
				_, _ = fmt.Fprint(w, `<button id="next" onclick="document.querySelector('.id').textContent='2';this.disabled=true">Next</button>`)
			}
		}
	}))
	defer server.Close()
	root := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	base := domain.PageCaptureInput{AllowedOrigins: []string{server.URL}, Limit: 10, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Selector: ".id", Read: "text"}, Required: true, Normalize: "none"}}}}
	for _, kind := range []string{"next-link", "next-button", "load-more"} {
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + "/?kind=" + kind}); err != nil {
			t.Fatal(err)
		}
		in := base
		in.Collection.Next = domain.PaginationSpec{Kind: kind, Selector: "#next"}
		first, err := r.CapturePage(ctx, id, in)
		if err != nil || len(first.Records) != 1 || !first.NextAvailable {
			t.Fatalf("%s first page: %+v %v", kind, first, err)
		}
		action := domain.BrowserAction{Type: "click", Selector: "#next"}
		if kind == "next-link" {
			action = domain.BrowserAction{Type: "navigate", URL: first.NextURL}
		}
		if err = r.Act(ctx, id, action); err != nil {
			t.Fatal(err)
		}
		last, err := r.CapturePage(ctx, id, in)
		want := 1
		if kind == "load-more" {
			want = 2
		}
		if err != nil || last.NextAvailable || len(last.Records) != want {
			t.Fatalf("%s final page: %+v %v", kind, last, err)
		}
	}
	for _, path := range []string{"empty", "unknown", "schema", "long", "login"} {
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + "/" + path}); err != nil {
			t.Fatal(err)
		}
		in := base
		in.Collection.Empty = &domain.PageCondition{Selector: "#empty", State: "visible"}
		in.AuthAttention = &domain.PageCondition{Selector: "#login", State: "visible"}
		capture, err := r.CapturePage(ctx, id, in)
		if path == "login" {
			if err == nil || !strings.Contains(err.Error(), "sign in") {
				t.Fatalf("login reported a data result: %+v %v", capture, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		switch path {
		case "empty":
			if !capture.EmptyVerified || len(capture.Records) != 0 {
				t.Fatal("verified empty was lost")
			}
		case "unknown":
			if capture.EmptyVerified || len(capture.Issues) == 0 {
				t.Fatal("unknown layout was called empty")
			}
		case "schema":
			if capture.SchemaMatched || capture.Records[0].Fields["id"].MissingReason != "ambiguous" {
				t.Fatal("ambiguous required identity was silently selected")
			}
		case "long":
			if !capture.Truncated || !capture.Records[0].Fields["id"].Truncated {
				t.Fatal("field truncation was hidden")
			}
		}
	}
}

func TestRunScopeRejectsRedirectAndPopup(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, `<p>Outside scope</p>`) }))
	defer outside.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, outside.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<input class="ambiguous"><input class="ambiguous"><input id="secret" type="password" value="never-read-this"><button id="popup" onclick="window.open('`+outside.URL+`')">Open</button><article>Allowed row</article>`)
	}))
	defer server.Close()
	root := t.TempDir()
	r := testRuntime(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	launch := func() string {
		t.Helper()
		id := uuid.NewString()
		_, err := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", StartURL: server.URL}, func(in *domain.RuntimeLaunch) {
			in.DataDir = filepath.Join(root, id)
			in.AllowedOrigins = []string{server.URL}
		}))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := launch()
	for _, selector := range []string{".ambiguous", "#secret"} {
		if value, err := r.ReadBindingTarget(ctx, id, domain.BindingTarget{Selector: selector}); err == nil || value.Value != "" {
			t.Fatalf("unsafe binding read succeeded: selector=%s value=%+v err=%v", selector, value, err)
		}
	}
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + "/redirect"}); err == nil {
		t.Fatal("redirect escaped without a scope error")
	}
	_, inspectionErr := r.Info(ctx, id)
	var scopeFailure *Error
	if !errors.As(inspectionErr, &scopeFailure) || scopeFailure.Code != "SCOPE_VIOLATION" {
		t.Fatalf("inspection reclassified a live scope violation as browser loss: %v", inspectionErr)
	}
	if _, err := r.Observe(ctx, id, ""); err == nil {
		t.Fatal("out-of-scope document was exposed as a valid observation")
	}
	if _, err := r.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	id = launch()
	_ = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#popup"})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := r.Observe(ctx, id, ""); err != nil {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("out-of-scope popup was not fenced from further observation/actions")
}

func TestCapturePreviewDoesNotChangeSessionScope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<article>Preview row</article>`)
	}))
	defer server.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<article>Human browsing</article>`)
	}))
	defer other.Close()
	root := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := r.CapturePage(ctx, id, domain.PageCaptureInput{AllowedOrigins: []string{server.URL}, Limit: 10, Collection: domain.CollectionSpec{Rows: "article", Fields: []domain.FieldSpec{{Name: "text", Source: domain.FieldSource{Read: "text"}}}}})
	if err != nil || len(preview.Records) != 1 {
		t.Fatalf("scoped preview did not capture its row: %+v %v", preview, err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: other.URL}); err != nil {
		t.Fatalf("preview changed the person's browsing scope: %v", err)
	}
}

func TestBindingReadsSelectedFileBytes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<input id="file" type="file"><button id="replace" onclick="const e=document.querySelector('#file'),d=new DataTransfer();d.items.add(new File(['changed!!'],e.files[0].name));e.files=d.files">Replace</button>`)
	}))
	defer server.Close()
	root := t.TempDir()
	uploads := filepath.Join(root, "uploads")
	if err := os.MkdirAll(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	fileID := uuid.NewString()
	content := []byte("original!")
	if err := os.WriteFile(filepath.Join(uploads, fileID), content, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploads, fileID+".json"), []byte(`{"name":"exact.txt","mimeType":"text/plain"}`), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", StartURL: server.URL}, func(in *domain.RuntimeLaunch) { in.UploadDir = uploads })
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "upload", Selector: "#file", FileID: fileID}); err != nil {
		t.Fatal(err)
	}
	before, err := r.ReadBindingTarget(ctx, id, domain.BindingTarget{Selector: "#file"})
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(content)
	if len(before.Files) != 1 || before.Files[0].Digest != hex.EncodeToString(want[:]) {
		t.Fatalf("selected file bytes were not verified: %+v", before)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#replace"}); err != nil {
		t.Fatal(err)
	}
	after, err := r.ReadBindingTarget(ctx, id, domain.BindingTarget{Selector: "#file"})
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Files) != 1 || after.Files[0].Name != before.Files[0].Name || after.Files[0].Size != before.Files[0].Size || after.Files[0].Digest == before.Files[0].Digest {
		t.Fatalf("same-name same-size substitution was not distinguished: before=%+v after=%+v", before, after)
	}
	if _, err = r.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(sessionUploadDirectory(uploads, id)); !os.IsNotExist(err) {
		t.Fatal("confirmed stop retained session upload copies")
	}
	if _, err := os.Stat(filepath.Join(uploads, fileID)); !os.IsNotExist(err) {
		t.Fatal("consumed upload staging was retained")
	}
}
