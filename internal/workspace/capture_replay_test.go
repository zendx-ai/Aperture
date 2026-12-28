package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"aperture/internal/domain"
)

func TestCaptureReplayProducesInertBlocksAndExactNavigation(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer upstream.Close()
	session, evidence, _ := captureFixture()
	session.AllowedOrigins = append(session.AllowedOrigins, upstream.URL)
	url := "https://example.test/dir/doc"
	page := `<html><head><title>HIDDEN-TITLE</title><base href="` + upstream.URL + `/">
<script>HIDDEN-SCRIPT</script><style>HIDDEN-STYLE</style></head><body>
<h1>Hello &amp; welcome</h1><p>A <b>public</b> paragraph</p><ul><li>One</li></ul><pre>  x
  y</pre><script/>HIDDEN-SELF-CLOSING</script><iframe src="` + upstream.URL + `/">HIDDEN-IFRAME</iframe>
<template><div>HIDDEN-TEMPLATE</div></template><svg><script>HIDDEN-SVG</script></svg>
<img src="` + upstream.URL + `/image" onerror="HIDDEN-HANDLER">
<a href="next">Cached</a><a href="/dir/next?x=1">Query</a><a href="/dir/next#">Fragment</a>
<a href="/dir/next/">Different path</a><a href="/xhr">Wrong resource</a>
<a href="` + upstream.URL + `/dir/next">External</a><a href="javascript:HIDDEN-URL">Unsafe</a>
<a href="/conflict">Ambiguous</a><a href="/dir/%6eext">Different encoding</a></body></html>`
	evidence.Records = nil
	evidence.Bodies = make(map[string][]byte)
	addReplayFixture(t, evidence, "main", url, "document", "text/html", []byte(page))
	addReplayFixture(t, evidence, "next", "https://example.test/dir/next", "document", "text/plain", []byte("next"))
	addReplayFixture(t, evidence, "external", upstream.URL+"/dir/next", "document", "text/plain", []byte("next"))
	addReplayFixture(t, evidence, "xhr", "https://example.test/xhr", "xhr", "application/json", []byte(`{"entry":1}`))
	addReplayFixture(t, evidence, "conflict1", "https://example.test/conflict", "document", "text/plain", []byte("first"))
	addReplayFixture(t, evidence, "conflict2", "https://example.test/conflict", "document", "text/plain", []byte("second"))
	data, _ := captureTestWrite(t, session, evidence)
	artifact := captureTestArtifact(data)
	artifact.ID = "archive_1"
	query := domain.CaptureLookup{Method: "GET", URL: "HTTPS://EXAMPLE.test:443/dir/doc", Resource: "document", Variant: "en"}
	result, err := replayCaptureArchive(t.Context(), bytes.NewReader(data), artifact, &query)
	if err != nil || result == nil || result.Document == nil {
		t.Fatalf("replay returned %+v, %v", result, err)
	}
	if !result.CacheOnly || result.ArtifactID != artifact.ID || result.Variant != "en" || result.Document.Record.URL != url || result.Document.Truncated {
		t.Fatalf("replay metadata: %+v", result)
	}
	want := []domain.CaptureReplayBlock{
		{Kind: "heading", Text: "Hello & welcome"},
		{Kind: "paragraph", Text: "A public paragraph"},
		{Kind: "list", Text: "One"},
		{Kind: "pre", Text: "  x\n  y"},
		{Kind: "link", Text: "Cached", Target: &domain.CaptureLookup{Method: "GET", URL: "https://example.test/dir/next", Resource: "document", Variant: "en"}},
		{Kind: "link", Text: "Query"}, {Kind: "link", Text: "Fragment"},
		{Kind: "link", Text: "Different path"}, {Kind: "link", Text: "Wrong resource"},
		{Kind: "link", Text: "External"}, {Kind: "link", Text: "Unsafe"}, {Kind: "link", Text: "Ambiguous"}, {Kind: "link", Text: "Different encoding"},
	}
	if !slices.EqualFunc(result.Document.Blocks, want, func(got, want domain.CaptureReplayBlock) bool {
		if got.Kind != want.Kind || got.Text != want.Text || (got.Target == nil) != (want.Target == nil) {
			return false
		}
		return got.Target == nil || *got.Target == *want.Target
	}) {
		t.Fatalf("unexpected blocks: %+v", result.Document.Blocks)
	}
	encoded, err := json.Marshal(result)
	if err != nil || bytes.Contains(encoded, []byte("HIDDEN-")) || bytes.Contains(encoded, []byte("bodyBase64")) || requests.Load() != 0 {
		t.Fatalf("replay exposed active content or contacted the origin: %s (%d requests)", encoded, requests.Load())
	}
}

func TestCaptureReplayIndexesOnlyCompleteExactKeys(t *testing.T) {
	session, evidence, query := captureFixture()
	first := evidence.Records[0]
	duplicate := first
	duplicate.RequestID = "duplicate"
	skipped := first
	skipped.RequestID, skipped.URL = "skipped", "https://example.test/skipped"
	skipped.State, skipped.Reason, skipped.SHA256, skipped.Representation, skipped.StoredBytes = "truncated", "body_limit", "", "", 0
	evidence.Records = append(evidence.Records, duplicate, skipped)
	addReplayFixture(t, evidence, "conflict", first.URL, first.Resource, first.MIMEType, []byte("different"))
	addReplayFixture(t, evidence, "same-url", first.URL, "xhr", "application/json", []byte(`{"value":true}`))
	addReplayFixture(t, evidence, "xml", "https://example.test/xml", "fetch", "application/xml", []byte(`<data>value</data>`))
	addReplayFixture(t, evidence, "invalid-text", "https://example.test/invalid", "document", "text/html", []byte{0xff})
	evidence.Records[len(evidence.Records)-1].Representation = "bytes"
	addReplayFixture(t, evidence, "nul-text", "https://example.test/nul", "document", "text/html", []byte("<\x00s\x00c\x00r\x00i\x00p\x00t\x00>\x00"))
	data, _ := captureTestWrite(t, session, evidence)
	artifact := captureTestArtifact(data)
	get := func(query *domain.CaptureLookup) (*domain.CaptureReplay, error) {
		return replayCaptureArchive(t.Context(), bytes.NewReader(data), artifact, query)
	}
	index, err := get(nil)
	if err != nil || index.Document != nil || len(index.Entries) != 3 {
		t.Fatalf("index: %+v, %v", index, err)
	}
	if entry := index.Entries[0]; entry.URL != first.URL || entry.Resource != "document" || !entry.Ambiguous {
		t.Fatalf("conflicting key: %+v", entry)
	}
	if entry := index.Entries[1]; entry.URL != first.URL || entry.Resource != "xhr" || entry.Ambiguous || entry.MIMEType != "application/json" || entry.Bytes != int64(len(`{"value":true}`)) {
		t.Fatalf("xhr key: %+v", entry)
	}
	if result, err := get(&query); result != nil || !hasErrorCode(err, "cache_ambiguous") {
		t.Fatalf("conflict returned %+v, %v", result, err)
	}
	for _, miss := range []domain.CaptureLookup{
		{Method: "GET", URL: skipped.URL, Resource: "document", Variant: "en"},
		{Method: "GET", URL: "https://example.test/invalid", Resource: "document", Variant: "en"},
		{Method: "GET", URL: "https://example.test/nul", Resource: "document", Variant: "en"},
		{Method: "GET", URL: first.URL, Resource: "xhr", Variant: "fr"},
		{Method: "GET", URL: first.URL + "?x=1", Resource: "xhr", Variant: "en"},
		{Method: "POST", URL: first.URL, Resource: "xhr", Variant: "en"},
	} {
		if result, err := get(&miss); result != nil || !hasErrorCode(err, "cache_miss") {
			t.Fatalf("miss for %+v returned %+v, %v", miss, result, err)
		}
	}
	for _, tc := range []struct{ url, resource, text string }{
		{first.URL, "xhr", `{"value":true}`},
		{"https://example.test/xml", "fetch", `<data>value</data>`},
	} {
		query.URL, query.Resource = tc.url, tc.resource
		result, err := get(&query)
		if err != nil || result.Document == nil || !slices.Equal(result.Document.Blocks, []domain.CaptureReplayBlock{{Kind: "pre", Text: tc.text}}) {
			t.Fatalf("text document: %+v, %v", result, err)
		}
	}
}

func TestCaptureReplayVerifiesUnselectedBodiesAndTrailer(t *testing.T) {
	session, evidence, query := captureFixture()
	other := []byte("unselected-body")
	addReplayFixture(t, evidence, "other", "https://example.test/other", "document", "text/plain", other)
	data, _ := captureTestWrite(t, session, evidence)
	lines := captureTestLines(t, data)
	for i, line := range lines {
		if strings.Contains(line, `"type":"body"`) && strings.Contains(line, captureTestDigest(other)) {
			lines[i] = strings.Replace(line, `"bodyBase64":"d`, `"bodyBase64":"a`, 1)
		}
	}
	for _, bad := range [][]byte{
		captureTestGzip(t, lines),
		append(bytes.Clone(data), 0),
		append(bytes.Clone(data[:len(data)-8]), bytes.Repeat([]byte{0}, 8)...),
	} {
		for _, input := range []*domain.CaptureLookup{nil, &query} {
			result, err := replayCaptureArchive(t.Context(), bytes.NewReader(bad), captureTestArtifact(bad), input)
			if result != nil || !hasErrorCode(err, "capture_archive_invalid") {
				t.Fatalf("unverified archive returned %+v, %v", result, err)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	reader := &captureCancelReader{Reader: bytes.NewReader(data), cancel: cancel}
	if result, err := replayCaptureArchive(ctx, reader, captureTestArtifact(data), nil); result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled replay returned %+v, %v", result, err)
	}
}

func TestCaptureReplayBoundsHostileHTMLAndPlainText(t *testing.T) {
	for _, tc := range []struct{ name, mime, body string }{
		{"blocks", "text/html", strings.Repeat("<p>paragraph</p>", 4000)},
		{"tokens", "text/html", strings.Repeat("<b></b>", 40000)},
		{"token size", "text/html", `<p>Before</p><div class="` + strings.Repeat("a", 256<<10) + `">After</div>`},
		{"nesting", "text/html", strings.Repeat("<template>", 1000) + "HIDDEN"},
		{"text size", "text/plain", strings.Repeat("é🙂", 40000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, evidence, query := captureFixture()
			evidence.Records, evidence.Bodies = nil, make(map[string][]byte)
			addReplayFixture(t, evidence, "body", query.URL, query.Resource, tc.mime, []byte(tc.body))
			data, _ := captureTestWrite(t, session, evidence)
			result, err := replayCaptureArchive(t.Context(), bytes.NewReader(data), captureTestArtifact(data), &query)
			if err != nil || result.Document == nil || !result.Document.Truncated || len(result.Document.Blocks) > 256 {
				t.Fatalf("excess replay work was not bounded: %v, %v", result, err)
			}
			size := 0
			for _, block := range result.Document.Blocks {
				size += len(block.Text)
				if !utf8.ValidString(block.Text) || strings.Contains(block.Text, "HIDDEN") {
					t.Fatal("unexpected text in truncated result")
				}
			}
			if size > 64<<10 {
				t.Fatalf("unexpected text size %d", size)
			}
		})
	}
}

func addReplayFixture(t *testing.T, evidence *domain.ResponseEvidence, id, url, resource, mime string, body []byte) {
	t.Helper()
	row := captureFixtureRecord(id, url, body)
	row.Resource, row.MIMEType = resource, mime
	evidence.Records = append(evidence.Records, row)
	evidence.Stats.Requests = len(evidence.Records)
	evidence.Bodies[row.SHA256] = body
}

func TestCaptureReplayImplicitHeadEnd(t *testing.T) {
	for _, source := range []string{
		"<html><head><title>News</title><h1>Latest</h1>",
		"<head>\n<meta charset=utf-8><style>HIDDEN</style><script>HIDDEN</script><p>Latest",
		"<head><link href=/other><template><h1>HIDDEN</h1></template>Latest",
	} {
		session, evidence, key := captureFixture()
		evidence.Records, evidence.Bodies = nil, make(map[string][]byte)
		addReplayFixture(t, evidence, "page", key.URL, key.Resource, "text/html", []byte(source))
		data, _ := captureTestWrite(t, session, evidence)
		view, err := replayCaptureArchive(t.Context(), bytes.NewReader(data), captureTestArtifact(data), &key)
		if err != nil || view.Document == nil || len(view.Document.Blocks) != 1 || view.Document.Blocks[0].Text != "Latest" {
			t.Errorf("implicit body missing or exposed head content, error %v", err)
		}
	}
}

func TestCaptureArchiveMultilingualRoundTrip(t *testing.T) {
	session, evidence, key := captureFixture()
	body := []byte("<h1>茶とcafé</h1>")
	original := key
	key.URL = "https://example.test/caf%C3%A9/%E8%8C%B6"
	key.Resource = "document"
	addReplayFixture(t, evidence, "language", key.URL, key.Resource, "text/html", body)
	data, summary := captureTestWrite(t, session, evidence)
	if summary.Complete != 2 {
		t.Fatal("one of the public responses was omitted")
	}
	for _, lookup := range []domain.CaptureLookup{key, original} {
		hit, err := lookupCaptureArchive(t.Context(), bytes.NewReader(data), captureTestArtifact(data), lookup)
		if err != nil || hit.Record.URL != lookup.URL {
			t.Fatalf("saved response did not survive lookup: %v", err)
		}
	}
	result, err := replayCaptureArchive(t.Context(), bytes.NewReader(data), captureTestArtifact(data), &key)
	if err != nil || result.Document == nil || len(result.Document.Blocks) != 1 || result.Document.Blocks[0].Text != "茶とcafé" {
		t.Fatalf("multilingual replay failed: %v", err)
	}
}
