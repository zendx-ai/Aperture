package proxyrelay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type rawHeader struct {
	Name  string
	Value string
}

type rawHTTPRequest struct {
	Method  string
	Target  string
	Version string
	Headers []rawHeader
	Body    []byte
	Chunked bool
	HasCL   bool
	CL      int64
}

type rawHTTPResponse struct {
	Proto      string
	StatusCode int
	StatusLine string
	Headers    []rawHeader
}

func (r *rawHTTPResponse) headerValues(name string) []string {
	var vals []string
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			vals = append(vals, h.Value)
		}
	}
	return vals
}

func (r *rawHTTPResponse) headerValue(name string) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

type Transport struct {
	// Aggregate proof only. Never keep challenge data, target names or
	// credentials in evidence. CONNECT is opaque after the proxy response.
	captureTunnelVerified   atomic.Bool
	captureTunnelUnverified atomic.Bool
	captureOpaqueProxyAuth  atomic.Bool
	upstream                Upstream
	dialer                  net.Dialer
	auth                    authCache
	mu                      sync.Mutex
	conns                   map[net.Conn]struct{}
	closed                  bool
}

func NewTransport(up Upstream) *Transport {
	return &Transport{
		upstream: up,
		dialer: net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		},
		conns: map[net.Conn]struct{}{},
	}
}

func (t *Transport) track(c net.Conn) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		_ = c.Close()
		return &ProxyConnectError{Category: "closed", Status: 502, Message: "Proxy transport is closed."}
	}
	t.conns[c] = struct{}{}
	return nil
}

func (t *Transport) untrack(c net.Conn) {
	t.mu.Lock()
	delete(t.conns, c)
	t.mu.Unlock()
}

func (t *Transport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	clear(t.conns)
	t.mu.Unlock()
	var firstErr error
	for _, c := range conns {
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (t *Transport) dialProxy(ctx context.Context) (net.Conn, error) {
	addr := net.JoinHostPort(t.upstream.Endpoint.Host, strconv.Itoa(t.upstream.Endpoint.Port))
	rawConn, err := t.dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, classifyNetErr(err, "dial upstream proxy")
	}
	if t.upstream.Endpoint.Scheme == "https" {
		cfg := &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: strings.Split(t.upstream.Endpoint.Host, "%")[0],
			NextProtos: []string{"http/1.1"},
		}
		if t.upstream.TLSConfig != nil {
			cfg = t.upstream.TLSConfig.Clone()
			if cfg.ServerName == "" {
				cfg.ServerName = strings.Split(t.upstream.Endpoint.Host, "%")[0]
			}
			cfg.NextProtos = []string{"http/1.1"}
		}
		tlsConn := tls.Client(rawConn, cfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return nil, classifyNetErr(err, "TLS handshake with upstream proxy")
		}
		rawConn = tlsConn
	}
	if err := t.track(rawConn); err != nil {
		return nil, err
	}
	return &trackedConn{Conn: rawConn, onClose: func() { t.untrack(rawConn) }}, nil
}

func (t *Transport) DialContext(ctx context.Context, network, targetAddr string) (net.Conn, error) {
	if network != "" && !strings.HasPrefix(network, "tcp") {
		return nil, &ProxyConnectError{Category: "unsupported_network", Status: 400, Message: "Only TCP proxy tunneling is supported."}
	}
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil || host == "" {
		return nil, &ProxyConnectError{Category: "invalid_target", Status: 400, Message: "Invalid proxy target address."}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, &ProxyConnectError{Category: "invalid_target", Status: 400, Message: "Invalid proxy target port."}
	}

	if t.upstream.Endpoint.Scheme == "socks5" {
		return t.dialSOCKS5(ctx, host, port)
	}
	return t.dialHTTPConnect(ctx, targetAddr)
}

func (t *Transport) dialSOCKS5(ctx context.Context, targetHost string, targetPort int) (net.Conn, error) {
	conn, err := t.dialProxy(ctx)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	defer close(done)

	// Method negotiation: offer No-Auth (0x00) if unauthenticated, Username/Password (0x02) if authenticated.
	var methods []byte
	if t.upstream.HasCredentials() {
		methods = []byte{0x02}
	} else {
		methods = []byte{0x00}
	}
	hello := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(hello); err != nil {
		_ = conn.Close()
		return nil, classifyNetErr(err, "SOCKS5 greeting")
	}
	var chosen [2]byte
	if _, err := io.ReadFull(conn, chosen[:]); err != nil {
		_ = conn.Close()
		return nil, classifyNetErr(err, "SOCKS5 greeting reply")
	}
	if chosen[0] != 0x05 {
		_ = conn.Close()
		return nil, &ProxyConnectError{Category: "protocol_error", Status: 502, Message: "Invalid SOCKS5 version reply."}
	}
	if chosen[1] == 0xFF {
		_ = conn.Close()
		if t.upstream.HasCredentials() {
			return nil, &AuthUnsupportedError{Scheme: "SOCKS5"}
		}
		return nil, &AuthFailedError{Message: "SOCKS5 proxy requires authentication."}
	}
	if chosen[1] != methods[0] {
		_ = conn.Close()
		return nil, &AuthUnsupportedError{Scheme: fmt.Sprintf("SOCKS5(method=0x%02x)", chosen[1])}
	}
	if chosen[1] == 0x02 {
		if len(t.upstream.Username) > 255 || len(t.upstream.Password) > 255 {
			_ = conn.Close()
			return nil, &AuthFailedError{Message: "SOCKS5 username or password exceeds 255 bytes."}
		}
		authReq := make([]byte, 0, 3+len(t.upstream.Username)+len(t.upstream.Password))
		authReq = append(authReq, 0x01, byte(len(t.upstream.Username)))
		authReq = append(authReq, t.upstream.Username...)
		authReq = append(authReq, byte(len(t.upstream.Password)))
		authReq = append(authReq, t.upstream.Password...)
		if _, err := conn.Write(authReq); err != nil {
			clear(authReq)
			_ = conn.Close()
			return nil, classifyNetErr(err, "SOCKS5 auth request")
		}
		clear(authReq)
		var authReply [2]byte
		if _, err := io.ReadFull(conn, authReply[:]); err != nil {
			_ = conn.Close()
			return nil, classifyNetErr(err, "SOCKS5 auth reply")
		}
		if authReply[0] != 0x01 {
			_ = conn.Close()
			return nil, &ProxyConnectError{Category: "protocol_error", Status: 502, Message: "Invalid SOCKS5 authentication reply version."}
		}
		if authReply[1] != 0x00 {
			_ = conn.Close()
			return nil, &AuthFailedError{Message: "SOCKS5 proxy rejected credentials."}
		}
	}

	// CONNECT request: send domain names with ATYP 0x03 so resolution happens on the proxy host.
	req := make([]byte, 0, 7+len(targetHost))
	req = append(req, 0x05, 0x01, 0x00)
	if ip, parseErr := netip.ParseAddr(targetHost); parseErr == nil {
		if ip.Is4() {
			a4 := ip.As4()
			req = append(req, 0x01)
			req = append(req, a4[:]...)
		} else {
			a16 := ip.As16()
			req = append(req, 0x04)
			req = append(req, a16[:]...)
		}
	} else {
		if len(targetHost) > 255 {
			_ = conn.Close()
			return nil, &ProxyConnectError{Category: "invalid_target", Status: 400, Message: "Target domain exceeds 255 bytes for SOCKS5."}
		}
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, targetHost...)
	}
	req = append(req, byte(targetPort>>8), byte(targetPort))
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, classifyNetErr(err, "SOCKS5 CONNECT")
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		_ = conn.Close()
		return nil, classifyNetErr(err, "SOCKS5 CONNECT reply")
	}
	if hdr[0] != 0x05 {
		_ = conn.Close()
		return nil, &ProxyConnectError{Category: "protocol_error", Status: 502, Message: "Invalid SOCKS5 CONNECT version."}
	}
	var skip int
	switch hdr[3] {
	case 0x01:
		skip = 4 + 2
	case 0x04:
		skip = 16 + 2
	case 0x03:
		var ln [1]byte
		if _, err := io.ReadFull(conn, ln[:]); err != nil {
			_ = conn.Close()
			return nil, classifyNetErr(err, "SOCKS5 reply address length")
		}
		skip = int(ln[0]) + 2
	default:
		_ = conn.Close()
		return nil, &ProxyConnectError{Category: "protocol_error", Status: 502, Message: "Invalid SOCKS5 address type."}
	}
	if _, err := io.CopyN(io.Discard, conn, int64(skip)); err != nil {
		_ = conn.Close()
		return nil, classifyNetErr(err, "SOCKS5 reply address")
	}
	if hdr[1] != 0x00 {
		_ = conn.Close()
		return nil, &ProxyConnectError{Category: fmt.Sprintf("socks5_status_%d", hdr[1]), Status: 502, Message: fmt.Sprintf("SOCKS5 proxy rejected CONNECT with code %d.", hdr[1])}
	}
	_ = conn.SetDeadline(time.Time{})
	// Authenticated SOCKS5 only offers username/password, and the method,
	// authentication response and CONNECT reply have all been verified.
	if chosen[1] == 0x02 {
		t.captureTunnelVerified.Store(true)
	}
	return conn, nil
}

func (t *Transport) dialHTTPConnect(ctx context.Context, targetAddr string) (net.Conn, error) {
	var authHeader string
	var authScheme string
	var authChal *authChallenge
	if hdr, ok := t.auth.preemptiveHeader(t.upstream, "CONNECT", targetAddr); ok {
		authHeader = hdr
	}

	const maxAttempts = 3 // initial + up to 2 407 challenge retries
	for attempt := 0; attempt < maxAttempts; attempt++ {
		conn, err := t.dialProxy(ctx)
		if err != nil {
			return nil, err
		}
		stopDeadline := watchDeadline(ctx, conn)
		br := bufio.NewReaderSize(conn, 16*1024)

		var req bytes.Buffer
		req.WriteString("CONNECT ")
		req.WriteString(targetAddr)
		req.WriteString(" HTTP/1.1\r\nHost: ")
		req.WriteString(targetAddr)
		req.WriteString("\r\nProxy-Connection: Keep-Alive\r\n")
		if authHeader != "" {
			req.WriteString("Proxy-Authorization: ")
			req.WriteString(authHeader)
			req.WriteString("\r\n")
		}
		req.WriteString("\r\n")

		if _, err := conn.Write(req.Bytes()); err != nil {
			stopDeadline()
			_ = conn.Close()
			return nil, classifyNetErr(err, "HTTP CONNECT request")
		}

		resp, err := readRawHTTPResponse(br)
		if err != nil {
			stopDeadline()
			_ = conn.Close()
			return nil, classifyNetErr(err, "HTTP CONNECT response")
		}
		if resp.StatusCode == 200 {
			if len(resp.headerValues("Proxy-Authenticate")) != 0 || len(resp.headerValues("Proxy-Authentication-Info")) != 0 {
				t.captureOpaqueProxyAuth.Store(true)
			}
			if strings.HasPrefix(authHeader, "Basic ") {
				t.captureTunnelVerified.Store(true)
			} else {
				t.captureTunnelUnverified.Store(true)
			}
			stopDeadline()
			_ = conn.SetDeadline(time.Time{})
			if authHeader != "" && authScheme != "" {
				t.auth.markSuccess(authScheme, authChal)
			}
			return newBufferedConn(conn, br), nil
		}
		_ = drainBoundedResponse(br, resp, 64*1024)
		stopDeadline()
		_ = conn.Close()

		if resp.StatusCode == 407 {
			if attempt >= maxAttempts-1 {
				return nil, &AuthFailedError{Message: "Upstream proxy rejected credentials after bounded retries."}
			}
			t.auth.clearDigest()
			chalHeaders := resp.headerValues("Proxy-Authenticate")
			hdr, scheme, ch, chalErr := t.auth.respondChallenge(t.upstream, chalHeaders, "CONNECT", targetAddr)
			if chalErr != nil {
				return nil, chalErr
			}
			authHeader, authScheme, authChal = hdr, scheme, ch
			continue
		}
		return nil, &ProxyConnectError{Category: fmt.Sprintf("status_%d", resp.StatusCode), Status: 502, Message: fmt.Sprintf("Upstream proxy returned HTTP %d on CONNECT.", resp.StatusCode)}
	}
	return nil, &AuthFailedError{Message: "Upstream proxy authentication retries exhausted."}
}

func (t *Transport) NewHTTPClient() *http.Client {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	tr := &http.Transport{
		DialContext:         t.DialContext,
		TLSClientConfig:     tlsCfg,
		DisableKeepAlives:   true,
		ForceAttemptHTTP2:   false,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func readRawHTTPResponse(br *bufio.Reader) (*rawHTTPResponse, error) {
	line, err := readCRLFLine(br, 16*1024)
	if err != nil {
		return nil, err
	}
	sp1 := strings.IndexByte(line, ' ')
	if sp1 <= 0 {
		return nil, errors.New("malformed HTTP status line")
	}
	proto := line[:sp1]
	rest := strings.TrimLeft(line[sp1+1:], " ")
	if len(rest) < 3 {
		return nil, errors.New("malformed HTTP status code")
	}
	code, err := strconv.Atoi(rest[:3])
	if err != nil || code < 100 || code > 599 {
		return nil, errors.New("invalid HTTP status code")
	}
	headers, err := readRawHeaders(br, false)
	if err != nil {
		return nil, err
	}
	return &rawHTTPResponse{
		Proto:      proto,
		StatusCode: code,
		StatusLine: line,
		Headers:    headers,
	}, nil
}

func readCRLFLine(br *bufio.Reader, maxLen int) (string, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf)+len(chunk) > maxLen {
			return "", errors.New("HTTP line exceeds limit")
		}
		buf = append(buf, chunk...)
		if err == nil {
			line := string(buf)
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(buf) == 0 {
			return "", err
		}
		line := string(buf)
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
		return line, err
	}
}

func readRawHeaders(br *bufio.Reader, rejectAmbiguousTE bool) ([]rawHeader, error) {
	var headers []rawHeader
	var hasCL, hasTE bool
	for i := 0; i < 256; i++ {
		line, err := readCRLFLine(br, 32*1024)
		if err != nil {
			return nil, err
		}
		if line == "" {
			if rejectAmbiguousTE && hasCL && hasTE {
				return nil, errors.New("conflicting Content-Length and Transfer-Encoding headers")
			}
			return headers, nil
		}
		if line[0] == ' ' || line[0] == '\t' {
			return nil, errors.New("obsolete HTTP header line folding is rejected")
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, errors.New("malformed HTTP header line")
		}
		name := line[:colon]
		if strings.ContainsAny(name, " \t") {
			return nil, errors.New("malformed HTTP header name")
		}
		val := strings.TrimLeft(line[colon+1:], " \t")
		if strings.EqualFold(name, "Content-Length") {
			hasCL = true
		}
		if strings.EqualFold(name, "Transfer-Encoding") {
			hasTE = true
		}
		headers = append(headers, rawHeader{Name: name, Value: val})
	}
	return nil, errors.New("too many HTTP headers")
}

func drainBoundedResponse(br *bufio.Reader, resp *rawHTTPResponse, limit int64) error {
	if clStr := resp.headerValue("Content-Length"); clStr != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(clStr), 10, 64)
		if err != nil || n < 0 || n > limit {
			return errors.New("body exceeds drain limit")
		}
		_, err = io.CopyN(io.Discard, br, n)
		return err
	}
	if strings.Contains(strings.ToLower(resp.headerValue("Transfer-Encoding")), "chunked") {
		var total int64
		for {
			sizeLine, err := readCRLFLine(br, 256)
			if err != nil {
				return err
			}
			sizePart, _, _ := strings.Cut(sizeLine, ";")
			n, err := strconv.ParseInt(strings.TrimSpace(sizePart), 16, 64)
			if err != nil || n < 0 || total+n > limit {
				return errors.New("chunked body exceeds limit")
			}
			if n == 0 {
				_, err = readCRLFLine(br, 256)
				return err
			}
			if _, err := io.CopyN(io.Discard, br, n+2); err != nil {
				return err
			}
			total += n
		}
	}
	return nil
}

func watchDeadline(ctx context.Context, conn net.Conn) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() { close(done) }
}

func classifyNetErr(err error, op string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &ProxyConnectError{Category: "timeout", Status: 504, Message: "Upstream proxy timed out during " + op + "."}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &ProxyConnectError{Category: "timeout", Status: 504, Message: "Upstream proxy timed out during " + op + "."}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return &ProxyConnectError{Category: "dns", Status: 502, Message: "Upstream proxy host DNS lookup failed."}
	}
	msg := err.Error()
	if strings.Contains(msg, "tls:") || strings.Contains(msg, "x509:") {
		return &ProxyConnectError{Category: "tls", Status: 502, Message: "Upstream proxy TLS verification failed."}
	}
	if strings.Contains(msg, "connection refused") {
		return &ProxyConnectError{Category: "refused", Status: 502, Message: "Upstream proxy refused connection."}
	}
	return &ProxyConnectError{Category: "network", Status: 502, Message: "Upstream proxy network failure during " + op + "."}
}

type trackedConn struct {
	net.Conn
	once    sync.Once
	onClose func()
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.onClose)
	return err
}

func (c *trackedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}

type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func newBufferedConn(c net.Conn, br *bufio.Reader) net.Conn {
	if br.Buffered() == 0 {
		return c
	}
	return &bufferedConn{Conn: c, br: br}
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.br.Read(p)
}

func (b *bufferedConn) CloseWrite() error {
	if cw, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return b.Close()
}
