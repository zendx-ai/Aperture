package browser

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

// Retain only the identifiers of local responses whose initial marker did
// not fit in the diagnostic queue. The corresponding request start may still
// be queued, so trying to update the history directly can miss it.
type missedFileDecisions struct {
	mu       sync.Mutex
	epoch    atomic.Uint64
	requests map[fileRequest]struct{}
}

type fileRequest struct {
	page string
	id   string
}

func (m *missedFileDecisions) record(page, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.requests == nil {
		m.requests = make(map[fileRequest]struct{})
	}
	// A terminal network event can itself be lost. Bound orphaned entries
	// and invalidate uncertain in-flight measurements across a reset.
	if len(m.requests) >= diagnosticEntries {
		clear(m.requests)
		m.epoch.Add(1)
	}
	m.requests[fileRequest{page, id}] = struct{}{}
}

func (s *running) recoverFileDecision(entry *domain.DiagnosticEntry) {
	loading := s.currentLoading()
	if loading == nil {
		return
	}
	m := &loading.missed
	key := fileRequest{entry.PageID, entry.RequestID}
	m.mu.Lock()
	_, missed := m.requests[key]
	delete(m.requests, key)
	reset := entry.File.DecisionEpoch != m.epoch.Load()
	m.mu.Unlock()
	if entry.File.Decision.Action != "" {
		return
	}
	if missed || (reset && entry.Method == "GET" && loading.policy.FiltersForSession(strings.ToLower(entry.Type), loading.proxied)) {
		entry.File.Decision.Action = "unconfirmed"
	}
}

// Only the decimal byte count is retained. The response header map is never
// copied into diagnostics, and this value is not a measurement of body bytes.
func declaredBodyLength(headers proto.NetworkHeaders) *int64 {
	for key, value := range headers {
		if !strings.EqualFold(key, "Content-Length") {
			continue
		}
		size, err := strconv.ParseUint(strings.TrimSpace(value.Str()), 10, 53)
		if err == nil {
			return new(int64(size))
		}
	}
	return nil
}

// Keep a bounded category, never a server-controlled MIME string.
func responseContentKind(raw string) string {
	media, _, _ := strings.Cut(raw, ";")
	media = strings.ToLower(strings.TrimSpace(media))
	switch {
	case media == "":
		return ""
	case media == "text/html" || media == "application/xhtml+xml":
		return "html"
	case media == "application/json" || media == "text/json" || strings.HasSuffix(media, "+json"):
		return "json"
	case strings.HasPrefix(media, "audio/") || strings.HasPrefix(media, "video/"):
		return "media"
	case strings.HasPrefix(media, "image/"):
		return "image"
	case strings.HasPrefix(media, "font/"):
		return "font"
	case media == "text/css":
		return "stylesheet"
	case media == "text/javascript" || media == "application/javascript":
		return "script"
	case strings.HasPrefix(media, "text/"):
		return "text"
	default:
		return "other"
	}
}

// Reduce response metadata immediately. Never retain arbitrary header values.
func responseContentEncoding(headers proto.NetworkHeaders) string {
	encoding := "identity"
	seen := false
	for key, value := range headers {
		if !strings.EqualFold(key, "Content-Encoding") {
			continue
		}
		if seen {
			return "unknown"
		}
		seen = true
		switch normalized := strings.ToLower(strings.TrimSpace(value.Str())); normalized {
		case "gzip", "br", "deflate", "zstd", "identity":
			encoding = normalized
		default:
			encoding = "unknown"
		}
	}
	return encoding
}

// Called only on the diagnostic worker with the buffer locked. Chunk events
// update private counters without reordering network cursors on every chunk.
func (d *sessionDiagnostics) fileEntry(pageID, requestID string) *domain.DiagnosticEntry {
	if p := d.pages[pageID]; p != nil {
		for i := len(p.network.items) - 1; i >= 0; i-- {
			e := &p.network.items[i]
			if e.RequestID == requestID && !e.File.Redirect {
				return e
			}
		}
	}
	return nil
}

func (event queuedDiagnostic) confirmBody(file *domain.FileEvidence) {
	file.HasBody = file.HasBody && file.ChunkLossAtStart == event.lostChunks
}

func fileRow(e domain.DiagnosticEntry) domain.PageFile {
	f := domain.PageFile{
		ID: e.ID, URL: e.URL, Method: e.Method, Resource: strings.ToLower(e.Type), Status: e.Status,
		DeclaredBytes: e.File.Declared, InFlight: e.FinishedAt == "",
	}
	if e.File.HasTransfer {
		f.TransferBytes = new(e.Bytes)
	}
	switch {
	case e.File.Decision.Action == "unconfirmed":
		f.Outcome = "unconfirmed"
		f.Status = 0
		f.TransferBytes, f.DeclaredBytes = nil, nil
	case e.FinishedAt == "":
		f.Outcome = "pending"
	case e.File.Decision.Action == "block":
		f.Outcome = "blocked"
		f.Rule = e.File.Decision.Rule
		f.TransferBytes = new(int64(0))
	case e.Failed:
		f.Outcome = "failed"
	case e.File.Decision.Action == "placeholder":
		f.Outcome = "placeholder"
		f.TransferBytes = new(int64(0))
		f.DeclaredBytes = nil
	case e.File.Decision.Action == "direct":
		f.Outcome = "direct"
		f.TransferBytes = new(int64(0))
		f.DirectBytes = new(e.File.DirectBytes)
		f.BodyBytes = new(e.File.DirectBytes)
	case e.File.Redirect:
		f.Outcome = "redirect"
	case e.File.Cached:
		f.Outcome = "cached"
	case e.File.ServiceWorker:
		f.Outcome = "service-worker"
	case e.Status >= 400:
		f.Outcome = "http-error"
	default:
		f.Outcome = "loaded"
	}
	if e.FinishedAt != "" && !e.Failed && !e.File.Redirect && e.File.Decision.Action == "" {
		if e.Method == "HEAD" || e.Status == 204 || e.Status == 205 {
			f.BodyBytes = new(int64(0))
		} else if e.File.HasBody {
			f.BodyBytes = new(e.File.Delivered)
		}
	}
	if !e.Failed && (e.File.Decision.Action == "" || e.File.Decision.Action == "direct") {
		f.ContentKind = e.File.ContentKind
	}
	if !e.Failed && !e.File.Cached && !e.File.ServiceWorker && e.File.Decision.Action == "" {
		f.ContentEncoding = e.File.ContentEncoding
	}
	return f
}

// A tab survives reloads. The committed loader identifies the specific document
// whose requests the caller asked to see, even when the URL stayed the same.
func (r *Runtime) PageFiles(ctx context.Context, id, pageID string) (*domain.PageFiles, error) {
	s, err := r.get(id)
	if err != nil {
		return nil, err
	}
	if err = s.checkDialog(); err != nil {
		return nil, err
	}
	page, err := s.current(pageID)
	if err != nil {
		return nil, err
	}
	reading, cancel := context.WithTimeout(ctx, targetCallTimeout)
	defer cancel()
	revision := page.rev()
	frame, err := fileDocument(reading, page)
	if err != nil {
		return nil, err
	}
	if err = s.allowsURL(frame.URL); err != nil {
		return nil, err
	}
	result := s.filesForDocument(page.id, frame)
	result.Revision = revision
	checked, err := fileDocument(reading, page)
	if err != nil {
		return nil, err
	}
	if current, e := s.current(pageID); e != nil || current != page || page.rev() != revision || checked.LoaderID != frame.LoaderID || checked.URL != frame.URL {
		return nil, failure("stale_observation", "The page changed while reading files. Refresh the list.")
	}
	return result, nil
}

func fileDocument(ctx context.Context, p *pageState) (*proto.PageFrame, error) {
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return nil, inspectionError(ctx, err)
	}
	if tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil || tree.FrameTree.Frame.LoaderID == "" {
		return nil, failure("stale_observation", "Wait for the page to finish opening and refresh the file list.")
	}
	return tree.FrameTree.Frame, nil
}

func (s *running) filesForDocument(pageID string, frame *proto.PageFrame) *domain.PageFiles {
	s.diagnosticMu.Lock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	result := &domain.PageFiles{
		PageID: pageID, Items: []domain.PageFile{}, DroppedBefore: d.networkDropped, DroppedEvents: d.networkDroppedCount, DocumentLoader: string(frame.LoaderID),
	}
	var rows []domain.DiagnosticEntry
	if p := d.pages[pageID]; p != nil {
		for _, entry := range p.network.items {
			if entry.File.HTTP && entry.File.Loader == string(frame.LoaderID) {
				rows = append(rows, entry)
			}
		}
	}
	s.diagnosticMu.Unlock()
	result.URL = domain.DiagnosticTextLimit(domain.PublicURL(d.publicDiagnosticURL(frame.URL)), 2048)
	result.Site, _ = domain.CanonicalOrigin(result.URL)
	if d.redactor.Degraded() {
		result.Redaction = "degraded"
	}
	for _, e := range rows {
		f := fileRow(e)
		// Reapply redaction in case a later operation registered another value.
		f.URL = domain.PublicURL(d.publicDiagnosticURL(f.URL))
		if _, err := domain.CanonicalOrigin(f.URL); err != nil {
			f.URL = "[redacted URL]"
		}
		if result.Redaction == "" {
			f.BlockRule = f.SuggestBlock(result.Site)
		}
		result.Items = append(result.Items, f)
	}
	return result
}
