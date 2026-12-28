package proxyrelay

import (
	"bufio"
	"crypto/md5"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
)

func testUpstreamServer(t *testing.T, handler func(net.Conn)) domain.ProxyEndpoint {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handler(c)
		}
	}()
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return domain.ProxyEndpoint{Scheme: "http", Host: host, Port: port}
}

func TestRelayHTTPBasicAndHeaderPreservation(t *testing.T) {
	// Target HTTP server capturing raw header lines verbatim.
	var mu sync.Mutex
	var seenHeaders string
	targetLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer targetLn.Close()
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				var raw strings.Builder
				for {
					line, err := br.ReadString('\n')
					raw.WriteString(line)
					if err != nil || strings.TrimSpace(line) == "" {
						break
					}
				}
				mu.Lock()
				seenHeaders = raw.String()
				mu.Unlock()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
			}(c)
		}
	}()

	var challengeCount int
	ep := testUpstreamServer(t, func(c net.Conn) {
		defer c.Close()
		br := bufio.NewReader(c)
		reqLine, err := readCRLFLine(br, 8192)
		if err != nil {
			return
		}
		hdrs, err := readRawHeaders(br, false)
		if err != nil {
			return
		}
		auth := firstHeaderValue(hdrs, "Proxy-Authorization")
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("u1:p1"))
		if auth != want {
			mu.Lock()
			challengeCount++
			mu.Unlock()
			_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"test\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		_, targetURL, _, _ := parseRequestLine(reqLine)
		if strings.EqualFold(strings.Fields(reqLine)[0], "CONNECT") {
			tc, err := net.Dial("tcp", targetURL)
			if err != nil {
				return
			}
			defer tc.Close()
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
			spliceStreams(newBufferedConn(c, br), tc)
			return
		}
		// Real upstream HTTP proxy strips Proxy-Authorization before forwarding to origin.
		tc, err := net.Dial("tcp", targetLn.Addr().String())
		if err != nil {
			return
		}
		defer tc.Close()
		_, _ = io.WriteString(tc, reqLine+"\r\n")
		for _, h := range hdrs {
			if strings.EqualFold(h.Name, "Proxy-Authorization") {
				continue
			}
			_, _ = io.WriteString(tc, h.Name+": "+h.Value+"\r\n")
		}
		_, _ = io.WriteString(tc, "\r\n")
		spliceStreams(newBufferedConn(c, br), tc)
	})

	relay, err := Start(Upstream{Endpoint: ep, Username: "u1", Password: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	// Send raw request via relay preserving mixed-case header & absent Go-injected headers.
	conn, err := net.Dial("tcp", strings.TrimPrefix(relay.Addr(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "GET http://"+targetLn.Addr().String()+"/test HTTP/1.1\r\nHost: "+targetLn.Addr().String()+"\r\nX-MiXeD-CaSe: keep-exact\r\nConnection: close\r\n\r\n")
	bodyBytes, err := io.ReadAll(conn)
	if err != nil || !strings.HasSuffix(string(bodyBytes), "\r\n\r\nok") {
		t.Fatalf("unexpected plain HTTP relay response: %q err=%v", string(bodyBytes), err)
	}
	mu.Lock()
	gotHeaders := seenHeaders
	chals := challengeCount
	mu.Unlock()
	if chals != 1 {
		t.Fatalf("expected initial 407 challenge before sending Basic credentials, got %d", chals)
	}
	if !strings.Contains(gotHeaders, "X-MiXeD-CaSe: keep-exact") || strings.Contains(gotHeaders, "Accept-Encoding: gzip") || strings.Contains(gotHeaders, "Proxy-Authorization") {
		t.Fatalf("relay altered or leaked headers:\n%s", gotHeaders)
	}

	// Verify CONNECT tunnel also works and wrong credentials never forward 407.
	trConn, err := relay.transport.DialContext(t.Context(), "tcp", targetLn.Addr().String())
	if err != nil {
		t.Fatalf("CONNECT failed: %v", err)
	}
	_, _ = io.WriteString(trConn, "GET /tunnel HTTP/1.1\r\nHost: "+targetLn.Addr().String()+"\r\nConnection: close\r\n\r\n")
	respBytes, _ := io.ReadAll(trConn)
	_ = trConn.Close()
	if !strings.Contains(string(respBytes), "\r\n\r\nok") {
		t.Fatalf("unexpected CONNECT response: %q", string(respBytes))
	}

	badRelay, err := Start(Upstream{Endpoint: ep, Username: "u1", Password: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	defer badRelay.Close()
	badConn, _ := net.Dial("tcp", strings.TrimPrefix(badRelay.Addr(), "http://"))
	defer badConn.Close()
	_, _ = io.WriteString(badConn, "CONNECT "+targetLn.Addr().String()+" HTTP/1.1\r\nHost: "+targetLn.Addr().String()+"\r\n\r\n")
	badResp, _ := io.ReadAll(badConn)
	if !strings.HasPrefix(string(badResp), "HTTP/1.1 502 ") || strings.Contains(string(badResp), "407") || strings.Contains(string(badResp), "Proxy-Authenticate") {
		t.Fatalf("wrong credentials did not fail cleanly with 502: %q", string(badResp))
	}

	// Reject header line folding (obs-fold) and conflicting Content-Length + Transfer-Encoding.
	for _, malformed := range []string{
		"GET http://" + targetLn.Addr().String() + "/ HTTP/1.1\r\nHost: x\r\n folded\r\n\r\n",
		"POST http://" + targetLn.Addr().String() + "/ HTTP/1.1\r\nHost: x\r\nContent-Length: 1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n",
	} {
		mc, _ := net.Dial("tcp", strings.TrimPrefix(relay.Addr(), "http://"))
		_, _ = io.WriteString(mc, malformed)
		mr, _ := io.ReadAll(mc)
		_ = mc.Close()
		if !strings.HasPrefix(string(mr), "HTTP/1.1 400 ") {
			t.Fatalf("expected 400 for malformed request %q, got %q", malformed, string(mr))
		}
	}
}

func TestUnsupportedChallengeDoesNotEnterLogs(t *testing.T) {
	for _, scheme := range []string{"fixture-private", "Digest(fixture-private)"} {
		err := &AuthUnsupportedError{Scheme: scheme}
		if strings.Contains(err.Error(), "fixture-private") || strings.Contains(err.MessageValue(), "fixture-private") {
			t.Error("untrusted challenge text entered a loggable or public error")
		}
	}
}

func TestRelayCaptureProofIsMonotonic(t *testing.T) {
	const user, password = "synthetic-relay-user", "synthetic-relay-password"
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	for _, scenario := range []struct {
		name, unverifiedPath string
		basicFirst, known    bool
		status               int
	}{
		{"unauthenticated HTTP", "/unverified", false, true, http.StatusOK},
		{"hidden upstream challenge", "/challenge", true, false, http.StatusOK},
		{"dynamic CONNECT auth", "/dynamic", true, false, http.StatusBadGateway},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				auth := req.Header.Get("Proxy-Authorization")
				if req.Method == http.MethodConnect {
					w.Header().Set("Proxy-Authenticate", `Digest realm="synthetic", nonce="synthetic", algorithm=SHA-256, qop="auth"`)
					w.WriteHeader(http.StatusProxyAuthRequired)
					return
				}
				if req.URL.Path != "/unverified" && auth != basic {
					w.Header().Set("Proxy-Authenticate", `Basic realm="synthetic"`)
					w.WriteHeader(http.StatusProxyAuthRequired)
					return
				}
				if req.URL.Path == "/challenge" {
					w.Header()["Proxy-Authenticate"] = []string{""}
				}
				io.WriteString(w, "synthetic response")
			}))
			defer proxy.Close()
			endpoint, err := domain.ParseProxyServer(proxy.URL)
			if err != nil {
				t.Fatal(err)
			}
			relay, err := Start(Upstream{Endpoint: endpoint, Username: user, Password: password})
			if err != nil {
				t.Fatal(err)
			}
			defer relay.Close()
			relayAddr, err := url.Parse(relay.Addr())
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{Proxy: http.ProxyURL(relayAddr), ResponseHeaderTimeout: 5 * time.Second}
			defer transport.CloseIdleConnections()
			request := func(path string, status int) {
				t.Helper()
				if path == "/dynamic" {
					conn, err := net.DialTimeout("tcp", relayAddr.Host, 5*time.Second)
					if err != nil {
						t.Fatal(err)
					}
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
					_, _ = io.WriteString(conn, "CONNECT 127.0.0.1:1 HTTP/1.1\r\nHost: 127.0.0.1:1\r\n\r\n")
					response, err := readRawHTTPResponse(bufio.NewReader(conn))
					if err != nil || response.StatusCode != status {
						t.Fatalf("expected CONNECT refusal with status %d, error %v", status, err)
					}
					return
				}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:1"+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := transport.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
				if res.StatusCode != status {
					t.Fatalf("unexpected response status %d, want %d", res.StatusCode, status)
				}
			}
			if scenario.basicFirst {
				request("/basic", http.StatusOK)
				if state := relay.CaptureState(); !state.KnownAuthMaterial || !state.HTTP || state.HTTPS {
					t.Fatal("verified Basic relay should allow capture proof")
				}
			}
			request(scenario.unverifiedPath, scenario.status)
			request("/basic", http.StatusOK)
			if state := relay.CaptureState(); state.KnownAuthMaterial != scenario.known || state.HTTP || state.HTTPS {
				t.Fatalf("unexpected relay capture proof: known material %v, verified %v", state.KnownAuthMaterial, state.HTTP)
			}
		})
	}
}

func TestRelayDigestSHA256AndUnsupportedNTLM(t *testing.T) {
	targetLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer targetLn.Close()
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 6\r\n\r\ndigest")
			_ = c.Close()
		}
	}()

	const realm = "ap-realm"
	const nonce1 = "nonce-one"
	const nonce2 = "nonce-two"
	const user = "dig-u"
	const pass = "dig-p"

	var attempts int
	ep := testUpstreamServer(t, func(c net.Conn) {
		defer c.Close()
		br := bufio.NewReader(c)
		reqLine, err := readCRLFLine(br, 8192)
		if err != nil {
			return
		}
		hdrs, err := readRawHeaders(br, false)
		if err != nil {
			return
		}
		auth := firstHeaderValue(hdrs, "Proxy-Authorization")
		if auth == "" {
			attempts++
			_, _ = io.WriteString(c, fmt.Sprintf("HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: NTLM, Digest realm=%q, nonce=%q, algorithm=SHA-256, qop=\"auth\", opaque=\"op1\"\r\nContent-Length: 0\r\n\r\n", realm, nonce1))
			return
		}
		params := parseAuthParams(strings.TrimPrefix(auth, "Digest "))
		if params["nonce"] == nonce1 && attempts == 1 {
			attempts++
			_, _ = io.WriteString(c, fmt.Sprintf("HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Digest realm=%q, nonce=%q, algorithm=SHA-256, qop=\"auth\", stale=true, opaque=\"op2\"\r\nContent-Length: 0\r\n\r\n", realm, nonce2))
			return
		}
		// Verify Digest SHA-256 calculation.
		shaHex := func(s string) string {
			h := sha256.Sum256([]byte(s))
			return hex.EncodeToString(h[:])
		}
		_ = md5.New
		ha1 := shaHex(user + ":" + realm + ":" + pass)
		ha2 := shaHex("CONNECT:" + targetLn.Addr().String())
		wantResp := shaHex(ha1 + ":" + nonce2 + ":" + params["nc"] + ":" + params["cnonce"] + ":auth:" + ha2)
		if params["response"] != wantResp || params["opaque"] != "op2" {
			_, _ = io.WriteString(c, "HTTP/1.1 407 Invalid\r\nProxy-Authenticate: Basic\r\n\r\n")
			return
		}
		tc, _ := net.Dial("tcp", targetLn.Addr().String())
		defer tc.Close()
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = reqLine
		spliceStreams(newBufferedConn(c, br), tc)
	})

	tr := NewTransport(Upstream{Endpoint: ep, Username: user, Password: pass})
	conn, err := tr.DialContext(t.Context(), "tcp", targetLn.Addr().String())
	if err != nil {
		t.Fatalf("Digest SHA-256 + stale retry failed: %v", err)
	}
	got, _ := io.ReadAll(conn)
	_ = conn.Close()
	if !strings.HasSuffix(string(got), "digest") {
		t.Fatalf("unexpected Digest response: %q", string(got))
	}

	// NTLM-only proxy must return proxy_auth_unsupported naming NTLM.
	ntlmEP := testUpstreamServer(t, func(c net.Conn) {
		defer c.Close()
		br := bufio.NewReader(c)
		_, _ = readCRLFLine(br, 8192)
		_, _ = readRawHeaders(br, false)
		_, _ = io.WriteString(c, "HTTP/1.1 407 Required\r\nProxy-Authenticate: NTLM\r\nContent-Length: 0\r\n\r\n")
	})
	ntlmTr := NewTransport(Upstream{Endpoint: ntlmEP, Username: "u", Password: "p"})
	_, err = ntlmTr.DialContext(t.Context(), "tcp", targetLn.Addr().String())
	var unsup *AuthUnsupportedError
	if !errors.As(err, &unsup) || !strings.Contains(unsup.Error(), "NTLM") {
		t.Fatalf("expected AuthUnsupportedError naming NTLM, got %v", err)
	}
}

func TestRelayHTTPSUpstreamVerifiedAndSOCKS5RemoteDNSAndWebSocket(t *testing.T) {
	// Create a verified self-signed TLS listener via httptest's generated cert/TLSConfig.
	httpsProxySrv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	httpsProxySrv.StartTLS()
	tlsPair := httpsProxySrv.TLS.Certificates[0]
	caPool := x509.NewCertPool()
	leaf, _ := x509.ParseCertificate(tlsPair.Certificate[0])
	caPool.AddCert(leaf)
	httpsProxySrv.Close()

	tlsLn, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{tlsPair}})
	if err != nil {
		t.Fatal(err)
	}
	defer tlsLn.Close()
	go func() {
		for {
			c, err := tlsLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				_, _ = readCRLFLine(br, 8192)
				_, _ = readRawHeaders(br, false)
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\nhello-https")
			}(c)
		}
	}()
	h, portStr, _ := net.SplitHostPort(tlsLn.Addr().String())
	pNum, _ := strconv.Atoi(portStr)
	httpsEP := domain.ProxyEndpoint{Scheme: "https", Host: h, Port: pNum}

	// Untrusted CA must fail TLS verification, trusted CA must succeed.
	badTLS := NewTransport(Upstream{Endpoint: httpsEP})
	if _, err := badTLS.DialContext(t.Context(), "tcp", "example.test:443"); err == nil {
		t.Fatal("expected untrusted HTTPS proxy TLS cert to fail")
	}
	goodTLS := NewTransport(Upstream{Endpoint: httpsEP, TLSConfig: &tls.Config{RootCAs: caPool, ServerName: h}})
	c, err := goodTLS.DialContext(t.Context(), "tcp", "example.test:443")
	if err != nil {
		t.Fatalf("trusted HTTPS proxy failed: %v", err)
	}
	out, _ := io.ReadAll(c)
	_ = c.Close()
	if string(out) != "hello-https" {
		t.Fatalf("unexpected HTTPS tunnel output: %q", string(out))
	}

	// SOCKS5 with auth + remote DNS domain check + WebSocket 101 splice.
	var sawDomain string
	socksLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()
	go func() {
		for {
			conn, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(sc net.Conn) {
				defer sc.Close()
				var hello [3]byte
				if _, err := io.ReadFull(sc, hello[:]); err != nil || hello[2] != 0x02 {
					return
				}
				_, _ = sc.Write([]byte{0x05, 0x02})
				var ah [2]byte
				if _, err := io.ReadFull(sc, ah[:]); err != nil {
					return
				}
				ub := make([]byte, ah[1])
				_, _ = io.ReadFull(sc, ub)
				var pl [1]byte
				_, _ = io.ReadFull(sc, pl[:])
				pb := make([]byte, pl[0])
				_, _ = io.ReadFull(sc, pb)
				if string(ub) != "suser" || string(pb) != "spass" {
					_, _ = sc.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = sc.Write([]byte{0x01, 0x00})
				var ch [5]byte
				if _, err := io.ReadFull(sc, ch[:]); err != nil || ch[3] != 0x03 {
					return
				}
				dom := make([]byte, ch[4])
				_, _ = io.ReadFull(sc, dom)
				var portBuf [2]byte
				_, _ = io.ReadFull(sc, portBuf[:])
				sawDomain = string(dom)
				_, _ = sc.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 80})

				// Serve a WebSocket 101 upgrade echo over this SOCKS5 tunnel.
				br := bufio.NewReader(sc)
				for {
					l, err := br.ReadString('\n')
					if err != nil || strings.TrimSpace(l) == "" {
						break
					}
				}
				_, _ = io.WriteString(sc, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
				buf := make([]byte, 4)
				if _, err := io.ReadFull(br, buf); err == nil {
					_, _ = sc.Write([]byte("pong"))
				}
			}(conn)
		}
	}()
	sh, spStr, _ := net.SplitHostPort(socksLn.Addr().String())
	sPort, _ := strconv.Atoi(spStr)
	socksRelay, err := Start(Upstream{
		Endpoint: domain.ProxyEndpoint{Scheme: "socks5", Host: sh, Port: sPort},
		Username: "suser",
		Password: "spass",
	})
	if err != nil {
		t.Fatal(err)
	}
	rc, err := net.Dial("tcp", strings.TrimPrefix(socksRelay.Addr(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(rc, "GET http://remote-dns.invalid/ws HTTP/1.1\r\nHost: remote-dns.invalid\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	rb := bufio.NewReader(rc)
	resp, err := readRawHTTPResponse(rb)
	if err != nil || resp.StatusCode != 101 {
		t.Fatalf("WebSocket over SOCKS5 relay failed: %+v err=%v", resp, err)
	}
	_, _ = io.WriteString(rc, "ping")
	pong := make([]byte, 4)
	if _, err := io.ReadFull(rb, pong); err != nil || string(pong) != "pong" {
		t.Fatalf("WebSocket splice failed: %q err=%v", string(pong), err)
	}
	_ = rc.Close()
	if sawDomain != "remote-dns.invalid" {
		t.Fatalf("SOCKS5 remote DNS not used, saw %q", sawDomain)
	}
	_ = socksRelay.Close()
	if _, err := net.Dial("tcp", strings.TrimPrefix(socksRelay.Addr(), "http://")); err == nil {
		t.Fatal("relay listener stayed open after Close")
	}
}

func TestSOCKS5RejectsUnrequestedAuthBypassAndBadAuthVersion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply func(net.Conn)
	}{
		{
			name: "downgrade_to_no_auth",
			reply: func(c net.Conn) {
				var g [3]byte
				_, _ = io.ReadFull(c, g[:])
				_, _ = c.Write([]byte{0x05, 0x00})
			},
		},
		{
			name: "invalid_subnegotiation_version",
			reply: func(c net.Conn) {
				var g [3]byte
				_, _ = io.ReadFull(c, g[:])
				_, _ = c.Write([]byte{0x05, 0x02})
				hdr := make([]byte, 2)
				_, _ = io.ReadFull(c, hdr)
				rest := make([]byte, int(hdr[1])+1)
				_, _ = io.ReadFull(c, rest)
				pw := make([]byte, int(rest[len(rest)-1]))
				_, _ = io.ReadFull(c, pw)
				_, _ = c.Write([]byte{0x02, 0x00})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					go func(conn net.Conn) {
						defer conn.Close()
						tc.reply(conn)
					}(c)
				}
			}()
			h, pStr, _ := net.SplitHostPort(ln.Addr().String())
			p, _ := strconv.Atoi(pStr)
			tr := NewTransport(Upstream{Endpoint: domain.ProxyEndpoint{Scheme: "socks5", Host: h, Port: p}, Username: "u", Password: "p"})
			conn, err := tr.dialSOCKS5(t.Context(), "example.com", 80)
			if err == nil {
				_ = conn.Close()
				t.Fatalf("expected error for %s, got open tunnel", tc.name)
			}
		})
	}
}
