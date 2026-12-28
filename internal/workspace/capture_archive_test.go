package workspace

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func captureFixture() (domain.Session, *domain.ResponseEvidence, domain.CaptureLookup) {
	session := domain.Session{
		ID: "session_1", AllowedOrigins: []string{"https://example.test", "https://assets.test"},
		Capture: &domain.CapturePolicy{Enabled: true, CaptureBodies: "all", Variant: "en"},
	}
	body := []byte("Résumé\n")
	row := captureFixtureRecord("1", "https://example.test/doc", body)
	evidence := &domain.ResponseEvidence{
		Stats:   domain.CaptureStats{SessionID: session.ID, Enabled: true, Requests: 1},
		Records: []domain.CaptureRecord{row}, Bodies: map[string][]byte{row.SHA256: body},
	}
	return session, evidence, domain.CaptureLookup{Method: "GET", URL: row.URL, Resource: row.Resource, Variant: "en"}
}

func captureFixtureRecord(id, url string, body []byte) domain.CaptureRecord {
	return domain.CaptureRecord{
		RequestID: id, PageID: "page_1", URL: url, Method: "GET", Resource: "document", Status: 200,
		MIMEType: "text/html", ContentEncoding: "gzip", StartedAt: "2026-12-28T01:02:03.123Z",
		State: "complete", Representation: "decoded_text", SHA256: captureTestDigest(body), StoredBytes: int64(len(body)),
	}
}

func captureTestDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func captureTestArtifact(data []byte) domain.Artifact {
	return domain.Artifact{
		Kind: domain.CaptureArtifactKind, Bytes: int64(len(data)), SHA256: captureTestDigest(data),
		Owner: &domain.ArtifactOwner{Kind: "session", ID: "session_1"},
	}
}

func captureTestWrite(t *testing.T, session domain.Session, evidence *domain.ResponseEvidence) ([]byte, *domain.CaptureSummary) {
	t.Helper()
	var output bytes.Buffer
	summary, err := writeCaptureArchive(context.Background(), &output, session, evidence)
	if err != nil {
		t.Fatal(err)
	}
	return output.Bytes(), summary
}

func captureTestLines(t *testing.T, data []byte) []string {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	raw, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(raw), "\n")
}

func captureTestGzip(t *testing.T, lines []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := io.WriteString(z, strings.Join(lines, "\n")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCaptureArchiveRoundTripDeduplicatesAndOmitsUnsafeObservations(t *testing.T) {
	session, evidence, query := captureFixture()
	first := evidence.Records[0]
	duplicate := first
	duplicate.RequestID = "2"
	skipped := domain.CaptureRecord{
		RequestID: "3", PageID: first.PageID, URL: "https://example.test/skipped",
		Method: "POST", Status: 200, Resource: first.Resource, MIMEType: first.MIMEType,
		State: "skipped_by_policy", Reason: "unsafe_method",
	}
	evidence.Records = append(evidence.Records, duplicate, skipped)
	for i, unsafeURL := range []string{
		"https://example.test/search?q=private",
		"https://user:private@example.test/doc",
		"https://elsewhere.test/doc",
		"https://example.test/%5Bredacted%5D",
		"https://example.test/docs/token%3Dprivate",
	} {
		row := skipped
		row.RequestID = fmt.Sprint(i + 4)
		row.URL = unsafeURL
		evidence.Records = append(evidence.Records, row)
	}
	evidence.Stats.Requests = len(evidence.Records)
	evidence.Stats.ByResource = map[string]domain.TransferTotals{"": {}}
	evidence.Truncated = true

	data, summary := captureTestWrite(t, session, evidence)
	if summary.Stats.Requests != 8 || summary.Records != 3 || summary.Complete != 2 || summary.UniqueBodies != 1 ||
		summary.StoredBytes != first.StoredBytes || summary.Reasons["unsafe_method"] != 1 || !summary.Truncated {
		t.Fatalf("summary = %+v", summary)
	}
	session.AllowedOrigins[0], session.AllowedOrigins[1] = session.AllowedOrigins[1], session.AllowedOrigins[0]
	repeated, _ := captureTestWrite(t, session, evidence)
	if !bytes.Equal(data, repeated) {
		t.Fatal("output changed for the same evidence and scope")
	}

	lines := captureTestLines(t, data)
	if len(lines) != 6 || lines[5] != "" || strings.Contains(strings.Join(lines, "\n"), "private") ||
		strings.Contains(strings.Join(lines, "\n"), "elsewhere.test") {
		t.Fatalf("unexpected archive lines: %v", lines)
	}
	query.URL = "HTTPS://EXAMPLE.test:443/doc"
	result, err := lookupCaptureArchive(context.Background(), bytes.NewReader(data), captureTestArtifact(data), query)
	if err != nil || result.Record.RequestID != first.RequestID || result.Record.Representation != "decoded_text" ||
		result.BodyBase64 != base64.StdEncoding.EncodeToString(evidence.Bodies[first.SHA256]) {
		t.Fatalf("response = %+v, err = %v", result, err)
	}

	for _, alter := range []func(*domain.CaptureLookup){
		func(q *domain.CaptureLookup) { q.URL += "?x=1" },
		func(q *domain.CaptureLookup) { q.URL = "https://example.test/skipped" },
		func(q *domain.CaptureLookup) { q.Method = "POST" },
		func(q *domain.CaptureLookup) { q.Resource = "fetch" },
		func(q *domain.CaptureLookup) { q.Variant = "" },
	} {
		miss := query
		alter(&miss)
		result, err := lookupCaptureArchive(context.Background(), bytes.NewReader(data), captureTestArtifact(data), miss)
		if result != nil || !hasErrorCode(err, "cache_miss") {
			t.Fatalf("lookup for %+v returned %+v, %v", miss, result, err)
		}
	}
}

func TestCaptureArchiveRejectsAmbiguityAndKeepsEmptyBodies(t *testing.T) {
	session, evidence, query := captureFixture()
	empty := captureFixtureRecord("2", "https://example.test/empty", nil)
	empty.Representation = "bytes"
	otherBody := []byte("second version")
	other := captureFixtureRecord("3", query.URL, otherBody)
	evidence.Records = append(evidence.Records, empty, other)
	evidence.Stats.Requests = 3
	evidence.Bodies[empty.SHA256] = nil
	evidence.Bodies[other.SHA256] = otherBody
	data, _ := captureTestWrite(t, session, evidence)
	artifact := captureTestArtifact(data)
	result, err := lookupCaptureArchive(context.Background(), bytes.NewReader(data), artifact, query)
	if result != nil || !hasErrorCode(err, "cache_ambiguous") {
		t.Fatalf("ambiguous response returned %+v, %v", result, err)
	}
	query.URL = empty.URL
	result, err = lookupCaptureArchive(context.Background(), bytes.NewReader(data), artifact, query)
	if err != nil || result.BodyBase64 != "" || result.Record.SHA256 != empty.SHA256 || result.Record.State != "complete" {
		t.Fatalf("empty complete response returned %+v, %v", result, err)
	}
}

func TestCaptureArchiveLookupVerifiesWholeStream(t *testing.T) {
	session, evidence, query := captureFixture()
	data, _ := captureTestWrite(t, session, evidence)
	lines := captureTestLines(t, data)

	for _, tc := range []struct {
		name   string
		mutate func([]string) []string
	}{
		{"wrong version", func(l []string) []string { l[0] = strings.Replace(l[0], `"version":1`, `"version":2`, 1); return l }},
		{"variant mismatch", func(l []string) []string {
			l[0] = strings.Replace(l[0], `"variant":"en","summary"`, `"variant":"fr","summary"`, 1)
			return l
		}},
		{"count mismatch", func(l []string) []string {
			l[0] = strings.Replace(l[0], `"uniqueBodies":1`, `"uniqueBodies":0`, 1)
			return l
		}},
		{"body policy mismatch", func(l []string) []string {
			l[0] = strings.Replace(l[0], `"captureBodies":"all"`, `"captureBodies":"none"`, 1)
			return l
		}},
		{"out of scope", func(l []string) []string {
			l[1] = strings.Replace(l[1], "https://example.test/", "https://elsewhere.test/", 1)
			return l
		}},
		{"query URL", func(l []string) []string { l[1] = strings.Replace(l[1], "/doc", "/doc?token=private", 1); return l }},
		{"duplicate JSON field", func(l []string) []string {
			l[1] = strings.Replace(l[1], `"method":"GET"`, `"method":"POST","method":"GET"`, 1)
			return l
		}},
		{"unknown field", func(l []string) []string {
			l[1] = strings.Replace(l[1], `"method":`, `"headers":{"cookie":"secret"},"method":`, 1)
			return l
		}},
		{"complete POST", func(l []string) []string {
			l[1] = strings.Replace(l[1], `"method":"GET"`, `"method":"POST"`, 1)
			return l
		}},
		{"body mismatch", func(l []string) []string {
			var row captureArchiveBodyLine
			if err := json.Unmarshal([]byte(l[2]), &row); err != nil {
				t.Fatal(err)
			}
			row.BodyBase64 = "AAAAAAAAAAAA"
			encoded, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			l[2] = string(encoded)
			return l
		}},
		{"duplicate body", func(l []string) []string { return append(l[:3:3], l[2], "") }},
		{"missing body", func(l []string) []string { return append(l[:2:2], "") }},
		{"unterminated body", func(l []string) []string { return l[:3] }},
		{"uncompressed junk", func(l []string) []string { return append(l[:3:3], "garbage", "") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := captureTestGzip(t, tc.mutate(append([]string(nil), lines...)))
			result, err := lookupCaptureArchive(context.Background(), bytes.NewReader(bad), captureTestArtifact(bad), query)
			if result != nil || !hasErrorCode(err, "capture_archive_invalid") {
				t.Fatalf("corrupt archive returned %+v, %v", result, err)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		data   []byte
		mutate func(*domain.Artifact)
	}{
		{"missing hash", data, func(a *domain.Artifact) { a.SHA256 = "" }},
		{"wrong hash", data, func(a *domain.Artifact) { a.SHA256 = captureTestDigest(nil) }},
		{"short size", data, func(a *domain.Artifact) { a.Bytes-- }},
		{"long size", data, func(a *domain.Artifact) { a.Bytes++ }},
		{"wrong session", data, func(a *domain.Artifact) { a.Owner.ID = "other" }},
		{"trailing compressed junk", append(bytes.Clone(data), 0), nil},
		{"second gzip member", append(bytes.Clone(data), captureTestGzip(t, nil)...), nil},
		{"invalid gzip checksum", append(bytes.Clone(data[:len(data)-8]), bytes.Repeat([]byte{0}, 8)...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			artifact := captureTestArtifact(tc.data)
			if tc.mutate != nil {
				tc.mutate(&artifact)
			}
			result, err := lookupCaptureArchive(context.Background(), bytes.NewReader(tc.data), artifact, query)
			if result != nil || !hasErrorCode(err, "capture_archive_invalid") {
				t.Fatalf("unverified stream returned %+v, %v", result, err)
			}
		})
	}

	query.URL = "https://example.test/missing"
	artifact := captureTestArtifact(data)
	artifact.SHA256 = captureTestDigest(nil)
	_, err := lookupCaptureArchive(context.Background(), bytes.NewReader(data), artifact, query)
	if !hasErrorCode(err, "capture_archive_invalid") {
		t.Fatalf("lookup reported a miss before verifying integrity: %v", err)
	}
}

func TestCaptureArchiveWriteChecksSnapshotIntegrityAndLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   string
		mutate func(*domain.Session, *domain.ResponseEvidence)
	}{
		{"record limit", "capture_archive_limit", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Records = make([]domain.CaptureRecord, domain.CaptureRecordLimit+1)
		}},
		{"per-body limit", "capture_archive_limit", func(session *domain.Session, s *domain.ResponseEvidence) {
			session.Capture.MaxBodyBytesPerResponse = s.Records[0].StoredBytes - 1
		}},
		{"total unique-body limit", "capture_archive_limit", func(session *domain.Session, s *domain.ResponseEvidence) {
			session.Capture.MaxTotalBytes = s.Records[0].StoredBytes
			other := []byte("extra")
			s.Records = append(s.Records, captureFixtureRecord("2", "https://example.test/other", other))
			s.Bodies[s.Records[1].SHA256] = other
			s.Stats.Requests++
		}},
		{"size mismatch", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Records[0].StoredBytes--
		}},
		{"incorrect digest", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Bodies[s.Records[0].SHA256] = bytes.Repeat([]byte{1}, int(s.Records[0].StoredBytes))
		}},
		{"invalid decoded text", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			body := []byte{0xff}
			s.Records[0] = captureFixtureRecord("1", s.Records[0].URL, body)
			s.Bodies = map[string][]byte{s.Records[0].SHA256: body}
		}},
		{"duplicate request id", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Records = append(s.Records, s.Records[0])
			s.Stats.Requests++
		}},
		{"orphan body", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Bodies[captureTestDigest(nil)] = nil
		}},
		{"missing body", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			delete(s.Bodies, s.Records[0].SHA256)
		}},
		{"wrong session", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Stats.SessionID = "different"
		}},
		{"ineligible complete record", "capture_archive_invalid", func(_ *domain.Session, s *domain.ResponseEvidence) {
			s.Records[0].URL += "?private=1"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, evidence, _ := captureFixture()
			tc.mutate(&session, evidence)
			var output bytes.Buffer
			summary, err := writeCaptureArchive(context.Background(), &output, session, evidence)
			if summary != nil || !hasErrorCode(err, tc.code) || output.Len() != 0 {
				t.Fatalf("invalid snapshot returned %+v, %v with %d output bytes", summary, err, output.Len())
			}
		})
	}
}

func TestCaptureArchiveReadBoundsAndCancellation(t *testing.T) {
	session, evidence, query := captureFixture()
	data, _ := captureTestWrite(t, session, evidence)
	artifact := captureTestArtifact(data)
	huge := artifact
	huge.Bytes = domain.CaptureArchiveLimit + 1
	if _, err := lookupCaptureArchive(context.Background(), bytes.NewReader(nil), huge, query); !hasErrorCode(err, "capture_archive_limit") {
		t.Fatalf("oversize artifact returned %v", err)
	}
	lines := captureTestLines(t, data)
	for _, bound := range []struct{ index, size int }{
		{0, captureSummaryLineMax}, {1, captureRecordLineMax}, {2, captureBodyLineMax},
	} {
		oversize := append([]string(nil), lines...)
		oversize[bound.index] = strings.Repeat("x", bound.size)
		bad := captureTestGzip(t, oversize)
		if _, err := lookupCaptureArchive(context.Background(), bytes.NewReader(bad), captureTestArtifact(bad), query); !hasErrorCode(err, "capture_archive_limit") {
			t.Errorf("oversize line %d returned %v", bound.index, err)
		}
	}
	excessRecords := append([]string(nil), lines...)
	excessRecords[0] = strings.Replace(excessRecords[0], `"records":1`, fmt.Sprintf(`"records":%d`, domain.CaptureRecordLimit+1), 1)
	bad := captureTestGzip(t, excessRecords)
	if _, err := lookupCaptureArchive(context.Background(), bytes.NewReader(bad), captureTestArtifact(bad), query); !hasErrorCode(err, "capture_archive_limit") {
		t.Errorf("oversize record count returned %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	reader := &captureCancelReader{Reader: bytes.NewReader(data), cancel: cancel}
	result, err := lookupCaptureArchive(ctx, reader, artifact, query)
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read returned %+v, %v", result, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	writer := &captureCancelWriter{cancel: cancel}
	summary, err := writeCaptureArchive(ctx, writer, session, evidence)
	if summary != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write returned %+v, %v", summary, err)
	}
}

type captureCancelReader struct {
	io.Reader
	cancel context.CancelFunc
}

func (r *captureCancelReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

type captureCancelWriter struct {
	cancel context.CancelFunc
}

func (w *captureCancelWriter) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}
