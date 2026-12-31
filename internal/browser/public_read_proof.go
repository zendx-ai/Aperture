package browser

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// The Fetch API hides Set-Cookie. Only trust the unfiltered network events
// correlated to a single GET on the exact document. The observer is installed
// for one public read and retains only booleans, IDs and HTTP status codes.
type publicReadProof struct {
	target      proto.TargetSessionID
	frame       proto.PageFrameID
	loader      proto.NetworkLoaderID
	address     string
	conditional map[string]string

	mu        sync.Mutex
	rows      map[proto.NetworkRequestID]*readEvidence
	id        proto.NetworkRequestID
	ambiguous bool
	done      chan struct{}
	notified  bool
}

type readEvidence struct {
	requestExtra, responseExtra, response, finished, rejected bool
	status, networkStatus                                     int
}

func newPublicProof(doc frameDocument, address string, conditional map[string]string) *publicReadProof {
	return &publicReadProof{target: doc.session, frame: doc.frame, loader: doc.loaderID, address: address,
		conditional: conditional, rows: make(map[proto.NetworkRequestID]*readEvidence), done: make(chan struct{})}
}

func (p *publicReadProof) row(id proto.NetworkRequestID) *readEvidence {
	if row := p.rows[id]; row != nil {
		return row
	}
	row := &readEvidence{}
	if id == "" || len(id) > 128 || len(p.rows) >= 32 {
		p.ambiguous = true
		return row
	}
	p.rows[id] = row
	return row
}

func (p *publicReadProof) requestOK(headers proto.NetworkHeaders) bool {
	filtered := maps.Clone(headers)
	for name, value := range headers {
		// CDP represents a no-referrer request with a zero-length Referer.
		if strings.EqualFold(name, "referer") && value.Str() == "" {
			delete(filtered, name)
			continue
		}
		if strings.EqualFold(name, "if-none-match") || strings.EqualFold(name, "if-modified-since") {
			for key, expected := range p.conditional {
				if strings.EqualFold(key, name) && value.Str() == expected {
					delete(filtered, name)
				}
			}
		}
	}
	return captureRequestHeaders(filtered)
}

func publicMetadataOK(headers proto.NetworkHeaders, status int) bool {
	if status == 200 {
		return captureResponseHeaders(headers).ResponsePublic
	}
	switch status {
	case 304, 500, 502, 503, 504:
	default:
		return false
	}
	for name, v := range headers {
		switch strings.ToLower(name) {
		case "set-cookie", "set-cookie2", "www-authenticate", "proxy-authenticate", "location", "content-range",
			"authentication-info", "proxy-authentication-info", "clear-site-data", "retry-after", "cf-mitigated":
			return false
		case "cache-control":
			if strings.ContainsAny(v.Str(), "\r\n") {
				return false
			}
			for d := range strings.SplitSeq(strings.ToLower(v.Str()), ",") {
				key, _, _ := strings.Cut(strings.TrimSpace(d), "=")
				switch strings.TrimSpace(key) {
				case "private", "no-store", "no-cache":
					return false
				}
			}
		case "vary":
			if !strings.EqualFold(strings.TrimSpace(v.Str()), "accept-encoding") {
				return false
			}
		}
	}
	return true
}

func (p *publicReadProof) observe(msg *rod.Message) {
	if !strings.HasPrefix(msg.Method, "Network.") {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ambiguous {
		return
	}
	switch msg.Method {
	case "Network.requestWillBeSent":
		var e proto.NetworkRequestWillBeSent
		if !msg.Load(&e) || e.Request == nil {
			p.ambiguous = true
			break
		}
		if p.id != "" && p.id == e.RequestID {
			p.ambiguous = true
			break
		}
		if e.Request.URL != p.address {
			return
		}
		if p.id != "" || e.FrameID != p.frame || e.LoaderID != p.loader || e.Request.Method != "GET" ||
			e.Request.HasPostData || e.Request.URLFragment != "" || e.RedirectResponse != nil || e.RedirectHasExtraInfo ||
			e.Type != proto.NetworkResourceTypeFetch || !p.requestOK(e.Request.Headers) {
			p.ambiguous = true
			break
		}
		p.id = e.RequestID
		p.row(p.id)
	case "Network.requestWillBeSentExtraInfo":
		var e proto.NetworkRequestWillBeSentExtraInfo
		if !msg.Load(&e) {
			p.ambiguous = true
			break
		}
		if p.id != "" && e.RequestID != p.id {
			return
		}
		r := p.row(e.RequestID)
		if r.requestExtra || e.Headers == nil || e.AssociatedCookies == nil || len(e.AssociatedCookies) != 0 || e.SiteHasCookieInOtherPartition || !p.requestOK(e.Headers) {
			r.rejected = true
		}
		r.requestExtra = true
	case "Network.responseReceivedExtraInfo":
		var e proto.NetworkResponseReceivedExtraInfo
		if !msg.Load(&e) {
			p.ambiguous = true
			break
		}
		if p.id != "" && e.RequestID != p.id {
			return
		}
		r := p.row(e.RequestID)
		if r.responseExtra || e.Headers == nil || e.BlockedCookies == nil || len(e.BlockedCookies) > 0 || len(e.ExemptedCookies) > 0 ||
			e.CookiePartitionKeyOpaque || !publicMetadataOK(e.Headers, e.StatusCode) {
			r.rejected = true
		}
		r.responseExtra = true
		r.networkStatus = e.StatusCode
	case "Network.responseReceived":
		var e proto.NetworkResponseReceived
		if !msg.Load(&e) || e.Response == nil {
			p.ambiguous = true
			break
		}
		if e.RequestID != p.id {
			return
		}
		r := p.row(e.RequestID)
		res := e.Response
		if r.response || e.LoaderID != p.loader || e.FrameID != p.frame || !e.HasExtraInfo || res.URL != p.address ||
			res.FromDiskCache || res.FromPrefetchCache || res.FromServiceWorker || res.FromEarlyHints ||
			res.ServiceWorkerResponseSource != "" || res.ServiceWorkerRouterInfo != nil || res.CacheStorageCacheName != "" ||
			!p.requestOK(res.RequestHeaders) || !publicMetadataOK(res.Headers, res.Status) {
			r.rejected = true
		}
		r.response = true
		r.status = res.Status
	case "Network.requestServedFromCache":
		var e proto.NetworkRequestServedFromCache
		if !msg.Load(&e) || e.RequestID == p.id {
			p.ambiguous = true
		}
	case "Network.loadingFailed":
		var e proto.NetworkLoadingFailed
		if !msg.Load(&e) || e.RequestID == p.id {
			p.ambiguous = true
		}
	case "Network.loadingFinished":
		var e proto.NetworkLoadingFinished
		if !msg.Load(&e) {
			p.ambiguous = true
			break
		}
		if e.RequestID == p.id {
			p.row(e.RequestID).finished = true
		}
	default:
		return
	}
	r := p.rows[p.id]
	if !p.notified && (p.ambiguous || r != nil && (r.rejected || r.requestExtra && r.responseExtra && r.response && r.finished)) {
		p.notified = true
		close(p.done)
	}
}

func (p *publicReadProof) confirmed(ctx context.Context, status int) bool {
	// Replies to the evaluation and the event feed are delivered independently.
	select {
	case <-p.done:
	case <-ctx.Done():
		return false
	case <-time.After(150 * time.Millisecond):
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.rows[p.id]
	return !p.ambiguous && r != nil && !r.rejected && r.finished && r.requestExtra && r.responseExtra && r.response &&
		r.networkStatus == status && r.status == status
}
