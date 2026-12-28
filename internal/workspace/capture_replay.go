package workspace

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"aperture/internal/domain"

	"golang.org/x/net/html"
)

const (
	captureReplayHTMLBytes  = 512 << 10
	captureReplayTextBytes  = 64 << 10
	captureReplayTokenBytes = 128 << 10
	captureReplayTokens     = 20000
	captureReplayDepth      = 128
	captureReplayBlocks     = 256
)

func (w *Workspace) replayCapture(ctx context.Context, c domain.Command) (*domain.CaptureReplay, error) {
	var input *domain.CaptureLookup
	if len(c.Input) != 0 {
		input = new(domain.CaptureLookup)
		if err := strict(c.Input, input); err != nil {
			return nil, err
		}
		normalized, err := input.Normalize()
		if err != nil {
			return nil, fail("validation_error", err.Error(), 400)
		}
		input = &normalized
	}
	artifact, data, err := w.readCaptureArchive(ctx, c.ArtifactID)
	if err != nil {
		return nil, err
	}
	return replayCaptureArchive(ctx, bytes.NewReader(data), artifact, input)
}

func replayCaptureArchive(ctx context.Context, in io.Reader, artifact domain.Artifact, input *domain.CaptureLookup) (*domain.CaptureReplay, error) {
	var query domain.CaptureLookup
	var queryErr error
	if input != nil {
		query, queryErr = input.Normalize()
	}
	archive, err := verifyCaptureArchive(ctx, in, artifact, query)
	if err != nil {
		return nil, err
	}
	if queryErr != nil {
		return nil, captureArchiveMiss()
	}
	result := &domain.CaptureReplay{
		ArtifactID: artifact.ID,
		CacheOnly:  true,
		Variant:    archive.variant,
		Entries:    make([]domain.CaptureReplayEntry, 0, len(archive.entries)),
	}
	if input != nil {
		record, err := archive.selectRecord(query)
		if err != nil {
			return nil, err
		}
		if !archive.textBodies[record.SHA256] {
			return nil, captureArchiveMiss()
		}
		result.Document, err = archive.replayDocument(ctx, record)
		if err != nil {
			return nil, err
		}
	}
	for _, entry := range archive.entries {
		r := entry.record
		if entry.ambiguous || archive.textBodies[r.SHA256] {
			result.Entries = append(result.Entries, domain.CaptureReplayEntry{
				URL: r.URL, Resource: r.Resource, MIMEType: r.MIMEType, Bytes: r.StoredBytes, Ambiguous: entry.ambiguous,
			})
		}
	}
	slices.SortFunc(result.Entries, func(a, b domain.CaptureReplayEntry) int {
		if a.URL == b.URL {
			return cmp.Compare(a.Resource, b.Resource)
		}
		return cmp.Compare(a.URL, b.URL)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *verifiedCaptureArchive) replayDocument(ctx context.Context, record domain.CaptureRecord) (*domain.CaptureReplayDocument, error) {
	doc := &domain.CaptureReplayDocument{Record: record, Blocks: make([]domain.CaptureReplayBlock, 0)}
	if record.MIMEType != "text/html" && record.MIMEType != "application/xhtml+xml" {
		text := captureReplayPrefix(a.body, captureReplayTextBytes)
		doc.Truncated = len(text) < len(a.body)
		if display := cleanCaptureReplayText(string(text)); display != "" {
			doc.Blocks = append(doc.Blocks, domain.CaptureReplayBlock{Kind: "pre", Text: display})
		}
		return doc, ctx.Err()
	}
	return a.replayHTML(ctx, doc)
}

// Tokenization extracts only text and potential archive keys. No DOM is built.
func (a *verifiedCaptureArchive) replayHTML(ctx context.Context, doc *domain.CaptureReplayDocument) (*domain.CaptureReplayDocument, error) {
	base, err := url.Parse(doc.Record.URL)
	if err != nil {
		return nil, invalidCaptureArchive()
	}
	input := captureReplayPrefix(a.body, captureReplayHTMLBytes)
	z := html.NewTokenizer(captureContextReader{ctx: ctx, in: bytes.NewReader(input)})
	z.SetMaxBuf(captureReplayTokenBytes)
	b := captureReplayBlocksBuilder{doc: doc, kind: "paragraph", remaining: captureReplayTextBytes}
	var hidden []string
	for range captureReplayTokens {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token := z.Next()
		switch token {
		case html.ErrorToken:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			doc.Truncated = len(input) < len(a.body) || !errors.Is(z.Err(), io.EOF)
			b.flush()
			return doc, nil
		case html.TextToken:
			text := z.Text()
			if len(hidden) == 1 && hidden[0] == "head" && len(bytes.TrimSpace(text)) > 0 {
				hidden = hidden[:0]
			}
			if len(hidden) == 0 {
				b.write(text)
			}
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, hasAttr := z.TagName()
			tag := string(name)
			closing := token == html.EndTagToken
			closesHidden := closing && len(hidden) > 0 && tag == hidden[len(hidden)-1]
			if closesHidden {
				hidden = hidden[:len(hidden)-1]
				continue
			}
			// HTML allows both </head> and <body> to be omitted. Process
			// the first body element normally so headings and links survive.
			if !closing && len(hidden) == 1 && hidden[0] == "head" && !captureReplayHeadTag(tag) {
				hidden = hidden[:0]
			}
			closedForeign := token == html.SelfClosingTagToken && (tag == "svg" || tag == "math")
			if !closing && !closedForeign && captureReplayHiddenTag(tag) {
				if len(hidden) == captureReplayDepth {
					doc.Truncated = true
					break
				}
				hidden = append(hidden, tag)
			}
			if len(hidden) != 0 {
				continue
			}
			b.tag(tag, closing)
			if tag == "a" && !closing && hasAttr {
				b.target = a.replayLink(base, captureReplayHref(z))
			}
		}
		if doc.Truncated {
			break
		}
	}
	doc.Truncated = true
	b.flush()
	return doc, ctx.Err()
}

func captureReplayHeadTag(tag string) bool {
	switch tag {
	case "html", "head", "base", "basefont", "bgsound", "link", "meta", "noframes", "noscript", "script", "style", "template", "title":
		return true
	default:
		return false
	}
}

func captureReplayHiddenTag(tag string) bool {
	switch tag {
	case "head", "script", "style", "template", "noscript", "iframe", "object", "svg", "math",
		"noembed", "noframes", "title", "textarea", "xmp", "plaintext", "select", "canvas", "audio", "video":
		return true
	default:
		return false
	}
}

func captureReplayHref(z *html.Tokenizer) string {
	for more := true; more; {
		var key, value []byte
		key, value, more = z.TagAttr()
		if bytes.Equal(key, []byte("href")) && len(value) <= 2048 {
			return string(value)
		}
	}
	return ""
}

func (a *verifiedCaptureArchive) replayLink(base *url.URL, href string) *domain.CaptureLookup {
	href = strings.Trim(href, " \t\n\r\f")
	if href == "" || strings.ContainsAny(href, "?#\\") || strings.ContainsFunc(href, unicode.IsControl) {
		return nil
	}
	ref, err := url.Parse(href)
	if err != nil || (strings.HasPrefix(href, "//") && ref.Host == "") {
		return nil
	}
	resolved := base.ResolveReference(ref).String()
	origin, err := domain.CanonicalOrigin(resolved)
	if err != nil || origin != base.Scheme+"://"+base.Host {
		return nil
	}
	key, err := (domain.CaptureLookup{Method: "GET", URL: resolved, Resource: "document", Variant: a.variant}).Normalize()
	if err != nil {
		return nil
	}
	entry, ok := a.entries[key]
	if !ok || entry.ambiguous || !a.textBodies[entry.record.SHA256] {
		return nil
	}
	return &key
}

type captureReplayBlocksBuilder struct {
	doc       *domain.CaptureReplayDocument
	text      strings.Builder
	kind      string
	remaining int
	link      bool
	target    *domain.CaptureLookup
}

func (b *captureReplayBlocksBuilder) tag(tag string, closing bool) {
	if tag == "a" {
		b.flush()
		b.link, b.target = !closing, nil
		return
	}
	if tag == "br" && b.kind == "pre" {
		b.write([]byte{'\n'})
		return
	}
	if b.kind == "pre" && tag != "pre" {
		return
	}
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		b.setKind("heading", closing)
	case "li", "dt", "dd":
		b.setKind("list", closing)
	case "pre":
		b.setKind("pre", closing)
	case "p", "div", "article", "section", "main", "header", "footer", "aside", "address", "blockquote",
		"table", "tr", "th", "td", "ul", "ol", "dl", "br", "hr":
		b.flush()
	}
}

func (b *captureReplayBlocksBuilder) setKind(kind string, closing bool) {
	b.flush()
	if closing {
		b.kind = "paragraph"
	} else {
		b.kind = kind
	}
}

func (b *captureReplayBlocksBuilder) write(raw []byte) {
	text := captureReplayPrefix(raw, b.remaining)
	if len(text) < len(raw) {
		b.doc.Truncated = true
	}
	b.remaining -= len(text)
	b.text.Write(text)
}

func (b *captureReplayBlocksBuilder) flush() {
	text := cleanCaptureReplayText(b.text.String())
	b.text.Reset()
	kind := b.kind
	if b.link {
		kind = "link"
	}
	if kind != "pre" {
		text = strings.Join(strings.Fields(text), " ")
	}
	if text == "" {
		return
	}
	if len(b.doc.Blocks) == captureReplayBlocks {
		b.doc.Truncated = true
		return
	}
	b.doc.Blocks = append(b.doc.Blocks, domain.CaptureReplayBlock{Kind: kind, Text: text, Target: b.target})
}

func captureReplayPrefix(text []byte, length int) []byte {
	if len(text) <= length {
		return text
	}
	for length > 0 && !utf8.RuneStart(text[length]) {
		length--
	}
	return text[:length]
}

func cleanCaptureReplayText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
			return -1
		}
		return r
	}, text)
}
