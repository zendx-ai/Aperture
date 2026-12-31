package browser

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

const (
	maxDirectStaticBytes       = 20 << 20
	directStaticTimeout        = 20 * time.Second
	directStaticFulfillTimeout = 15 * time.Second
	directStaticMaxRedirects   = 5
	directStaticConcurrency    = 24
)

var errDirectStaticBlockedTarget = errors.New("direct-static target blocked by host or public-IP policy")

func isPublicRoutableStaticIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	if addr.Is4() {
		b := addr.As4()
		// Block CGNAT 100.64.0.0/10 and 0.0.0.0/8.
		if (b[0] == 100 && b[1] >= 64 && b[1] <= 127) || b[0] == 0 {
			return false
		}
	}
	return true
}

func safeDirectStaticDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return nil, errDirectStaticBlockedTarget
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("direct-static host could not be resolved")
	}
	for _, ip := range ips {
		if !isPublicRoutableStaticIP(ip) {
			return nil, errDirectStaticBlockedTarget
		}
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, e := netip.ParseAddrPort(address)
			if e != nil || !isPublicRoutableStaticIP(ap.Addr()) {
				return errDirectStaticBlockedTarget
			}
			return nil
		},
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

func newDirectStaticTransport(dialFn func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	if dialFn == nil {
		dialFn = safeDirectStaticDialContext
	}
	return &http.Transport{
		// Explicitly bypass both the session proxy and HTTP(S)_PROXY env vars.
		Proxy:                 nil,
		DialContext:           dialFn,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DisableCompression:    false,
	}
}

func (r *Runtime) directStaticTransportForSession() *http.Transport {
	if r == nil {
		return newDirectStaticTransport(nil)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.directStaticTransport == nil {
		r.directStaticTransport = newDirectStaticTransport(r.directStaticDial)
	}
	return r.directStaticTransport
}

type directStaticOutcome struct {
	fulfill       bool
	failClosed    bool
	fallbackProxy bool
	statusCode    int
	headers       []*proto.FetchHeaderEntry
	body          []byte
}

func originOnlyReferer(raw string, target *url.URL) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	if u.Scheme == "https" && target.Scheme == "http" {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/"
}

func copyDirectStaticRequestHeaders(dst http.Header, src proto.NetworkHeaders, kind proto.NetworkResourceType, target *url.URL) {
	allow := map[string]string{
		"accept":             "Accept",
		"accept-language":    "Accept-Language",
		"user-agent":         "User-Agent",
		"sec-ch-ua":          "Sec-CH-UA",
		"sec-ch-ua-mobile":   "Sec-CH-UA-Mobile",
		"sec-ch-ua-platform": "Sec-CH-UA-Platform",
		"sec-fetch-dest":     "Sec-Fetch-Dest",
		"sec-fetch-mode":     "Sec-Fetch-Mode",
		"sec-fetch-site":     "Sec-Fetch-Site",
		"origin":             "Origin",
	}
	if kind == proto.NetworkResourceTypeMedia {
		allow["range"] = "Range"
		allow["if-range"] = "If-Range"
	}
	for k, v := range src {
		lower := strings.ToLower(k)
		val := v.Str()
		if val == "" || strings.ContainsAny(val, "\r\n") {
			continue
		}
		if lower == "referer" {
			if origin := originOnlyReferer(val, target); origin != "" {
				dst.Set("Referer", origin)
			}
			continue
		}
		if canonical, ok := allow[lower]; ok {
			dst.Set(canonical, val)
		}
	}
}

func directStaticResponseHeaders(resp *http.Response, bodyLen int) []*proto.FetchHeaderEntry {
	allowed := map[string]string{
		"content-type":                  "Content-Type",
		"cache-control":                 "Cache-Control",
		"expires":                       "Expires",
		"etag":                          "ETag",
		"last-modified":                 "Last-Modified",
		"vary":                          "Vary",
		"access-control-allow-origin":   "Access-Control-Allow-Origin",
		"access-control-allow-methods":  "Access-Control-Allow-Methods",
		"access-control-allow-headers":  "Access-Control-Allow-Headers",
		"access-control-expose-headers": "Access-Control-Expose-Headers",
		"access-control-max-age":        "Access-Control-Max-Age",
		"timing-allow-origin":           "Timing-Allow-Origin",
		"cross-origin-resource-policy":  "Cross-Origin-Resource-Policy",
		"content-range":                 "Content-Range",
		"accept-ranges":                 "Accept-Ranges",
		"x-content-type-options":        "X-Content-Type-Options",
	}
	if !resp.Uncompressed {
		allowed["content-encoding"] = "Content-Encoding"
	}
	var headers []*proto.FetchHeaderEntry
	for name, values := range resp.Header {
		canonical, ok := allowed[strings.ToLower(name)]
		if !ok {
			continue
		}
		for _, v := range values {
			if !strings.ContainsAny(v, "\r\n") {
				headers = append(headers, &proto.FetchHeaderEntry{Name: canonical, Value: v})
			}
		}
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		headers = append(headers, &proto.FetchHeaderEntry{Name: "Content-Length", Value: strconv.Itoa(bodyLen)})
	}
	return headers
}

func fetchDirectStatic(ctx context.Context, transport *http.Transport, policy *domain.LoadingPolicy, req *proto.NetworkRequest, kind proto.NetworkResourceType) directStaticOutcome {
	if req == nil || req.Method != http.MethodGet || policy == nil {
		return directStaticOutcome{failClosed: true}
	}
	u, err := url.Parse(req.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || !policy.AllowsDirectStaticHost(u.Hostname()) {
		return directStaticOutcome{failClosed: true}
	}
	if transport == nil {
		transport = newDirectStaticTransport(nil)
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   directStaticTimeout,
		CheckRedirect: func(nextReq *http.Request, via []*http.Request) error {
			if len(via) > directStaticMaxRedirects {
				return errors.New("too many redirects")
			}
			nu := nextReq.URL
			if nu == nil || nu.Hostname() == "" || nu.User != nil || (nu.Scheme != "http" && nu.Scheme != "https") || !policy.AllowsDirectStaticHost(nu.Hostname()) {
				return errDirectStaticBlockedTarget
			}
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && nu.Scheme == "http" {
				nextReq.Header.Del("Referer")
			}
			return nil
		},
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return directStaticOutcome{failClosed: true}
	}
	copyDirectStaticRequestHeaders(httpReq.Header, req.Headers, kind, u)
	resp, err := client.Do(httpReq)
	if err != nil {
		if errors.Is(err, errDirectStaticBlockedTarget) {
			return directStaticOutcome{failClosed: true}
		}
		return directStaticOutcome{fallbackProxy: true}
	}
	defer resp.Body.Close()

	// Auth, rate-limit, geo-gate, or origin 5xx responses fall back to the
	// assigned proxy so cookie- or exit-gated assets can still load.
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return directStaticOutcome{fallbackProxy: true}
	}
	if resp.StatusCode < 200 || (resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusGone) {
		return directStaticOutcome{fallbackProxy: true}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDirectStaticBytes+1))
	if err != nil || len(body) > maxDirectStaticBytes {
		return directStaticOutcome{fallbackProxy: true}
	}
	return directStaticOutcome{
		fulfill:    true,
		statusCode: resp.StatusCode,
		headers:    directStaticResponseHeaders(resp, len(body)),
		body:       body,
	}
}
