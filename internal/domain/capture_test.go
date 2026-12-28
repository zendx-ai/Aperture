package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCaptureOptInAndPolicyValidation(t *testing.T) {
	for _, invalid := range []string{
		`{}`, `{"enabled":false}`, `{"enabled":true,"captureBodies":"unknown"}`,
		`{"enabled":true,"maxTotalBytes":-1}`, `{"enabled":true,"maxBodyBytesPerResponse":4194305}`,
		`{"enabled":true,"maxBodyBytesPerResponse":2048,"maxTotalBytes":64}`,
		`{"enabled":true,"includeMimeTypes":["application/octet-stream"]}`,
		`{"enabled":true,"includeResourceTypes":["image"]}`,
		`{"enabled":true,"excludeResourceTypes":["document"],"includeResourceTypes":["document"]}`,
		`{"enabled":true,"variant":"https://private.test/?token=1"}`,
		`{"enabled":true,"diskRoot":"/tmp"}`, `{"enabled":true,"enabled":false}`, `{"Enabled":true}`, `{"enabled":true,"captureBodies":null}`,
	} {
		var c Command
		err := json.Unmarshal([]byte(`{"type":"session.quick","capture":`+invalid+`,"allowedOrigins":["https://example.test"]}`), &c)
		if err == nil {
			_, err = NormalizeCapture(c.Capture, *c.AllowedOrigins)
		}
		if err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	p := &CapturePolicy{Enabled: true, CaptureBodies: "all", IncludeMimeTypes: []string{"application/json"}, ExcludeResourceTypes: []string{"document"}}
	for _, origins := range [][]string{nil, {}, {"*"}, {"https://example.test/path"}, {"https://u:p@example.test"}, {"https://example.test/?key=private"}} {
		if _, err := NormalizeCapture(p, origins); err == nil {
			t.Fatal("capture without explicit origins")
		}
	}
	got, err := NormalizeCapture(p, []string{"https://example.test"})
	if err != nil || got.MaxBodyBytesPerResponse != 1<<20 || got.MaxTotalBytes != 8<<20 || !got.AllowsBody("fetch", "application/json") || got.AllowsBody("document", "application/json") || got.AllowsBody("fetch", "text/html") || got.AllowsBody("image", "application/json") {
		t.Fatalf("normalized policy: %+v, %v", got, err)
	}
	if p.MaxTotalBytes != 0 {
		t.Fatal("mutated caller")
	}
	if off, err := NormalizeCapture(nil, nil); err != nil || off != nil {
		t.Fatal("absent policy must stay off")
	}
	var cmd Command
	if err := json.Unmarshal([]byte(`{"type":"session.start","profileId":"sample","allowedOrigins":["https://example.test"],"capture":{"enabled":true,"captureBodies":"documents"}}`), &cmd); err != nil || cmd.Capture == nil || cmd.Capture.CaptureBodies != "documents" {
		t.Fatalf("valid capture: %v", err)
	}
}

func TestEvidenceKeyKeepsExactPublicURL(t *testing.T) {
	got, err := CaptureURL("HTTPS://EXAMPLE.test:443/a%2Fb")
	if err != nil || got != "https://example.test/a%2Fb" {
		t.Fatalf("normalized URL: %v %v", got, err)
	}
	for _, raw := range []string{"about:blank", "https://example.test/abc?", "https://user:p@example.test/", "https://example.test/a?q=1", "https://example.test/a#value", "https://example.test/cdp/" + strings.Repeat("b", 43) + "/", "https://example.test/[redacted]", "https://example.test/a\\b"} {
		if _, err := CaptureURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestLargePublicBodyDoesNotDegradeOtherObservations(t *testing.T) {
	const registered = "private-test-value"
	r := NewDiagnosticRedactor(registered)
	body := strings.Repeat("<loc>https://example.test/guide</loc>\n", 5000)
	if !r.AllowsEvidence(t.Context(), body) || r.Degraded() {
		t.Fatal("a long list of benign public links disabled capture")
	}
	for _, suffix := range []string{
		registered, "Authorization: Bearer test-value", "https://example.test/a?private=1", "https://user:pass@example.test/", "https://o'brien:fixture@example.test/news", "api_key=test-value",
	} {
		if r.AllowsEvidence(t.Context(), body+suffix) {
			t.Errorf("accepted sensitive suffix %q", suffix)
		}
		if r.Degraded() || !r.AllowsEvidence(t.Context(), "next public response") {
			t.Fatal("one body affected later redaction")
		}
	}
	r.Add(strings.Repeat("x", 4097))
	if r.AllowsEvidence(t.Context(), "public") {
		t.Fatal("degraded redaction allowed capture")
	}
}
