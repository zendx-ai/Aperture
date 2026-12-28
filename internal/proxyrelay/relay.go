package proxyrelay

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Relay struct {
	transport *Transport
	listener  net.Listener
	mu        sync.Mutex
	conns     map[net.Conn]struct{}
	closed    bool
	wg        sync.WaitGroup
	// Once an HTTP GET could produce a 200 without the Basic-only proof,
	// a browser response from this peer alone cannot distinguish that request.
	captureHTTPUnverified atomic.Bool
	captureHTTPVerified   atomic.Bool
}

func Start(up Upstream) (*Relay, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, &ProxyConnectError{Category: "relay_listen", Status: 502, Message: "Local credential relay failed to listen."}
	}
	r := &Relay{
		transport: NewTransport(up),
		listener:  ln,
		conns:     map[net.Conn]struct{}{},
	}
	r.wg.Add(1)
	go r.acceptLoop()
	return r, nil
}

func (r *Relay) Addr() string {
	return "http://" + r.listener.Addr().String()
}

// CaptureState is proof from the local relay, never a network probe.
// The HTTP and CONNECT paths are independent. One unverified success
// invalidates its path for the rest of this relay's lifetime.
type CaptureState struct {
	KnownAuthMaterial bool
	HTTP              bool
	HTTPS             bool
}

func (r *Relay) CaptureState() CaptureState {
	r.mu.Lock()
	live := !r.closed
	r.mu.Unlock()
	t := r.transport
	t.auth.mu.Lock()
	known := !t.auth.digestGenerated && !t.captureOpaqueProxyAuth.Load()
	t.auth.mu.Unlock()
	state := CaptureState{KnownAuthMaterial: known}
	if live && known && t.upstream.Endpoint.Scheme == "socks5" && t.upstream.HasCredentials() {
		state.HTTP = t.captureTunnelVerified.Load()
		state.HTTPS = state.HTTP
	}
	if live && known && t.upstream.HasCredentials() &&
		(t.upstream.Endpoint.Scheme == "http" || t.upstream.Endpoint.Scheme == "https") {
		state.HTTP = r.captureHTTPVerified.Load() && !r.captureHTTPUnverified.Load()
		state.HTTPS = t.captureTunnelVerified.Load() && !t.captureTunnelUnverified.Load()
	}
	return state
}

func (r *Relay) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	conns := make([]net.Conn, 0, len(r.conns))
	for c := range r.conns {
		conns = append(conns, c)
	}
	clear(r.conns)
	r.mu.Unlock()

	lnErr := r.listener.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	trErr := r.transport.Close()
	r.wg.Wait()
	if lnErr != nil {
		return lnErr
	}
	return trErr
}

func (r *Relay) trackConn(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.conns[c] = struct{}{}
	return true
}

func (r *Relay) untrackConn(c net.Conn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

func (r *Relay) acceptLoop() {
	defer r.wg.Done()
	for {
		c, err := r.listener.Accept()
		if err != nil {
			return
		}
		if addr, ok := c.RemoteAddr().(*net.TCPAddr); !ok || !addr.IP.IsLoopback() {
			_ = c.Close()
			continue
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(30 * time.Second)
		}
		if !r.trackConn(c) {
			_ = c.Close()
			continue
		}
		r.wg.Add(1)
		go func(conn net.Conn) {
			defer r.wg.Done()
			defer func() {
				r.untrackConn(conn)
				_ = conn.Close()
			}()
			r.serveClient(conn)
		}(c)
	}
}

func (r *Relay) serveClient(client net.Conn) {
	br := bufio.NewReaderSize(client, 16*1024)
	for {
		line, err := readCRLFLine(br, 32*1024)
		if err != nil {
			return
		}
		if line == "" {
			continue
		}
		method, target, proto, ok := parseRequestLine(line)
		if !ok {
			writeBadRequest(client)
			return
		}
		headers, err := readRawHeaders(br, true)
		if err != nil {
			writeBadRequest(client)
			return
		}
		if strings.EqualFold(method, "CONNECT") {
			r.handleConnect(client, br, target)
			return
		}
		keepGoing := r.handleHTTP(client, br, method, target, proto, headers)
		if !keepGoing {
			return
		}
	}
}

func (r *Relay) handleConnect(client net.Conn, br *bufio.Reader, target string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	upConn, err := r.transport.DialContext(ctx, "tcp", target)
	cancel()
	if err != nil {
		writeBadGateway(client)
		return
	}
	defer upConn.Close()

	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	spliceStreams(newBufferedConn(client, br), upConn)
}

func (r *Relay) handleHTTP(client net.Conn, br *bufio.Reader, method, target, proto string, headers []rawHeader) bool {
	if isChunkedHeaders(headers) {
		return r.handleStreamingHTTP(client, br, method, target, proto, headers)
	}
	var bodyBytes []byte
	if clStr := firstHeaderValue(headers, "Content-Length"); clStr != "" {
		cl, err := strconv.ParseInt(strings.TrimSpace(clStr), 10, 64)
		if err != nil || cl < 0 {
			writeBadRequest(client)
			return false
		}
		if cl > 4<<20 {
			return r.handleStreamingHTTP(client, br, method, target, proto, headers)
		}
		bodyBytes = make([]byte, cl)
		if _, err := io.ReadFull(br, bodyBytes); err != nil {
			return false
		}
	}

	clientClose := hasConnectionClose(headers) || proto == "HTTP/1.0"
	if r.transport.upstream.Endpoint.Scheme == "socks5" {
		return r.forwardViaSOCKS5(client, br, method, target, proto, headers, bodyBytes, clientClose)
	}
	return r.forwardViaHTTPProxy(client, br, method, target, proto, headers, bodyBytes, clientClose)
}

func (r *Relay) forwardViaSOCKS5(client net.Conn, br *bufio.Reader, method, target, proto string, headers []rawHeader, body []byte, clientClose bool) bool {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		writeBadRequest(client)
		return false
	}
	dialTarget := u.Host
	if u.Port() == "" {
		dialTarget = net.JoinHostPort(u.Hostname(), "80")
	}
	originTarget := u.EscapedPath()
	if originTarget == "" {
		originTarget = "/"
	}
	if u.RawQuery != "" {
		originTarget += "?" + u.RawQuery
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	upConn, err := r.transport.DialContext(ctx, "tcp", dialTarget)
	cancel()
	if err != nil {
		writeBadGateway(client)
		return false
	}
	defer upConn.Close()

	var buf bytes.Buffer
	buf.WriteString(method)
	buf.WriteByte(' ')
	buf.WriteString(originTarget)
	buf.WriteByte(' ')
	buf.WriteString(proto)
	buf.WriteString("\r\n")
	for _, h := range headers {
		if strings.EqualFold(h.Name, "Proxy-Authorization") || strings.EqualFold(h.Name, "Proxy-Connection") {
			continue
		}
		buf.WriteString(h.Name)
		buf.WriteString(": ")
		buf.WriteString(h.Value)
		buf.WriteString("\r\n")
	}
	buf.WriteString("\r\n")
	if len(body) > 0 {
		buf.Write(body)
	}
	if _, err := upConn.Write(buf.Bytes()); err != nil {
		writeBadGateway(client)
		return false
	}
	return r.relayHTTPResponse(client, br, upConn, method, clientClose)
}

func (r *Relay) forwardViaHTTPProxy(client net.Conn, br *bufio.Reader, method, target, proto string, headers []rawHeader, body []byte, clientClose bool) bool {
	var authHeader, authScheme string
	var authChal *authChallenge
	if hdr, ok := r.transport.auth.preemptiveHeader(r.transport.upstream, method, target); ok {
		authHeader = hdr
	}
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		upConn, err := r.transport.dialProxy(ctx)
		cancel()
		if err != nil {
			writeBadGateway(client)
			return false
		}

		var buf bytes.Buffer
		buf.WriteString(method)
		buf.WriteByte(' ')
		buf.WriteString(target)
		buf.WriteByte(' ')
		buf.WriteString(proto)
		buf.WriteString("\r\n")
		for _, h := range headers {
			if strings.EqualFold(h.Name, "Proxy-Authorization") {
				continue
			}
			buf.WriteString(h.Name)
			buf.WriteString(": ")
			buf.WriteString(h.Value)
			buf.WriteString("\r\n")
		}
		if authHeader != "" {
			buf.WriteString("Proxy-Authorization: ")
			buf.WriteString(authHeader)
			buf.WriteString("\r\n")
		}
		buf.WriteString("\r\n")
		if len(body) > 0 {
			buf.Write(body)
		}
		if _, err := upConn.Write(buf.Bytes()); err != nil {
			_ = upConn.Close()
			writeBadGateway(client)
			return false
		}

		upReader := bufio.NewReaderSize(upConn, 16*1024)
		resp, err := readRawHTTPResponse(upReader)
		if err != nil {
			_ = upConn.Close()
			writeBadGateway(client)
			return false
		}
		if resp.StatusCode == 407 {
			_ = drainBoundedResponse(upReader, resp, 64*1024)
			_ = upConn.Close()
			if attempt >= maxAttempts-1 {
				writeBadGateway(client)
				return false
			}
			r.transport.auth.clearDigest()
			hdr, scheme, ch, chalErr := r.transport.auth.respondChallenge(r.transport.upstream, resp.headerValues("Proxy-Authenticate"), method, target)
			if chalErr != nil {
				writeBadGateway(client)
				return false
			}
			authHeader, authScheme, authChal = hdr, scheme, ch
			continue
		}
		if authHeader != "" && authScheme != "" {
			r.transport.auth.markSuccess(authScheme, authChal)
		}
		if method == "GET" && resp.StatusCode == 200 {
			if strings.HasPrefix(authHeader, "Basic ") {
				r.captureHTTPVerified.Store(true)
			} else {
				r.captureHTTPUnverified.Store(true)
			}
		}
		defer upConn.Close()
		return r.writeAndFinishResponse(client, br, upReader, upConn, resp, method, clientClose)
	}
	writeBadGateway(client)
	return false
}

func (r *Relay) handleStreamingHTTP(client net.Conn, br *bufio.Reader, method, target, proto string, headers []rawHeader) bool {
	if r.transport.upstream.Endpoint.Scheme == "socks5" {
		u, err := url.Parse(target)
		if err != nil || u.Host == "" {
			writeBadRequest(client)
			return false
		}
		dialTarget := u.Host
		if u.Port() == "" {
			dialTarget = net.JoinHostPort(u.Hostname(), "80")
		}
		originTarget := u.EscapedPath()
		if originTarget == "" {
			originTarget = "/"
		}
		if u.RawQuery != "" {
			originTarget += "?" + u.RawQuery
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		upConn, err := r.transport.DialContext(ctx, "tcp", dialTarget)
		cancel()
		if err != nil {
			writeBadGateway(client)
			return false
		}
		defer upConn.Close()
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "%s %s %s\r\n", method, originTarget, proto)
		for _, h := range headers {
			if strings.EqualFold(h.Name, "Proxy-Authorization") || strings.EqualFold(h.Name, "Proxy-Connection") {
				continue
			}
			buf.WriteString(h.Name + ": " + h.Value + "\r\n")
		}
		buf.WriteString("\r\n")
		if _, err := upConn.Write(buf.Bytes()); err != nil {
			writeBadGateway(client)
			return false
		}
		spliceStreams(newBufferedConn(client, br), upConn)
		return false
	}
	// Large streaming uploads over HTTP/HTTPS proxy use preemptive auth when cached or fail closed.
	if method == "GET" {
		// Only the normal forwarding path can establish the proof.
		r.captureHTTPUnverified.Store(true)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	upConn, err := r.transport.dialProxy(ctx)
	cancel()
	if err != nil {
		writeBadGateway(client)
		return false
	}
	defer upConn.Close()
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s %s %s\r\n", method, target, proto)
	for _, h := range headers {
		if strings.EqualFold(h.Name, "Proxy-Authorization") {
			continue
		}
		buf.WriteString(h.Name + ": " + h.Value + "\r\n")
	}
	if hdr, ok := r.transport.auth.preemptiveHeader(r.transport.upstream, method, target); ok {
		buf.WriteString("Proxy-Authorization: " + hdr + "\r\n")
	}
	buf.WriteString("\r\n")
	if _, err := upConn.Write(buf.Bytes()); err != nil {
		writeBadGateway(client)
		return false
	}
	// Stream request body concurrently while filtering upstream responses through
	// relayHTTPResponse so an upstream 407 never leaks back to Chrome.
	copyDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(upConn, newBufferedConn(client, br))
		close(copyDone)
	}()
	keepOpen := r.relayHTTPResponse(client, br, upConn, method, true)
	_ = upConn.Close()
	if !keepOpen {
		_ = client.Close()
	}
	<-copyDone
	return false
}

func (r *Relay) relayHTTPResponse(client net.Conn, br *bufio.Reader, upConn net.Conn, method string, clientClose bool) bool {
	upReader := bufio.NewReaderSize(upConn, 16*1024)
	resp, err := readRawHTTPResponse(upReader)
	if err != nil {
		writeBadGateway(client)
		return false
	}
	return r.writeAndFinishResponse(client, br, upReader, upConn, resp, method, clientClose)
}

func (r *Relay) writeAndFinishResponse(client net.Conn, clientReader, upReader *bufio.Reader, upConn net.Conn, resp *rawHTTPResponse, method string, clientClose bool) bool {
	// Never relay an upstream 407 Proxy Authentication Required back to Chrome.
	if resp.StatusCode == 407 {
		writeBadGateway(client)
		return false
	}
	// Unexpected proxy-auth material on a delivered response can reappear in
	// another response or URL. Record the uncertainty without keeping its value.
	if len(resp.headerValues("Proxy-Authenticate")) != 0 || len(resp.headerValues("Proxy-Authentication-Info")) != 0 {
		r.transport.captureOpaqueProxyAuth.Store(true)
	}
	var out bytes.Buffer
	out.WriteString(resp.StatusLine)
	out.WriteString("\r\n")
	for _, h := range resp.Headers {
		if strings.EqualFold(h.Name, "Proxy-Authenticate") {
			continue
		}
		out.WriteString(h.Name)
		out.WriteString(": ")
		out.WriteString(h.Value)
		out.WriteString("\r\n")
	}
	out.WriteString("\r\n")
	if _, err := client.Write(out.Bytes()); err != nil {
		return false
	}

	if resp.StatusCode == 101 {
		spliceStreams(newBufferedConn(client, clientReader), newBufferedConn(upConn, upReader))
		return false
	}
	if strings.EqualFold(method, "HEAD") || resp.StatusCode == 204 || resp.StatusCode == 304 || (resp.StatusCode >= 100 && resp.StatusCode < 200) {
		return !clientClose && !hasConnectionClose(resp.Headers)
	}
	if isChunkedHeaders(resp.Headers) {
		if err := copyChunked(client, upReader); err != nil {
			return false
		}
		return !clientClose && !hasConnectionClose(resp.Headers)
	}
	if clStr := firstHeaderValue(resp.Headers, "Content-Length"); clStr != "" {
		cl, err := strconv.ParseInt(strings.TrimSpace(clStr), 10, 64)
		if err != nil || cl < 0 {
			return false
		}
		if _, err := io.CopyN(client, upReader, cl); err != nil {
			return false
		}
		return !clientClose && !hasConnectionClose(resp.Headers)
	}
	_, _ = io.Copy(client, upReader)
	return false
}

func parseRequestLine(line string) (method, target, proto string, ok bool) {
	p1 := strings.IndexByte(line, ' ')
	p2 := strings.LastIndexByte(line, ' ')
	if p1 <= 0 || p2 <= p1+1 {
		return "", "", "", false
	}
	method = line[:p1]
	target = line[p1+1 : p2]
	proto = line[p2+1:]
	if !strings.HasPrefix(proto, "HTTP/1.") {
		return "", "", "", false
	}
	return method, target, proto, true
}

func firstHeaderValue(headers []rawHeader, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func isChunkedHeaders(headers []rawHeader) bool {
	return strings.Contains(strings.ToLower(firstHeaderValue(headers, "Transfer-Encoding")), "chunked")
}

func hasConnectionClose(headers []rawHeader) bool {
	return strings.Contains(strings.ToLower(firstHeaderValue(headers, "Connection")), "close") ||
		strings.Contains(strings.ToLower(firstHeaderValue(headers, "Proxy-Connection")), "close")
}

func copyChunked(dst io.Writer, src *bufio.Reader) error {
	for {
		line, err := src.ReadString('\n')
		if len(line) > 0 {
			if _, wErr := io.WriteString(dst, line); wErr != nil {
				return wErr
			}
		}
		if err != nil {
			return err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		sizePart, _, _ := strings.Cut(trimmed, ";")
		n, pErr := strconv.ParseInt(strings.TrimSpace(sizePart), 16, 64)
		if pErr != nil || n < 0 {
			return errors.New("invalid chunk size")
		}
		if n == 0 {
			for {
				trLine, trErr := src.ReadString('\n')
				if len(trLine) > 0 {
					if _, wErr := io.WriteString(dst, trLine); wErr != nil {
						return wErr
					}
				}
				if trErr != nil {
					return trErr
				}
				if strings.TrimRight(trLine, "\r\n") == "" {
					return nil
				}
			}
		}
		if _, err := io.CopyN(dst, src, n+2); err != nil {
			return err
		}
	}
}

func spliceStreams(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	copySide := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go copySide(a, b)
	go copySide(b, a)
	wg.Wait()
}

func writeBadRequest(c net.Conn) {
	_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
}

func writeBadGateway(c net.Conn) {
	_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
}
