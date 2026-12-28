package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

func TestCaptureCorrelatesEarlyExtraInfoOnlyOnOriginalTarget(t *testing.T) {
	d := (&running{}).diagnosticsLocked()
	req := proto.NetworkRequestWillBeSent{
		RequestID: "request", LoaderID: "loader", FrameID: "frame",
		Request: &proto.NetworkRequest{URL: "https://public.test/fixture", Method: "GET"},
	}
	key := captureRequestKey{"target-a", req.RequestID}
	actualReq := captureRequestExtra(proto.NetworkRequestWillBeSentExtraInfo{
		AssociatedCookies: []*proto.NetworkAssociatedCookie{},
		Headers:           proto.NetworkHeaders{"Sec-Fetch-Mode": gson.New("cors")},
	})
	headers := proto.NetworkHeaders{"Content-Type": gson.New("application/json"), "Cache-Control": gson.New("public")}
	actualRes := captureResponseHeaders(headers)
	actualRes.ResponseSeen = true
	d.captureExtra("page", key, actualReq)
	d.captureExtra("page", key, actualRes)

	makeRow := func(target proto.TargetSessionID) domain.DiagnosticEntry {
		row := domain.DiagnosticEntry{RequestID: string(req.RequestID), PageID: "page", Frame: string(req.FrameID), URL: req.Request.URL,
			File: domain.FileEvidence{Capture: d.captureStart("page", target, req)}}
		d.captureResponse(&row, proto.NetworkResponseReceived{
			RequestID: req.RequestID, LoaderID: req.LoaderID, FrameID: req.FrameID, HasExtraInfo: true,
			Response: &proto.NetworkResponse{URL: req.Request.URL, Status: 200, MIMEType: "application/json", Headers: headers},
		})
		return row
	}
	wrong := makeRow("target-b")
	d.append(wrong, true)
	right := makeRow(key.target)
	d.append(right, true)
	if publicCaptureResponse(wrong.File.Capture, "fetch") || !publicCaptureResponse(right.File.Capture, "fetch") {
		t.Fatalf("correlation must use the original target: wrong=%+v right=%+v", wrong.File.Capture, right.File.Capture)
	}
	d.captureExtra("page", key, actualReq)
	if publicCaptureResponse(right.File.Capture, "fetch") {
		t.Fatal("duplicate ExtraInfo made ambiguous credential evidence eligible")
	}
}

func TestCaptureRequestAndResponseProofRejectAmbiguity(t *testing.T) {
	anonymous := proto.NetworkRequestWillBeSentExtraInfo{
		AssociatedCookies: []*proto.NetworkAssociatedCookie{},
		Headers:           proto.NetworkHeaders{"Sec-Fetch-Mode": gson.New("cors")},
	}
	if !captureRequestExtra(anonymous).RequestPublic {
		t.Fatal("fixture actual request should supply positive anonymous evidence")
	}
	missing := anonymous
	missing.AssociatedCookies = nil
	cookie := anonymous
	cookie.AssociatedCookies = []*proto.NetworkAssociatedCookie{{}}
	partitioned := anonymous
	partitioned.SiteHasCookieInOtherPartition = true
	opaque := anonymous
	opaque.Headers = proto.NetworkHeaders{"Sec-Fetch-Mode": gson.New("no-cors"), "Sec-Fetch-Site": gson.New("same-site")}
	credential := anonymous
	credential.Headers = proto.NetworkHeaders{"Sec-Fetch-Mode": gson.New("cors"), "X-API-Key": gson.New("api-fixture")}
	proxyAuth := anonymous
	proxyAuth.Headers = proto.NetworkHeaders{"Sec-Fetch-Mode": gson.New("cors"), "Proxy-Authorization": gson.New("Basic synthetic-browser-proxy-header")}
	for _, req := range []proto.NetworkRequestWillBeSentExtraInfo{missing, cookie, partitioned, opaque, credential, proxyAuth} {
		if captureRequestExtra(req).RequestPublic {
			t.Fatal("insufficient actual network evidence allowed a body read")
		}
	}
	for _, raw := range []string{
		"private, public", "public, no-store", "x=\"a, public, b\"", "public=bad", "public, public", "max-age=30",
	} {
		if explicitlyPublicCacheControl(raw) {
			t.Errorf("ambiguous or nonpublic Cache-Control accepted %q", raw)
		}
	}
}

func TestCaptureBodyRepresentationAndSize(t *testing.T) {
	for _, test := range []struct {
		reply, representation, state string
		delivered, limit             int64
	}{
		{`{"body":"AAEC","base64Encoded":true}`, "bytes", "", 3, 3},
		{`{"body":"xyz","base64Encoded":false}`, "decoded_text", "", 3, 3},
		{`{"body":"AC==","base64Encoded":true}`, "", "body_unavailable", 1, 3},
		{`{"body":"AAEC","base64Encoded":true}`, "", "body_unavailable", 4, 4},
		{`{"body":"","base64Encoded":false}`, "", "body_unavailable", 1, 3},
		{`{"base64Encoded":false}`, "", "body_unavailable", 0, 3},
		{`{"body":"xyz","base64Encoded":false}`, "", "truncated", 3, 2},
		{strings.Repeat(" ", 5000), "", "truncated", 1, 3},
	} {
		_, representation, state, reason := captureBytes([]byte(test.reply), test.delivered, test.limit)
		if representation != test.representation || state != test.state || (state != "" && reason == "") {
			t.Errorf("captureBytes(%q, %d, %d) produced %q, %q, %q", domain.DiagnosticTextLimit(test.reply, 60),
				test.delivered, test.limit, representation, state, reason)
		}
	}
}

func TestCaptureAddressRejectsEncodedUnsafePaths(t *testing.T) {
	redactor := domain.NewDiagnosticRedactor("sample-private-value")
	for _, path := range []string{"/x%00y", "/%FF", "/%5Bredacted%5D", "/sample%2Dprivate-value", "/fixture?query", "/fixture#fragment"} {
		if address, ok := captureAddress("https://public.test"+path, redactor, false); ok {
			t.Errorf("unsafe path retained: %q", address)
		}
	}
	if address, ok := captureAddress("https://public.test:443/public", redactor, false); !ok || address != "https://public.test/public" {
		t.Fatalf("canonical approved address: %q, %v", address, ok)
	}
}

func TestCaptureProxyAddressRejectsWrappedCredential(t *testing.T) {
	const password = "synthetic-proxy-password"
	redactor := domain.NewDiagnosticRedactor(domain.AppendCaptureProxySecrets(nil, &domain.RuntimeProxy{
		Server: "http://127.0.0.1:9000", Username: "synthetic-user", Password: password,
	})...)
	reflected := base64.RawURLEncoding.EncodeToString([]byte("reflected " + password + " fragment"))
	for _, path := range []string{"/nested/" + reflected, "/synthetic%252Dproxy%252Dpassword", "/%26%23x73%3Bynthetic-proxy-password"} {
		if _, ok := captureAddress("http://127.0.0.1:8000"+path, redactor, true); ok {
			t.Error("a reflected proxy credential made it into the capture address")
		}
	}
}

func TestCaptureNamesProxyCredentialExclusion(t *testing.T) {
	s := &running{input: domain.RuntimeLaunch{Proxy: &domain.RuntimeProxy{Username: "fixture-user"}}}
	record := domain.CaptureRecord{Resource: "document", MIMEType: "text/html", URL: "https://public.test/"}
	policy := &domain.CapturePolicy{Enabled: true, CaptureBodies: "all"}
	entry := domain.DiagnosticEntry{File: domain.FileEvidence{Capture: &domain.FileCaptureEvidence{}}}
	s.captureBody(t.Context(), policy, entry, nil, &record, nil)
	if record.State != "skipped_by_policy" || record.Reason != "proxy_credentials" || record.SHA256 != "" {
		t.Fatalf("proxy exclusion: %+v", record)
	}
}

func TestCaptureSuppressesPreviouslySelectedContentOnSecretRegistration(t *testing.T) {
	const id = "capture-redaction-fence"
	s := &running{input: domain.RuntimeLaunch{Capture: &domain.CapturePolicy{Enabled: true}}}
	r := &Runtime{sessions: map[string]*running{id: s}}
	result := &domain.ResponseEvidence{
		Records: []domain.CaptureRecord{{URL: "https://public.test/example-marker"}},
		Bodies:  map[string][]byte{"test-key": []byte("example-marker")},
	}
	r.RememberDiagnosticSecrets(id, "example-marker")
	s.finishCapture(result, 0)
	if len(result.Records) != 0 || len(result.Bodies) != 0 || !result.Truncated {
		t.Fatalf("race with secret registration: %+v", result)
	}
}

type captureBlockedTransport struct {
	started chan [3]string
	release chan struct{}
}

func (f *captureBlockedTransport) Call(_ context.Context, target, method string, params any) ([]byte, error) {
	request, _ := params.(proto.NetworkGetResponseBody)
	f.started <- [3]string{target, method, string(request.RequestID)}
	<-f.release
	return nil, context.Canceled
}

func (f *captureBlockedTransport) Event() <-chan *cdp.Event { return nil }

func TestCaptureCancellationBoundsStalledTransport(t *testing.T) {
	transport := &captureBlockedTransport{started: make(chan [3]string, 2), release: make(chan struct{})}
	defer close(transport.release)
	s := &running{browser: rod.New().Client(transport)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := s.captureCDPBody(ctx, "original-target", "original-request")
		result <- err
	}()
	select {
	case call := <-transport.started:
		if call != [3]string{"original-target", "Network.getResponseBody", "original-request"} {
			t.Fatalf("unexpected CDP request: %v", call)
		}
	case <-time.After(time.Second):
		t.Fatal("the original CDP read never began")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled read returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("a stalled transport write blocked cancellation")
	}
	if _, err := s.captureCDPBody(t.Context(), "other-target", "other-request"); err == nil {
		t.Fatal("a second read was allowed while the transport was blocked")
	}
	select {
	case call := <-transport.started:
		t.Fatalf("unexpected second CDP request: %v", call)
	default:
	}
}

func TestProxyDiagnosticAddressesGuardReflectedCredentials(t *testing.T) {
	const id = "proxy-redaction"
	const secret = "fictional-proxy-key"
	s := &running{input: domain.RuntimeLaunch{Proxy: &domain.RuntimeProxy{Server: "http://proxy.test:8123", Username: "fictional-user", Password: secret}}}
	runtime := &Runtime{sessions: map[string]*running{id: s}}
	d := s.diagnosticsLocked()
	hidden := "https://example.test/encoded/" + base64.RawURLEncoding.EncodeToString([]byte("value="+secret))
	plain := "https://example.test/caf%C3%A9/%E8%8C%B6"
	for _, address := range []string{hidden, plain} {
		d.append(domain.DiagnosticEntry{PageID: "tab", URL: d.redactor.URL(address), File: domain.FileEvidence{HTTP: true, Loader: "document"}}, true)
	}
	network, err := runtime.Network(t.Context(), id, domain.DiagnosticQuery{})
	if err != nil {
		t.Fatal(err)
	}
	page := s.filesForDocument("tab", &proto.PageFrame{URL: hidden, LoaderID: "document"})
	if len(network.Items) != 2 || len(page.Items) != 2 || network.Items[0].URL != "[redacted URL]" || page.Items[0].URL != "[redacted URL]" || page.URL != "[redacted URL]" || page.Items[0].BlockRule != nil {
		t.Fatal("a wrapped proxy credential remained in a read-only output")
	}
	if network.Items[1].URL != plain || page.Items[1].URL != plain {
		t.Fatal("a public address was lost")
	}
}

func TestCaptureAddressPreservesUnicodeWithoutExposingSecrets(t *testing.T) {
	redactor := domain.NewDiagnosticRedactor("café-secret")
	for _, proxied := range []bool{true, false} {
		for _, path := range []string{"caf%C3%A9", "%E8%8C%B6", "%F0%9F%8D%B5"} {
			raw := "https://example.test/" + path
			if got, ok := captureAddress(raw, redactor, proxied); !ok || got != raw {
				t.Errorf("safe path lost: %s, proxied=%v", path, proxied)
			}
		}
		for _, path := range []string{"caf%C3%A9-secret", "caf%C3%A9%2Dsecret", "api_key%3Dsecret", "unsafe%3Fprivate", "unsafe%23fragment", "a%20b//name:pass@host.test", "a%20b//o%27neil:private@host.test", "a/%2F%2Fa%27b:private%40host.test"} {
			if _, ok := captureAddress("https://example.test/"+path, redactor, proxied); ok {
				t.Errorf("private path admitted, proxied=%v", proxied)
			}
		}
	}
}
