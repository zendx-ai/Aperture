package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const diagnosticEntries = 500
const diagnosticPageBytes = 1 << 20
const diagnosticSessionBytes = 4 << 20

type diagnosticBuffer struct {
	items   []domain.DiagnosticEntry
	bytes   int
	dropped int64
	pageID  string
	network bool
}
type diagnosticPage struct{ console, network diagnosticBuffer }
type executionKey struct {
	session proto.TargetSessionID
	id      proto.RuntimeExecutionContextID
}

// Context discovery cannot share the lossy diagnostic queue: a dropped destroy
// event could otherwise leave a page evaluation pinned to a retired document.
func (s *running) executionEvent(message *rod.Message) {
	if !strings.HasPrefix(message.Method, "Runtime.executionContext") && message.Method != "Target.detachedFromTarget" && message.Method != "Page.frameNavigated" && message.Method != "Page.frameDetached" {
		return
	}
	s.executionMu.Lock()
	defer s.executionMu.Unlock()
	if s.executionContexts == nil {
		s.executionContexts = map[executionKey]*proto.RuntimeExecutionContextDescription{}
	}
	clear := func(session proto.TargetSessionID, frame proto.PageFrameID) {
		for key, value := range s.executionContexts {
			if key.session == session && (frame == "" || value.AuxData["frameId"].Str() == string(frame)) {
				delete(s.executionContexts, key)
			}
		}
	}
	switch message.Method {
	case "Runtime.executionContextCreated":
		var event proto.RuntimeExecutionContextCreated
		if !message.Load(&event) || event.Context == nil || !event.Context.AuxData["isDefault"].Bool() || event.Context.UniqueID == "" {
			return
		}
		clear(message.SessionID, proto.PageFrameID(event.Context.AuxData["frameId"].Str()))
		s.executionContexts[executionKey{message.SessionID, event.Context.ID}] = event.Context
	case "Runtime.executionContextDestroyed":
		var event proto.RuntimeExecutionContextDestroyed
		if message.Load(&event) {
			for key, value := range s.executionContexts {
				if key.session == message.SessionID && (event.ExecutionContextUniqueID != "" && value.UniqueID == event.ExecutionContextUniqueID || event.ExecutionContextUniqueID == "" && key.id == event.ExecutionContextID) {
					delete(s.executionContexts, key)
				}
			}
		}
	case "Runtime.executionContextsCleared":
		clear(message.SessionID, "")
	case "Target.detachedFromTarget":
		var event proto.TargetDetachedFromTarget
		if message.Load(&event) {
			clear(event.SessionID, "")
		}
	case "Page.frameNavigated":
		var event proto.PageFrameNavigated
		if message.Load(&event) && event.Frame != nil {
			clear(message.SessionID, event.Frame.ID)
		}
	case "Page.frameDetached":
		var event proto.PageFrameDetached
		if message.Load(&event) {
			clear(message.SessionID, event.FrameID)
		}
	}
	if s.executionChanged != nil {
		close(s.executionChanged)
	}
	s.executionChanged = make(chan struct{})
}

func (s *running) pageExecutionContext(ctx context.Context, doc frameDocument) (string, error) {
	for {
		s.executionMu.Lock()
		for key, value := range s.executionContexts {
			if key.session == doc.session && value.AuxData["frameId"].Str() == string(doc.frame) {
				id := value.UniqueID
				s.executionMu.Unlock()
				return id, nil
			}
		}
		if s.executionChanged == nil {
			s.executionChanged = make(chan struct{})
		}
		changed := s.executionChanged
		s.executionMu.Unlock()
		select {
		case <-ctx.Done():
			return "", failure("stale_observation", "The page execution context is unavailable. Observe again.")
		case <-changed:
		}
	}
}

type sessionDiagnostics struct {
	redactor                       *domain.DiagnosticRedactor
	pages                          map[string]*diagnosticPage
	contexts                       map[executionKey]*proto.RuntimeExecutionContextDescription
	next                           int64
	bytes                          int
	consoleDropped, networkDropped int64
	networkDroppedCount            int64
	captureEarly                   map[captureRequestKey]domain.FileCaptureExtra
	captureBufferLimited           bool
	captureUncertain               bool
	captureProxyCredentials        bool
	captureRedactionEpoch          uint64
	captureReadPending             bool
}

func (s *running) diagnosticsLocked() *sessionDiagnostics {
	if s.diagnostics == nil {
		values := append([]string{}, s.input.DiagnosticSecrets...)
		captureProxyCredentials := s.captureHasProxyCredentials()
		if s.input.Proxy != nil {
			values = append(values, s.input.Proxy.Username, s.input.Proxy.Password)
			if captureProxyCredentials {
				var addresses []string
				if relay := s.captureRelay(); relay != nil {
					addresses = []string{relay.Addr(), strings.TrimPrefix(relay.Addr(), "http://")}
				}
				values = domain.AppendCaptureProxySecrets(values, s.input.Proxy, addresses...)
			}
		}
		s.diagnostics = &sessionDiagnostics{redactor: domain.NewDiagnosticRedactor(values...), pages: map[string]*diagnosticPage{}, contexts: map[executionKey]*proto.RuntimeExecutionContextDescription{}, captureProxyCredentials: captureProxyCredentials}
	}
	return s.diagnostics
}

// Use the same reflection checks for public diagnostics and saved evidence.
// Drop the query and fragment before checking the remaining display URL.
// A page may echo an encoded credential even when capture was never enabled.
func (d *sessionDiagnostics) publicDiagnosticURL(raw string) string {
	address := d.redactor.URL(raw)
	if d.captureProxyCredentials && (strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://")) {
		if _, safe := captureAddress(address, d.redactor, true); !safe {
			return "[redacted URL]"
		}
	}
	return address
}

func (s *running) diagnosticRedactor() *domain.DiagnosticRedactor {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	return s.diagnosticsLocked().redactor
}
func (r *Runtime) RememberDiagnosticSecrets(id string, values ...string) {
	if s, err := r.get(id); err == nil {
		if s.input.Capture != nil {
			s.diagnosticMu.Lock()
			defer s.diagnosticMu.Unlock()
			d := s.diagnosticsLocked()
			d.redactor.Add(values...)
			d.captureRedactionEpoch++
			return
		}
		s.diagnosticRedactor().Add(values...)
	}
}

type diagnosticLocation struct {
	page   string
	epoch  uint64
	root   proto.PageFrameID
	loader proto.NetworkLoaderID
}

func (s *running) diagnosticLocation(session proto.TargetSessionID) (location diagnosticLocation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.targetSessions[session]; t != nil {
		location.epoch = t.documentEpoch
	}
	for target := s.targetSessions[session]; target != nil; target = s.targetSessions[target.parent] {
		for id, page := range s.pages {
			if page.page.TargetID == target.info.TargetID {
				location.page = id
				location.root = proto.PageFrameID(target.info.TargetID)
				location.loader = target.topLoader
				return location
			}
		}
		if target.parent == "" {
			break
		}
	}
	return location
}

// The diagnostics queue can lose context events. For a scoped session, the
// queued context and the coordinator's current context must still identify
// the same document. A script's source URL alone cannot identify its caller.
func (s *running) consoleInScope(key executionKey, source string) bool {
	s.mu.Lock()
	origins := s.runOrigins
	s.mu.Unlock()
	if len(origins) == 0 {
		// Refuse content during startup before the requested scope is installed.
		return len(s.input.AllowedOrigins) == 0
	}
	queued := s.diagnostics.contexts[key]
	if queued == nil || queued.UniqueID == "" {
		return false
	}
	s.executionMu.Lock()
	live := s.executionContexts[key]
	current := live != nil && live.UniqueID == queued.UniqueID
	s.executionMu.Unlock()
	if !current {
		return false
	}
	origin, err := domain.CanonicalOrigin(queued.Origin)
	if err != nil || !origins[origin] {
		return false
	}
	if source == "" {
		return true
	}
	scriptOrigin, err := domain.CanonicalOrigin(source)
	return err == nil && origins[scriptOrigin]
}

func (s *running) diagnosticEvent(event queuedDiagnostic) {
	message, page, docKey := event.message, event.page, event.docKey
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	if event.captureExtra != nil {
		d.captureExtra(page, event.captureExtra.key, event.captureExtra.proof)
		return
	}
	if event.clearDecision {
		if entry := d.fileEntry(page, event.requestID); entry != nil {
			entry.File.Decision = domain.LoadingDecision{}
			entry.File.DirectBytes = 0
		}
		return
	}
	if event.decision.Action != "" {
		// The acknowledgement can arrive after Network.loadingFailed.
		if entry := d.fileEntry(page, event.requestID); entry != nil {
			entry.File.Decision = event.decision
			if event.decision.Action == "direct" {
				entry.File.DirectBytes = event.directBytes
				entry.File.Capture = nil
			}
		}
		return
	}
	var captureTarget proto.TargetSessionID
	if s.captureRequested() {
		captureTarget = message.SessionID
	}
	switch message.Method {
	case "Runtime.executionContextCreated":
		var e proto.RuntimeExecutionContextCreated
		if page == "" || !message.Load(&e) || e.Context == nil {
			return
		}
		d.contexts[executionKey{message.SessionID, e.Context.ID}] = e.Context
	case "Runtime.executionContextDestroyed":
		var e proto.RuntimeExecutionContextDestroyed
		if message.Load(&e) {
			delete(d.contexts, executionKey{message.SessionID, e.ExecutionContextID})
		}
	case "Runtime.executionContextsCleared":
		for key := range d.contexts {
			if key.session == message.SessionID {
				delete(d.contexts, key)
			}
		}
	case "Target.detachedFromTarget":
		var detached proto.TargetDetachedFromTarget
		if message.Load(&detached) {
			for key := range d.captureEarly {
				if key.target == detached.SessionID {
					delete(d.captureEarly, key)
				}
			}
			for key := range d.contexts {
				if key.session == detached.SessionID {
					delete(d.contexts, key)
				}
			}
		}
	case "Runtime.consoleAPICalled":
		var e consoleAPICalledEvent
		if page == "" || !message.Load(&e) {
			return
		}
		entry := domain.DiagnosticEntry{PageID: page, Level: string(e.Type), At: protocolTime(e.Timestamp / 1000)}
		key := executionKey{message.SessionID, e.ExecutionContextID}
		var source string
		if e.StackTrace != nil && len(e.StackTrace.CallFrames) > 0 && e.StackTrace.CallFrames[0] != nil {
			source = e.StackTrace.CallFrames[0].URL
			entry.Line = e.StackTrace.CallFrames[0].LineNumber
		}
		if !s.consoleInScope(key, source) {
			entry.Line = 0
			entry.Text = "[redacted console message]"
			d.append(entry, false)
			return
		}
		if context := d.contexts[key]; context != nil {
			frame := proto.PageFrameID(context.AuxData["frameId"].Str())
			entry.Frame = string(frame)
			entry.DocKey = docKey
		}
		parts := []string{}
		remaining := d.redactor.PreviewLimit()
		for _, argument := range e.Args {
			if remaining <= 0 {
				break
			}
			part := diagnosticPreviewBounded(argument, remaining)
			parts = append(parts, part)
			remaining -= len(part) + 1
		}
		entry.Text = d.redactor.Text(strings.Join(parts, " "))
		entry.URL = d.publicDiagnosticURL(source)
		d.append(entry, false)
	case "Runtime.exceptionThrown":
		var e proto.RuntimeExceptionThrown
		if page == "" || !message.Load(&e) || e.ExceptionDetails == nil {
			return
		}
		detail := e.ExceptionDetails
		key := executionKey{message.SessionID, detail.ExecutionContextID}
		if !s.consoleInScope(key, detail.URL) {
			d.append(domain.DiagnosticEntry{PageID: page, Level: "exception", At: protocolTime(float64(e.Timestamp) / 1000), Text: "[redacted exception]"}, false)
			return
		}
		entry := domain.DiagnosticEntry{PageID: page, Level: "exception", At: protocolTime(float64(e.Timestamp) / 1000), URL: d.publicDiagnosticURL(detail.URL), Line: detail.LineNumber}
		entry.Text = d.redactor.Text(domain.DiagnosticTextLimit(detail.Text, d.redactor.PreviewLimit()) + " " + diagnosticPreview(detail.Exception, d.redactor.PreviewLimit()))
		if context := d.contexts[key]; context != nil {
			frame := proto.PageFrameID(context.AuxData["frameId"].Str())
			entry.Frame = string(frame)
			entry.DocKey = docKey
		}
		d.append(entry, false)
	case "Network.requestWillBeSent":
		var e proto.NetworkRequestWillBeSent
		if page == "" || !message.Load(&e) || e.Request == nil {
			return
		}
		s.mu.Lock()
		s.metrics.Requests++
		s.mu.Unlock()
		if page == "" {
			return
		}
		if e.Type == proto.NetworkResourceTypeDocument {
			var epoch uint64
			_, _ = fmt.Sscanf(docKey, string(message.SessionID)+":%d", &epoch)
			docKey = fmt.Sprintf("%s:%d", message.SessionID, epoch+1)
		}
		if e.RedirectResponse != nil {
			d.updateRequest(page, string(e.RequestID), captureTarget, func(entry *domain.DiagnosticEntry) {
				entry.Status = e.RedirectResponse.Status
				entry.FinishedAt = now()
				entry.File.Redirect = true
				entry.File.ContentEncoding = responseContentEncoding(e.RedirectResponse.Headers)
				entry.File.ContentKind = responseContentKind(e.RedirectResponse.MIMEType)
				entry.File.Cached = e.RedirectResponse.FromDiskCache || e.RedirectResponse.FromPrefetchCache
				entry.File.ServiceWorker = e.RedirectResponse.FromServiceWorker
				if n := e.RedirectResponse.EncodedDataLength; n >= 0 {
					entry.Bytes = int64(n)
					entry.File.HasTransfer = true
				}
			})
		}
		loader := event.topLoader
		// The document request precedes the navigation commit. Its own
		// loader is authoritative. Child frames use the enclosing page load.
		if e.FrameID == event.root && e.LoaderID != "" {
			loader = e.LoaderID
		}
		address := e.Request.URL
		isHTTP := strings.HasPrefix(address, "http://") || strings.HasPrefix(address, "https://")
		file := domain.FileEvidence{Loader: string(loader), HTTP: isHTTP, ChunkLossAtStart: event.lostChunks, DecisionEpoch: event.decisionEpoch}
		if captureTarget != "" {
			file.Capture = d.captureStart(page, captureTarget, e)
		}
		d.append(domain.DiagnosticEntry{
			RequestID: string(e.RequestID), PageID: page, Frame: string(e.FrameID), DocKey: docKey,
			Method: e.Request.Method, URL: domain.PublicURL(d.publicDiagnosticURL(address)), Type: string(e.Type),
			ExcludedDocument: e.Type == proto.NetworkResourceTypeDocument && e.FrameID == event.root && s.allowsURL(address) != nil,
			StartedAt:        protocolTime(float64(e.WallTime)),
			File:             file,
		}, true)
	case "Network.responseReceived":
		var e proto.NetworkResponseReceived
		if message.Load(&e) && e.Response != nil {
			d.updateRequest(page, string(e.RequestID), captureTarget, func(entry *domain.DiagnosticEntry) {
				entry.Status = e.Response.Status
				entry.Type = string(e.Type)
				entry.File.Cached = entry.File.Cached || e.Response.FromDiskCache || e.Response.FromPrefetchCache
				entry.File.ServiceWorker = e.Response.FromServiceWorker
				entry.File.Declared = declaredBodyLength(e.Response.Headers)
				entry.File.ContentEncoding = responseContentEncoding(e.Response.Headers)
				entry.File.ContentKind = responseContentKind(e.Response.MIMEType)
				d.captureResponse(entry, e)
				if c := entry.File.Capture; c != nil && c.PublicResponse && s.captureHasProxyCredentials() {
					c.PublicResponse = captureRelayPeer(s.captureRelay(), e.Response)
				}
				s.recoverFileDecision(entry)
			})
		}
	case "Network.requestServedFromCache":
		var e proto.NetworkRequestServedFromCache
		if message.Load(&e) {
			if entry := d.networkFileEntry(page, string(e.RequestID), captureTarget); entry != nil && (entry.FinishedAt == "" || captureTarget != "") {
				entry.File.Cached = true
			}
		}
	case "Network.dataReceived":
		var e proto.NetworkDataReceived
		if message.Load(&e) && e.DataLength >= 0 {
			if entry := d.networkFileEntry(page, string(e.RequestID), captureTarget); entry != nil && entry.FinishedAt == "" {
				entry.File.Delivered += int64(e.DataLength)
				entry.File.HasBody = true
			}
		}
	case "Network.loadingFailed":
		var e proto.NetworkLoadingFailed
		if page == "" || !message.Load(&e) {
			return
		}
		s.mu.Lock()
		s.metrics.FailedRequests++
		s.mu.Unlock()
		d.updateRequest(page, string(e.RequestID), captureTarget, func(entry *domain.DiagnosticEntry) {
			entry.Failed = true
			s.recoverFileDecision(entry)
			entry.ErrorText = d.redactor.Text(e.ErrorText)
			entry.FinishedAt = now()
		})
	case "Network.loadingFinished":
		var e proto.NetworkLoadingFinished
		if page == "" || !message.Load(&e) {
			return
		}
		s.mu.Lock()
		s.metrics.ResponseBytes += int64(e.EncodedDataLength)
		s.mu.Unlock()
		d.updateRequest(page, string(e.RequestID), captureTarget, func(entry *domain.DiagnosticEntry) {
			entry.Bytes = int64(e.EncodedDataLength)
			entry.File.HasTransfer = e.EncodedDataLength >= 0
			event.confirmBody(&entry.File)
			s.recoverFileDecision(entry)
			entry.FinishedAt = now()
		})
	}
}
func protocolTime(seconds float64) string {
	if seconds <= 0 {
		return now()
	}
	return time.Unix(0, int64(seconds*1e9)).UTC().Format(time.RFC3339Nano)
}

type boundedJSONValue struct {
	raw []byte
}

func (b *boundedJSONValue) UnmarshalJSON(data []byte) error {
	const limit = 16 << 10
	if len(data) <= limit {
		b.raw = append(b.raw[:0], data...)
		return nil
	}
	b.raw = append(b.raw[:0], data[:limit]...)
	return nil
}

type consoleArgPreview struct {
	Type                proto.RuntimeRemoteObjectType    `json:"type"`
	Subtype             proto.RuntimeRemoteObjectSubtype `json:"subtype"`
	Value               boundedJSONValue                 `json:"value"`
	UnserializableValue proto.RuntimeUnserializableValue `json:"unserializableValue"`
	Description         string                           `json:"description"`
	Preview             *proto.RuntimeObjectPreview      `json:"preview"`
}

type consoleAPICalledEvent struct {
	Type               proto.RuntimeConsoleAPICalledType `json:"type"`
	Args               []consoleArgPreview               `json:"args"`
	ExecutionContextID proto.RuntimeExecutionContextID   `json:"executionContextId"`
	Timestamp          float64                           `json:"timestamp"`
	StackTrace         *proto.RuntimeStackTrace          `json:"stackTrace"`
}

func (consoleAPICalledEvent) ProtoEvent() string { return "Runtime.consoleAPICalled" }

func decodeBoundedJSONString(raw []byte) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if len(raw) < 2 || raw[0] != '"' {
		return ""
	}
	end := len(raw)
	if end > 1 && raw[end-1] == '"' {
		end--
	}
	// Strip incomplete escape or trailing backslash from truncated JSON slice.
	for i := max(1, end-6); i < end; i++ {
		if raw[i] == '\\' {
			// Count consecutive backslashes before i? Simplest: trim back to before any unfinished escape at tail.
			slashes := 0
			for j := i; j >= 1 && raw[j] == '\\'; j-- {
				slashes++
			}
			if slashes%2 == 1 && (i+1 >= end || (raw[i+1] == 'u' && i+6 > end)) {
				end = i
				break
			}
		}
	}
	candidate := make([]byte, 0, end+1)
	candidate = append(candidate, raw[:end]...)
	candidate = append(candidate, '"')
	if json.Unmarshal(candidate, &s) == nil {
		return s
	}
	return ""
}

func diagnosticPreviewBounded(object consoleArgPreview, limit int) string {
	if object.UnserializableValue == "" {
		if object.Type == proto.RuntimeRemoteObjectTypeString {
			return domain.DiagnosticTextLimit(decodeBoundedJSONString(object.Value.raw), limit)
		}
		if object.Type == proto.RuntimeRemoteObjectTypeBoolean || object.Type == proto.RuntimeRemoteObjectTypeNumber {
			return domain.DiagnosticTextLimit(string(object.Value.raw), limit)
		}
	}
	return diagnosticPreview(&proto.RuntimeRemoteObject{
		Type:                object.Type,
		Subtype:             object.Subtype,
		UnserializableValue: object.UnserializableValue,
		Description:         object.Description,
		Preview:             object.Preview,
	}, limit)
}

func diagnosticPreview(object *proto.RuntimeRemoteObject, limit int) (preview string) {
	defer func() { preview = domain.DiagnosticTextLimit(preview, limit) }()
	if object == nil {
		return ""
	}
	if object.Type == proto.RuntimeRemoteObjectTypeString {
		return object.Value.Str()
	}
	if object.Type == proto.RuntimeRemoteObjectTypeUndefined {
		return "undefined"
	}
	if object.UnserializableValue != "" {
		return string(object.UnserializableValue)
	}
	if object.Type == proto.RuntimeRemoteObjectTypeBoolean || object.Type == proto.RuntimeRemoteObjectTypeNumber {
		raw, _ := object.Value.MarshalJSON()
		return string(raw)
	}
	if object.Subtype == proto.RuntimeRemoteObjectSubtypeNull {
		return "null"
	}
	if object.Preview != nil {
		parts := []string{}
		for i, property := range object.Preview.Properties {
			if i == 20 {
				break
			}
			if property.Type == proto.RuntimePropertyPreviewTypeAccessor {
				parts = append(parts, domain.DiagnosticTextLimit(property.Name, 64)+"=[accessor]")
			} else {
				parts = append(parts, domain.DiagnosticTextLimit(property.Name, 64)+"="+domain.DiagnosticTextLimit(property.Value, limit))
			}
		}
		return strings.Join(parts, ", ")
	}
	return object.Description
}
func (d *sessionDiagnostics) append(entry domain.DiagnosticEntry, network bool) {
	d.next++
	entry.ID = d.next
	entry.Text = domain.DiagnosticTextLimit(entry.Text, 2048)
	entry.URL = domain.DiagnosticTextLimit(entry.URL, 2048)
	entry.ErrorText = domain.DiagnosticTextLimit(entry.ErrorText, 2048)
	page := d.pages[entry.PageID]
	if page == nil {
		page = &diagnosticPage{console: diagnosticBuffer{pageID: entry.PageID}, network: diagnosticBuffer{pageID: entry.PageID, network: true}}
		d.pages[entry.PageID] = page
	}
	buffer := &page.console
	if network {
		buffer = &page.network
	}
	buffer.items = append(buffer.items, entry)
	stored := &buffer.items[len(buffer.items)-1]
	stored.AccountedBytes = diagnosticSize(stored)
	buffer.bytes += stored.AccountedBytes
	d.bytes += stored.AccountedBytes
	for len(buffer.items) > diagnosticEntries || buffer.bytes > diagnosticPageBytes {
		d.drop(buffer)
	}
	d.trim()
}

// Encode into a counter instead of allocating another copy of every URL and
// diagnostic string. The encoder writes one newline beyond the JSON payload.
type diagnosticByteCount int

func (c *diagnosticByteCount) Write(p []byte) (int, error) {
	*c += diagnosticByteCount(len(p))
	return len(p), nil
}

func diagnosticSize(entry *domain.DiagnosticEntry) int {
	var size diagnosticByteCount
	if err := json.NewEncoder(&size).Encode(entry); err != nil {
		return 512
	}
	return int(size) - 1 + 512
}
func (d *sessionDiagnostics) drop(buffer *diagnosticBuffer) {
	if len(buffer.items) == 0 {
		return
	}
	size := buffer.items[0].AccountedBytes
	buffer.bytes -= size
	d.bytes -= size
	buffer.dropped = buffer.items[0].ID
	buffer.items[0] = domain.DiagnosticEntry{}
	buffer.items = buffer.items[1:]
	if len(buffer.items) == 0 {
		buffer.items = nil
	}
	if buffer.network {
		d.networkDroppedCount++
		if buffer.dropped > d.networkDropped {
			d.networkDropped = buffer.dropped
		}
	} else {
		if buffer.dropped > d.consoleDropped {
			d.consoleDropped = buffer.dropped
		}
	}
	if page := d.pages[buffer.pageID]; page != nil && len(page.console.items) == 0 && len(page.network.items) == 0 {
		delete(d.pages, buffer.pageID)
	}
}
func (d *sessionDiagnostics) trim() {
	for d.bytes > diagnosticSessionBytes {
		var oldest *diagnosticBuffer
		for _, page := range d.pages {
			for _, buffer := range []*diagnosticBuffer{&page.console, &page.network} {
				if len(buffer.items) > 0 && (oldest == nil || buffer.items[0].ID < oldest.items[0].ID) {
					oldest = buffer
				}
			}
		}
		if oldest == nil {
			return
		}
		d.drop(oldest)
	}
}
func (d *sessionDiagnostics) networkFileEntry(pageID, requestID string, target proto.TargetSessionID) *domain.DiagnosticEntry {
	if target == "" {
		return d.fileEntry(pageID, requestID)
	}
	if page := d.pages[pageID]; page != nil {
		for i := len(page.network.items) - 1; i >= 0; i-- {
			entry := &page.network.items[i]
			if entry.RequestID == requestID && !entry.File.Redirect && entry.File.Capture != nil && entry.File.Capture.TargetSession == string(target) {
				return entry
			}
		}
	}
	return nil
}

func (d *sessionDiagnostics) updateRequest(pageID, requestID string, target proto.TargetSessionID, update func(*domain.DiagnosticEntry)) {
	page := d.pages[pageID]
	if page == nil {
		return
	}
	buffer := &page.network
	for i := len(buffer.items) - 1; i >= 0; i-- {
		entry := &buffer.items[i]
		if entry.RequestID != requestID {
			continue
		}
		if target != "" && (entry.File.Redirect || entry.File.Capture == nil || entry.File.Capture.TargetSession != string(target)) {
			continue
		}
		before := entry.AccountedBytes
		update(entry)
		entry.ErrorText = domain.DiagnosticTextLimit(entry.ErrorText, 2048)
		d.next++
		entry.ID = d.next
		entry.AccountedBytes = diagnosticSize(entry)
		delta := entry.AccountedBytes - before
		updated := *entry
		copy(buffer.items[i:], buffer.items[i+1:])
		buffer.items[len(buffer.items)-1] = updated
		buffer.bytes += delta
		d.bytes += delta
		for buffer.bytes > diagnosticPageBytes {
			d.drop(buffer)
		}
		d.trim()
		return
	}
}

type diagnosticCursor struct {
	Session, Kind, Page string
	After               int64
}

func (r *Runtime) Console(ctx context.Context, id string, query domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return r.diagnosticsPage(ctx, id, "console", query)
}
func (r *Runtime) Network(ctx context.Context, id string, query domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return r.diagnosticsPage(ctx, id, "network", query)
}
func (r *Runtime) diagnosticsPage(ctx context.Context, id, kind string, query domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	result := domain.DiagnosticPage{Enabled: true, Items: []domain.DiagnosticEntry{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if query.Limit == 0 {
		query.Limit = 50
	}
	if query.Limit < 1 || query.Limit > 200 {
		return result, failure("validation_error", "limit must be 1 to 200.")
	}
	cursor := diagnosticCursor{Session: id, Kind: kind, Page: query.PageID}
	if query.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(query.Cursor)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Session != id || cursor.Kind != kind || cursor.Page != query.PageID || cursor.After < 0 {
			return result, failure("invalid_cursor", "Use the cursor from this session, diagnostic kind, and page.")
		}
	}
	s, err := r.get(id)
	if err != nil {
		return result, err
	}
	if kind == "console" && !s.input.ConsoleCapture {
		result.Enabled = false
		return result, nil
	}
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	if d.redactor.Degraded() {
		result.Redaction = "degraded"
	}
	result.DroppedBefore = d.consoleDropped
	if kind == "network" {
		result.DroppedBefore = d.networkDropped
	}
	if cursor.After > d.next {
		return result, failure("invalid_cursor", "The diagnostic cursor is ahead of this session.")
	}
	for pageID, page := range d.pages {
		if query.PageID != "" && pageID != query.PageID {
			continue
		}
		buffer := &page.console
		if kind == "network" {
			buffer = &page.network
		}
		if buffer.dropped > result.DroppedBefore {
			result.DroppedBefore = buffer.dropped
		}
		for _, entry := range buffer.items {
			if entry.ID > cursor.After {
				if entry.ExcludedDocument {
					entry.URL = "[redacted URL]"
					entry.ErrorText = ""
				} else if d.captureProxyCredentials && entry.URL != "" {
					entry.URL = d.publicDiagnosticURL(entry.URL)
				}
				result.Items = append(result.Items, entry)
			}
		}
	}
	sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].ID < result.Items[j].ID })
	if len(result.Items) > query.Limit {
		result.Items = result.Items[:query.Limit]
	}
	if len(result.Items) > 0 {
		cursor.After = result.Items[len(result.Items)-1].ID
	}
	raw, _ := json.Marshal(cursor)
	result.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	return result, nil
}

type queuedDiagnostic struct {
	message       *rod.Message
	captureExtra  *queuedCaptureExtra
	page, docKey  string
	root          proto.PageFrameID
	topLoader     proto.NetworkLoaderID
	decision      domain.LoadingDecision
	directBytes   int64
	clearDecision bool
	requestID     string
	lostChunks    uint64
	decisionEpoch uint64
}

func (s *running) startDiagnostics(ctx context.Context) chan queuedDiagnostic {
	queue := make(chan queuedDiagnostic, 1024)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-queue:
				s.diagnosticEvent(event)
			}
		}
	}()
	return queue
}
func (s *running) queueDiagnostic(queue chan queuedDiagnostic, message *rod.Message) {
	switch message.Method {
	case "Runtime.executionContextCreated", "Runtime.executionContextDestroyed", "Runtime.executionContextsCleared", "Runtime.consoleAPICalled", "Runtime.exceptionThrown":
		if !s.input.ConsoleCapture {
			return
		}
	case "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFinished", "Network.loadingFailed", "Network.requestServedFromCache", "Network.dataReceived", "Target.detachedFromTarget":
	case "Network.requestWillBeSentExtraInfo", "Network.responseReceivedExtraInfo":
		if !s.captureRequested() || s.input.Capture.CaptureBodies == "" || s.input.Capture.CaptureBodies == "none" {
			return
		}
		if page := s.diagnosticLocation(message.SessionID).page; page != "" {
			if proof := reduceCaptureExtra(message); proof != nil {
				select {
				case queue <- queuedDiagnostic{page: page, captureExtra: proof}:
				default:
					s.diagnosticNetworkDrops.Add(1)
				}
			}
		}
		return
	default:
		return
	}
	location := s.diagnosticLocation(message.SessionID)
	event := queuedDiagnostic{message: message, page: location.page, docKey: fmt.Sprintf("%s:%d", message.SessionID, location.epoch), root: location.root, topLoader: location.loader}
	// Sample loss on the producing side. A request can be queued but not yet
	// processed when a later chunk is dropped. History eviction is unrelated.
	if message.Method == "Network.requestWillBeSent" || message.Method == "Network.loadingFinished" {
		event.lostChunks = s.diagnosticChunkDrops.Load()
	}
	if loading := s.currentLoading(); loading != nil && message.Method == "Network.requestWillBeSent" {
		event.decisionEpoch = loading.missed.epoch.Load()
	}
	select {
	case queue <- event:
	default:
		if strings.HasPrefix(message.Method, "Runtime.") {
			s.diagnosticConsoleDrops.Add(1)
		} else {
			if message.Method == "Network.dataReceived" {
				s.diagnosticChunkDrops.Add(1)
			}
			s.diagnosticNetworkDrops.Add(1)
		}
	}
}
func (s *running) diagnosticDropsLocked(d *sessionDiagnostics) {
	count := s.diagnosticConsoleDrops.Swap(0)
	if s.transportConsoleDrops != nil {
		count += s.transportConsoleDrops.Swap(0)
	}
	if count > 0 {
		d.next += count
		d.consoleDropped = d.next
	}
	if count := s.diagnosticNetworkDrops.Swap(0); count > 0 {
		d.next += count
		d.networkDropped = d.next
		d.networkDroppedCount += count
		if s.input.Capture != nil {
			// The missing event could contain credentials, a redirect, or a cache
			// marker. A cursor watermark cannot reconstruct its request identity.
			d.captureUncertain = true
			clear(d.captureEarly)
		}
	}
}
