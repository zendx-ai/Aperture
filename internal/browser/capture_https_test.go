package browser

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

// Only this test's TLS listener is reachable through the disposable proxy.
// No communication with a system proxy, real service or saved profile.
func TestRealPublicCaptureOverAuthenticatedTunnel(t *testing.T) {
	requireNativeChrome(t)
	const htmlPage = "<!doctype html><link rel=icon href=data:,><h1>Public tunnel document</h1>"
	const user, pass = "fixture-relay-username", "fixture-relay-password"
	var forwarded sync.Map
	var visits, direct, challenges atomic.Int32
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := forwarded.Load(r.RemoteAddr); !ok || r.Header.Get("Proxy-Authorization") != "" {
			direct.Add(1)
			http.Error(w, "unexpected route", http.StatusForbidden)
			return
		}
		visits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=90")
		if r.URL.Path == "/private" {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		io.WriteString(w, htmlPage)
	}))
	t.Cleanup(site.Close)
	address := site.Listener.Addr().String()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != address {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass)) {
			challenges.Add(1)
			w.Header().Set("Proxy-Authenticate", "Basic realm=\"loopback\"")
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		upstream, err := net.DialTimeout("tcp", address, 2*time.Second)
		if err != nil {
			http.Error(w, "unavailable", 502)
			return
		}
		defer upstream.Close()
		forwarded.Store(upstream.LocalAddr().String(), true)
		defer forwarded.Delete(upstream.LocalAddr().String())
		client, b, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		if _, err = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		go func() { io.Copy(upstream, b); upstream.Close() }()
		io.Copy(client, upstream)
	}))
	t.Cleanup(proxy.Close)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	const id = "capture-https"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{ID: "capture-https-profile", Engine: "chromium", StartURL: "about:blank", Viewport: domain.Viewport{Width: 1280, Height: 720}}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{site.URL}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents"}
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL, Username: user, Password: pass}
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	// The sole eligible destination uses httptest's self-signed certificate.
	if err = (proto.SecuritySetIgnoreCertificateErrors{Ignore: true}).Call(s.browser.Context(ctx)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/public", "/private"} {
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: site.URL + path}); err != nil {
			t.Fatal(err)
		}
		waitForCaptureDiagnostic(t, ctx, r, id, site.URL+path)
	}
	before := visits.Load()
	got, err := r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if before != 2 || direct.Load() != 0 || challenges.Load() < 1 || before != visits.Load() {
		t.Fatalf("unverified tunnel or extra fetch: %d before / %d after, %d direct, %d challenges", before, visits.Load(), direct.Load(), challenges.Load())
	}
	var public, private domain.CaptureRecord
	for _, record := range got.Records {
		if strings.HasSuffix(record.URL, "/public") {
			public = record
		}
		if strings.HasSuffix(record.URL, "/private") {
			private = record
		}
	}
	if public.State != "complete" || len(got.Bodies) != 1 || string(got.Bodies[public.SHA256]) != htmlPage || private.State == "complete" {
		t.Fatalf("public: %q (%s), private: %q (%s), %d eligible bodies", public.State, public.Reason, private.State, private.Reason, len(got.Bodies))
	}
}
