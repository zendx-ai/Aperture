package browser

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
	"github.com/go-rod/rod/lib/proto"
)

const captureExportTimeout = 12 * time.Second
const captureReadTimeout = 750 * time.Millisecond

var _ domain.CaptureRuntime = (*Runtime)(nil)

func (s *running) captureRequested() bool {
	return s.input.Capture != nil && s.input.Capture.Enabled && len(s.input.AllowedOrigins) > 0
}

func (s *running) captureHasProxyCredentials() bool {
	proxy := s.input.Proxy
	return proxy != nil && (proxy.Username != "" || proxy.Password != "")
}

func (s *running) captureRelay() *proxyrelay.Relay {
	if !s.captureHasProxyCredentials() || !s.input.Profile.Engine.IsNative() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return nil
	}
	return s.proxyRelay
}

func captureRelayPeer(relay *proxyrelay.Relay, response *proto.NetworkResponse) bool {
	if relay == nil || response.RemotePort == nil || response.ConnectionID <= 0 {
		return false
	}
	peer := net.JoinHostPort(response.RemoteIPAddress, strconv.Itoa(*response.RemotePort))
	return relay.Addr() == "http://"+peer && captureRouteVerified(relay.CaptureState(), response.URL)
}

func captureRouteVerified(state proxyrelay.CaptureState, address string) bool {
	return state.HTTP && strings.HasPrefix(address, "http://") || state.HTTPS && strings.HasPrefix(address, "https://")
}

func (r *Runtime) CaptureEvidence(ctx context.Context, sessionID string, export bool) (*domain.ResponseEvidence, error) {
	return r.captureEvidence(ctx, sessionID, export, "", nil)
}

func (r *Runtime) captureEvidence(ctx context.Context, sessionID string, export bool, pageID string, held *runCapture) (*domain.ResponseEvidence, error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	policy, err := domain.NormalizeCapture(s.input.Capture, s.input.AllowedOrigins)
	if err != nil {
		policy = nil
	}
	result, entries, redactor, redactionEpoch := s.captureSnapshot(sessionID, export, policy, pageID)
	if !export || policy == nil {
		return result, nil
	}
	if s.captureHasProxyCredentials() {
		relay := s.captureRelay()
		if relay == nil {
			return result, nil
		}
		if !relay.CaptureState().KnownAuthMaterial {
			result.Truncated = true
			return result, nil
		}
	}

	origins := make(map[string]bool, len(s.input.AllowedOrigins))
	for _, address := range s.input.AllowedOrigins {
		origin, _ := domain.CanonicalOrigin(address)
		origins[origin] = true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	deadline, cancel := context.WithTimeout(ctx, captureExportTimeout)
	defer cancel()
	batch := captureBatch{bodies: result.Bodies, held: held}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		address, safe := captureAddress(entry.URL, redactor, s.captureHasProxyCredentials())
		if !safe {
			continue
		}
		origin, _ := domain.CanonicalOrigin(address)
		if !origins[origin] || s.allowsURL(address) != nil {
			continue
		}
		if len(result.Records) == domain.CaptureRecordLimit {
			result.Truncated = true
			break
		}
		file := fileRow(entry)
		metadata := entry.File.Capture
		record := domain.CaptureRecord{
			RequestID: strconv.FormatInt(entry.ID, 10), PageID: entry.PageID, URL: address,
			Method: entry.Method, Resource: file.Resource, Status: file.Status, MIMEType: metadata.MIME,
			ContentEncoding: metadata.Encoding, FromCache: entry.File.Cached,
			StartedAt: entry.StartedAt, FinishedAt: entry.FinishedAt,
			EncodedBytes: file.TransferBytes, DecodedBytes: file.BodyBytes,
		}
		s.captureBody(deadline, policy, entry, redactor, &record, &batch)
		result.Truncated = result.Truncated || record.State == "truncated"
		result.Records = append(result.Records, record)
	}
	s.finishCapture(result, redactionEpoch)
	return result, ctx.Err()
}

func (s *running) captureSnapshot(sessionID string, export bool, policy *domain.CapturePolicy, onlyPage string) (*domain.ResponseEvidence, []domain.DiagnosticEntry, *domain.DiagnosticRedactor, uint64) {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	result := &domain.ResponseEvidence{Stats: domain.CaptureStats{
		SessionID: sessionID, Enabled: policy != nil, DroppedBefore: d.networkDropped,
		ByPage: make(map[string]domain.TransferTotals), ByResource: make(map[string]domain.TransferTotals),
	}}
	var entries []domain.DiagnosticEntry
	if export && policy != nil {
		result.Records = []domain.CaptureRecord{}
		result.Bodies = map[string][]byte{}
		result.Truncated = d.networkDropped > 0 || d.captureUncertain || d.captureBufferLimited
	}
	for pageID, page := range d.pages {
		if onlyPage != "" && pageID != onlyPage {
			continue
		}
		for _, entry := range page.network.items {
			if !entry.File.HTTP {
				continue
			}
			file := fileRow(entry)
			result.Stats.Requests++
			result.Stats.Totals.Add(file)
			addCaptureTotal(result.Stats.ByPage, pageID, file)
			addCaptureTotal(result.Stats.ByResource, file.Resource, file)
			if c := entry.File.Capture; export && c != nil && c.Candidate && entry.Method == "GET" && policy.AllowsResponse(file.Resource, c.MIME) {
				evidence := *c
				entry.File.Capture = &evidence
				entries = append(entries, entry)
			}
		}
	}
	result.Stats.Totals.Complete(d.networkDropped)
	for _, group := range []map[string]domain.TransferTotals{result.Stats.ByPage, result.Stats.ByResource} {
		for key, total := range group {
			total.Complete(d.networkDropped)
			group[key] = total
		}
	}
	return result, entries, d.redactor, d.captureRedactionEpoch
}

func (s *running) finishCapture(result *domain.ResponseEvidence, redactionEpoch uint64) {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	knownAuthMaterial, verified := true, true
	if s.captureHasProxyCredentials() {
		var state proxyrelay.CaptureState
		if relay := s.captureRelay(); relay != nil {
			state = relay.CaptureState()
		}
		knownAuthMaterial = state.KnownAuthMaterial
		for _, record := range result.Records {
			if record.State == "complete" && !captureRouteVerified(state, record.URL) {
				verified = false
				break
			}
		}
	}
	if d.captureRedactionEpoch != redactionEpoch || d.redactor.Degraded() || !knownAuthMaterial {
		// A newly registered secret may be in an already selected address or
		// body. The transfer totals contain neither, so keep the totals only.
		clear(result.Records)
		result.Records = result.Records[:0]
		clear(result.Bodies)
		result.Truncated = true
		return
	}
	if d.captureUncertain || !verified {
		clear(result.Bodies)
		for i := range result.Records {
			record := &result.Records[i]
			if record.State == "complete" {
				record.State, record.Reason = "skipped_by_policy", "proxy_credentials"
				if d.captureUncertain {
					record.Reason = "network_evidence_changed"
				}
				record.SHA256, record.Representation, record.StoredBytes = "", "", 0
			}
		}
		result.Truncated = result.Truncated || d.captureUncertain
	}
}

func addCaptureTotal(group map[string]domain.TransferTotals, key string, file domain.PageFile) {
	total := group[key]
	total.Add(file)
	group[key] = total
}

func (s *running) captureBody(ctx context.Context, policy *domain.CapturePolicy, entry domain.DiagnosticEntry, redactor *domain.DiagnosticRedactor, record *domain.CaptureRecord, batch *captureBatch) {
	c := entry.File.Capture
	switch {
	case !policy.AllowsBody(record.Resource, record.MIMEType):
		record.State, record.Reason = "skipped_by_policy", "body_policy"
	case entry.File.Redirect || c.RedirectChain:
		record.State, record.Reason = "skipped_by_policy", "redirect"
	case entry.File.ServiceWorker || entry.File.Cached:
		record.State, record.Reason = "skipped_by_policy", "non_network_response"
	case !s.captureProxyBodyAllowed(record.URL):
		record.State, record.Reason = "skipped_by_policy", "proxy_credentials"
	case s.captureLocalResponse(entry, record.URL):
		record.State, record.Reason = "skipped_by_policy", "local_response"
	case entry.Failed || entry.FinishedAt == "":
		record.State, record.Reason = "body_unavailable", "response_incomplete"
	case !publicCaptureResponse(c, record.Resource):
		record.State, record.Reason = "skipped_by_policy", "public_response_unconfirmed"
	case record.DecodedBytes == nil || record.EncodedBytes == nil:
		record.State, record.Reason = "body_unavailable", "measurement_unavailable"
	case *record.DecodedBytes > policy.MaxBodyBytesPerResponse:
		record.State, record.Reason = "truncated", "response_limit"
	case ctx.Err() != nil:
		record.State, record.Reason = "truncated", "export_time_limit"
	default:
		s.readCaptureBody(ctx, policy, entry, redactor, record, batch)
	}
}

func (s *running) captureProxyBodyAllowed(address string) bool {
	if !s.captureHasProxyCredentials() {
		return true
	}
	if relay := s.captureRelay(); relay != nil {
		return captureRouteVerified(relay.CaptureState(), address)
	}
	return false
}

func publicCaptureResponse(c *domain.FileCaptureEvidence, resource string) bool {
	if c.Ambiguous || !c.PublicRequest || !c.ResponseSeen || !c.PublicResponse || !c.ExpectsExtra ||
		c.Extra.Ambiguous || !c.Extra.RequestSeen || !c.Extra.RequestPublic || !c.Extra.ResponseSeen ||
		!c.Extra.ResponsePublic || c.Extra.MIME != c.MIME || c.Extra.Encoding != c.Encoding {
		return false
	}
	return (resource == "document") == (c.Extra.Mode == "navigate")
}

func (s *running) captureLocalResponse(entry domain.DiagnosticEntry, address string) bool {
	if entry.File.Decision.Action != "" {
		return true
	}
	// The page override controller can serve a local copy with the upstream
	// status and headers. Exclude the configured origin while overrides are possible.
	if loading := s.currentLoading(); loading != nil && loading.overrides != nil {
		origin, _ := domain.CanonicalOrigin(address)
		if origin == loading.overrides.origin {
			return true
		}
	}
	return false
}

func (s *running) captureRequestStillValid(entry domain.DiagnosticEntry) bool {
	target := proto.TargetSessionID(entry.File.Capture.TargetSession)
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	if d.captureUncertain {
		return false
	}
	actual := d.networkFileEntry(entry.PageID, entry.RequestID, target)
	return actual != nil && actual.ID == entry.ID && *actual.File.Capture == *entry.File.Capture &&
		!actual.File.Cached && actual.File.Decision.Action == ""
}

func (s *running) readCaptureBody(ctx context.Context, policy *domain.CapturePolicy, entry domain.DiagnosticEntry, redactor *domain.DiagnosticRedactor, record *domain.CaptureRecord, batch *captureBatch) {
	if s.allowsURL(record.URL) != nil {
		record.State, record.Reason = "skipped_by_policy", "scope_evidence_changed"
		return
	}
	if !s.captureRequestStillValid(entry) {
		record.State, record.Reason = "skipped_by_policy", "network_evidence_changed"
		return
	}
	body, representation, ok := batch.held.find(*record)
	if !ok {
		if s.browser == nil {
			record.State, record.Reason = "body_unavailable", "body_read_failed"
			return
		}

		target := proto.TargetSessionID(entry.File.Capture.TargetSession)
		raw, err := s.captureCDPBody(ctx, target, proto.NetworkRequestID(entry.RequestID))
		if err != nil {
			record.State, record.Reason = "body_unavailable", "body_read_failed"
			return
		}
		if !s.captureRequestStillValid(entry) {
			record.State, record.Reason = "skipped_by_policy", "network_evidence_changed"
			return
		}

		var state, reason string
		body, representation, state, reason = captureBytes(raw, *record.DecodedBytes, policy.MaxBodyBytesPerResponse)
		if state != "" {
			record.State, record.Reason = state, reason
			return
		}
	}
	// Keep exact browser bytes or text. Omit any body that would have to
	// change to remove diagnostic secrets or recognized credential fields.
	if !redactor.AllowsEvidence(ctx, string(body)) || s.captureHasProxyCredentials() && !captureEncodedContentSafe(ctx, string(body), redactor) {
		if ctx.Err() != nil {
			record.State, record.Reason = "truncated", "export_time_limit"
			return
		}
		record.State, record.Reason = "skipped_by_policy", "redacted_content"
		return
	}
	if _, safe := captureAddress(record.URL, redactor, s.captureHasProxyCredentials()); !safe || s.allowsURL(record.URL) != nil {
		record.State, record.Reason = "skipped_by_policy", "scope_evidence_changed"
		return
	}
	if ctx.Err() != nil {
		record.State, record.Reason = "truncated", "export_time_limit"
		return
	}
	digest := sha256.Sum256(body)
	key := hex.EncodeToString(digest[:])
	if previous, ok := batch.bodies[key]; ok {
		if !slices.Equal(previous, body) {
			record.State, record.Reason = "body_unavailable", "body_identity_conflict"
			return
		}
	} else {
		size := int64(len(body))
		if size > policy.MaxTotalBytes-batch.stored {
			record.State, record.Reason = "truncated", "total_limit"
			return
		}
		batch.bodies[key] = body
		batch.stored += size
	}
	record.State, record.Representation, record.SHA256 = "complete", representation, key
	record.StoredBytes = int64(len(body))
}

func (s *running) captureCDPBody(ctx context.Context, target proto.TargetSessionID, id proto.NetworkRequestID) ([]byte, error) {
	readCtx, cancel := context.WithTimeout(ctx, captureReadTimeout)
	defer cancel()
	if err := readCtx.Err(); err != nil {
		return nil, err
	}
	s.diagnosticMu.Lock()
	d := s.diagnosticsLocked()
	s.diagnosticDropsLocked(d)
	if d.captureUncertain {
		s.diagnosticMu.Unlock()
		return nil, errors.New("network evidence changed before the body read")
	}
	if d.captureReadPending {
		s.diagnosticMu.Unlock()
		return nil, errors.New("response body read is already pending")
	}
	d.captureReadPending = true
	s.diagnosticMu.Unlock()

	// The CDP client bounds its reply wait with the context. The local
	// socket write can still stall, so allow at most one outstanding read.
	type reply struct {
		raw []byte
		err error
	}
	result := make(chan reply, 1)
	go func() {
		out := reply{err: readCtx.Err()}
		if out.err == nil {
			request := proto.NetworkGetResponseBody{RequestID: id}
			out.raw, out.err = (targetSession{s, target, readCtx}).Call(readCtx, string(target), request.ProtoReq(), request)
		}
		s.diagnosticMu.Lock()
		d.captureReadPending = false
		s.diagnosticMu.Unlock()
		result <- out
	}()
	select {
	case <-readCtx.Done():
		return nil, readCtx.Err()
	case out := <-result:
		if err := readCtx.Err(); err != nil {
			return nil, err
		}
		return out.raw, out.err
	}
}

func captureBytes(raw []byte, delivered, limit int64) (body []byte, representation, state, reason string) {
	// Network.enable configures the Chromium buffers used by getResponseBody.
	// Check the message size too before decoding a potentially escaped string.
	if int64(len(raw)) > 6*limit+4096 {
		return nil, "", "truncated", "response_limit"
	}
	var reply struct {
		Body   *string `json:"body"`
		Base64 *bool   `json:"base64Encoded"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Body == nil || reply.Base64 == nil {
		return nil, "", "body_unavailable", "invalid_body"
	}
	if *reply.Base64 {
		length := base64.StdEncoding.DecodedLen(len(*reply.Body))
		if int64(length)-2 > limit {
			return nil, "", "truncated", "response_limit"
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(*reply.Body)
		if err != nil || int64(len(decoded)) != delivered {
			return nil, "", "body_unavailable", "invalid_body"
		}
		if int64(len(decoded)) > limit {
			return nil, "", "truncated", "response_limit"
		}
		return decoded, "bytes", "", ""
	}
	if int64(len(*reply.Body)) > limit {
		return nil, "", "truncated", "response_limit"
	}
	if (*reply.Body == "") != (delivered == 0) {
		return nil, "", "body_unavailable", "invalid_body"
	}
	return []byte(*reply.Body), "decoded_text", "", ""
}
