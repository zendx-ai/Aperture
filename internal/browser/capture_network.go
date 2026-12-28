package browser

import (
	"mime"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

type captureRequestKey struct {
	target proto.TargetSessionID
	id     proto.NetworkRequestID
}

type queuedCaptureExtra struct {
	key   captureRequestKey
	proof domain.FileCaptureExtra
}

func reduceCaptureExtra(message *rod.Message) *queuedCaptureExtra {
	if message.Method == "Network.requestWillBeSentExtraInfo" {
		var e proto.NetworkRequestWillBeSentExtraInfo
		if !message.Load(&e) {
			return nil
		}
		return &queuedCaptureExtra{captureRequestKey{message.SessionID, e.RequestID}, captureRequestExtra(e)}
	}
	var e proto.NetworkResponseReceivedExtraInfo
	if !message.Load(&e) {
		return nil
	}
	proof := captureResponseHeaders(e.Headers)
	proof.ResponseSeen = true
	proof.ResponsePublic = proof.ResponsePublic && e.StatusCode == 200 && e.BlockedCookies != nil &&
		len(e.BlockedCookies) == 0 && len(e.ExemptedCookies) == 0 && !e.CookiePartitionKeyOpaque
	return &queuedCaptureExtra{captureRequestKey{message.SessionID, e.RequestID}, proof}
}

func captureNetworkEnable(launch domain.RuntimeLaunch) proto.NetworkEnable {
	p, err := domain.NormalizeCapture(launch.Capture, launch.AllowedOrigins)
	if err != nil || p == nil || p.CaptureBodies == "none" {
		return proto.NetworkEnable{}
	}
	// Chromium owns the body buffer. No response content enters the diagnostic
	// queue, and each target can evict bodies before an export requests them.
	return proto.NetworkEnable{
		MaxTotalBufferSize:    new(max(4<<20, int(p.MaxTotalBytes))),
		MaxResourceBufferSize: new(int(p.MaxBodyBytesPerResponse)),
	}
}

func captureAddress(raw string, redactor *domain.DiagnosticRedactor) (string, bool) {
	address, err := domain.CaptureURL(raw)
	if err != nil || redactor.Degraded() || redactor.URL(raw) != raw || redactor.Text(raw) != raw {
		return "", false
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsFunc(decoded, unicode.IsControl) ||
		strings.Contains(strings.ToLower(decoded), "[redacted") || domain.PublicURL(decoded) != decoded || redactor.Text(decoded) != decoded {
		return "", false
	}
	return address, !redactor.Degraded()
}

func (d *sessionDiagnostics) captureStart(page string, target proto.TargetSessionID, e proto.NetworkRequestWillBeSent) *domain.FileCaptureEvidence {
	// Use the original address here. The diagnostic URL drops queries and
	// credentials, and therefore cannot prove their absence.
	_, safe := captureAddress(e.Request.URL, d.redactor)
	key := captureRequestKey{target, e.RequestID}
	extra := d.captureEarly[key]
	delete(d.captureEarly, key)
	old := d.networkFileEntry(page, string(e.RequestID), target)
	if old != nil {
		old.File.Capture.Ambiguous = true
	}
	return &domain.FileCaptureEvidence{
		TargetSession: string(target), Loader: string(e.LoaderID), Candidate: safe && e.Request.URLFragment == "",
		PublicRequest: target != "" && e.LoaderID != "" && e.Request.Method == "GET" && !e.Request.HasPostData &&
			e.Request.PostData == "" && len(e.Request.PostDataEntries) == 0 && e.Request.TrustTokenParams == nil &&
			captureRequestHeaders(e.Request.Headers),
		RedirectChain: e.RedirectResponse != nil || e.RedirectHasExtraInfo,
		Ambiguous:     old != nil, Extra: extra,
	}
}

func (d *sessionDiagnostics) captureResponse(entry *domain.DiagnosticEntry, e proto.NetworkResponseReceived) {
	c := entry.File.Capture
	if c == nil {
		return
	}
	address, safe := captureAddress(e.Response.URL, d.redactor)
	request, requestSafe := captureAddress(entry.URL, d.redactor)
	kind := strings.ToLower(strings.TrimSpace(e.Response.MIMEType))
	if captureMIME(kind) {
		c.MIME = kind
	}
	proof := captureResponseHeaders(e.Response.Headers)
	c.Encoding = proof.Encoding
	c.Ambiguous = c.Ambiguous || c.ResponseSeen || string(e.LoaderID) != c.Loader ||
		(e.FrameID != "" && string(e.FrameID) != entry.Frame)
	c.Candidate = c.Candidate && safe && requestSafe && address == request
	c.ResponseSeen = true
	c.ExpectsExtra = e.HasExtraInfo
	c.PublicResponse = e.Response.Status == 200 && proof.ResponsePublic && proof.MIME == c.MIME &&
		captureRequestHeaders(e.Response.RequestHeaders) && !e.Response.FromEarlyHints &&
		e.Response.ServiceWorkerResponseSource == "" && e.Response.ServiceWorkerRouterInfo == nil &&
		e.Response.CacheStorageCacheName == ""
}

func (d *sessionDiagnostics) captureExtra(page string, key captureRequestKey, extra domain.FileCaptureExtra) {
	if page == "" || key.target == "" || key.id == "" || len(key.id) > 128 || d.captureUncertain {
		return
	}
	if entry := d.networkFileEntry(page, string(key.id), key.target); entry != nil {
		mergeCaptureExtra(&entry.File.Capture.Extra, extra)
		return
	}
	// CDP does not promise that either ExtraInfo event follows the main event.
	// Keep only reduced proofs for orphans. Overflow discards any proof whose
	// correlation is now uncertain.
	if len(d.captureEarly) >= domain.CaptureRecordLimit {
		clear(d.captureEarly)
		d.captureUncertain = true
		return
	}
	if d.captureEarly == nil {
		d.captureEarly = make(map[captureRequestKey]domain.FileCaptureExtra)
	}
	pending := d.captureEarly[key]
	mergeCaptureExtra(&pending, extra)
	d.captureEarly[key] = pending
}

func mergeCaptureExtra(dst *domain.FileCaptureExtra, event domain.FileCaptureExtra) {
	if (event.RequestSeen && dst.RequestSeen) || (event.ResponseSeen && dst.ResponseSeen) {
		dst.Ambiguous = true
	}
	if event.RequestSeen {
		dst.RequestSeen, dst.RequestPublic, dst.Mode = true, event.RequestPublic, event.Mode
	}
	if event.ResponseSeen {
		dst.ResponseSeen, dst.ResponsePublic = true, event.ResponsePublic
		dst.MIME, dst.Encoding = event.MIME, event.Encoding
	}
}

func captureRequestExtra(e proto.NetworkRequestWillBeSentExtraInfo) domain.FileCaptureExtra {
	mode, site := "", ""
	var modeSeen, siteSeen bool
	for name, value := range e.Headers {
		switch strings.ToLower(name) {
		case "sec-fetch-mode":
			if modeSeen {
				return domain.FileCaptureExtra{RequestSeen: true}
			}
			mode, modeSeen = value.Str(), true
		case "sec-fetch-site":
			if siteSeen {
				return domain.FileCaptureExtra{RequestSeen: true}
			}
			site, siteSeen = value.Str(), true
		}
	}
	switch mode {
	case "navigate", "cors", "same-origin":
	case "no-cors":
		// A cross-origin no-cors fetch could expose an opaque response.
		if site != "same-origin" {
			mode = ""
		}
	default:
		mode = ""
	}
	return domain.FileCaptureExtra{
		RequestSeen: true, Mode: mode,
		RequestPublic: mode != "" && e.AssociatedCookies != nil && len(e.AssociatedCookies) == 0 &&
			!e.SiteHasCookieInOtherPartition && captureRequestHeaders(e.Headers),
	}
}

func captureRequestHeaders(headers proto.NetworkHeaders) bool {
	for name, value := range headers {
		switch strings.ToLower(name) {
		case ":authority", "host":
			if strings.ContainsAny(value.Str(), "@/?#\\") {
				return false
			}
		case ":method":
			if value.Str() != "GET" {
				return false
			}
		case ":path":
			if !strings.HasPrefix(value.Str(), "/") || strings.ContainsAny(value.Str(), "?#\\") {
				return false
			}
		case ":scheme":
			if value.Str() != "http" && value.Str() != "https" {
				return false
			}
		case "accept", "accept-encoding", "accept-language",
			"user-agent", "connection", "proxy-connection", "priority", "upgrade-insecure-requests", "cache-control", "pragma",
			"sec-fetch-site", "sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest",
			"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "sec-ch-ua-arch", "sec-ch-ua-bitness",
			"sec-ch-ua-full-version", "sec-ch-ua-full-version-list", "sec-ch-ua-model", "sec-ch-ua-platform-version",
			"sec-ch-ua-wow64", "sec-ch-ua-form-factors", "dnt", "sec-gpc":
		case "referer", "origin":
			if _, err := domain.CaptureURL(value.Str()); err != nil {
				return false
			}
		default:
			// Even nonstandard header names can carry sign-in credentials.
			return false
		}
	}
	return true
}

func captureResponseHeaders(headers proto.NetworkHeaders) domain.FileCaptureExtra {
	var proof domain.FileCaptureExtra
	var cacheControl, contentType, encoding, vary string
	seen := make(map[string]bool, 4)
	for name, value := range headers {
		field := strings.ToLower(name)
		switch field {
		case "set-cookie", "set-cookie2", "www-authenticate", "proxy-authenticate",
			"authentication-info", "proxy-authentication-info", "content-range", "location", "clear-site-data":
			return proof
		case "cache-control", "content-type", "content-encoding", "vary":
			if seen[field] || strings.ContainsAny(value.Str(), "\r\n") {
				return proof
			}
			seen[field] = true
			switch field {
			case "cache-control":
				cacheControl = value.Str()
			case "content-type":
				contentType = value.Str()
			case "content-encoding":
				encoding = value.Str()
			case "vary":
				vary = value.Str()
			}
		}
	}
	if !explicitlyPublicCacheControl(cacheControl) || (seen["vary"] && !strings.EqualFold(strings.TrimSpace(vary), "accept-encoding")) {
		return proof
	}
	if len(contentType) > 512 || len(encoding) > 32 {
		return proof
	}
	mimeType, _, err := mime.ParseMediaType(contentType)
	if err != nil || !captureMIME(mimeType) {
		return proof
	}
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	switch encoding {
	case "identity", "gzip", "br", "deflate", "zstd":
	case "":
		if seen["content-encoding"] {
			return proof
		}
	default:
		return proof
	}
	return domain.FileCaptureExtra{ResponsePublic: true, MIME: mimeType, Encoding: encoding}
}

func captureMIME(mimeType string) bool {
	return (&domain.CapturePolicy{Enabled: true}).AllowsResponse("document", mimeType)
}

func explicitlyPublicCacheControl(raw string) bool {
	// Reject quoted values and folded lines. Splitting them as ordinary
	// directives could misread a quoted "public" as its own directive.
	if len(raw) > 2048 || strings.ContainsAny(raw, "\"\\\r\n") {
		return false
	}
	var public bool
	for directive := range strings.SplitSeq(strings.ToLower(raw), ",") {
		name, _, args := strings.Cut(strings.TrimSpace(directive), "=")
		switch strings.TrimSpace(name) {
		case "private", "no-store", "":
			return false
		case "public":
			if args || public {
				return false
			}
			public = true
		}
	}
	return public
}
