package browser

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"aperture/internal/domain"
)

func TestRunCaptureRetainedDetailNeedsCurrentEvidence(t *testing.T) {
	const id = "run-detail"
	policy := &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents", MaxTotalBytes: 1024, MaxBodyBytesPerResponse: 512}
	s := &running{input: domain.RuntimeLaunch{Capture: policy, AllowedOrigins: []string{"https://example.test"}}}
	rt := &Runtime{sessions: map[string]*running{id: s}}
	if rt.NewRunCapture(id) != nil {
		t.Fatal("a manual session allocated a Run buffer")
	}
	s.input.Run = true
	b := rt.NewRunCapture(id).(*runCapture)
	target := &domain.FileCaptureEvidence{TargetSession: "detail"}
	entry := domain.DiagnosticEntry{PageID: "detail", RequestID: "cdp-1", URL: "https://example.test/article", Method: "GET", File: domain.FileEvidence{Capture: target}}
	d := s.diagnosticsLocked()
	d.append(entry, true)
	entry.ID = d.next
	body := []byte("synthetic public detail")
	rec := domain.CaptureRecord{RequestID: fmt.Sprint(entry.ID), PageID: entry.PageID, URL: entry.URL, Resource: "document", Method: "GET", MIMEType: "text/html", Status: 200, DecodedBytes: new(int64(len(body)))}
	old := rec
	old.SHA256 = fmt.Sprintf("%x", sha256.Sum256(body))
	old.StoredBytes = int64(len(body))
	old.State, old.Representation = "complete", "decoded_text"
	b.records[old.RequestID] = old
	b.bodies[old.SHA256] = body
	b.stored = old.StoredBytes
	check := func(r domain.CaptureRecord, want string) {
		t.Helper()
		batch := captureBatch{held: b, bodies: map[string][]byte{}}
		s.readCaptureBody(t.Context(), policy, entry, d.redactor, &r, &batch)
		if r.State != want && r.Reason != want {
			t.Fatalf("expected %s, got %q (%q)", want, r.State, r.Reason)
		}
		if (want == "complete") != (len(batch.bodies) == 1) {
			t.Fatal("retention changed the export eligibility")
		}
	}
	check(rec, "complete")
	other := rec
	other.PageID = "unrelated"
	check(other, "body_read_failed")
	other = rec
	other.URL = "https://example.test/second"
	check(other, "body_read_failed")
	rt.RememberDiagnosticSecrets(id, "synthetic public")
	check(rec, "redacted_content")
	b.Close()
	if len(b.records) != 0 || len(b.bodies) != 0 || b.stored != 0 || body[0] != 0 {
		t.Fatal("retained evidence survived worker cleanup")
	}
}
