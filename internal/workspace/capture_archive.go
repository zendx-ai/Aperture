package workspace

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
)

const (
	captureArchiveVersion = 1
	// The 4 MiB diagnostic buffer charges at least 512 bytes per record.
	// Aggregate page groups are independent of the exported record limit.
	captureMaxPageGroups  = 8192
	captureSummaryLineMax = 4 << 20
	captureRecordLineMax  = 16 << 10
	captureBodyLineMax    = ((domain.CaptureBodyLimit+2)/3)*4 + 256
	captureArchiveOrigins = 32
)

var (
	captureOpaqueID   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
	captureHTTPMethod = regexp.MustCompile(`^[A-Z][A-Z0-9-]{0,23}$`)
	captureSkipReason = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)
)

// Version 1 is one gzip member containing canonical, newline-terminated JSON.
// The summary fixes the session and scope, records follow in observation order,
// and body lines follow in ascending SHA-256 order with one line per digest.
type captureArchiveHeader struct {
	Type           string                `json:"type"`
	Version        int                   `json:"version"`
	Policy         domain.CapturePolicy  `json:"policy"`
	AllowedOrigins []string              `json:"allowedOrigins"`
	Variant        string                `json:"variant"`
	Summary        domain.CaptureSummary `json:"summary"`
}

type captureArchiveRecordLine struct {
	Type   string               `json:"type"`
	Record domain.CaptureRecord `json:"record"`
}

type captureArchiveBodyLine struct {
	Type       string `json:"type"`
	SHA256     string `json:"sha256"`
	BodyBase64 string `json:"bodyBase64"`
}

type captureBodyRef struct {
	size int64
	text bool
}

type captureArchiveIndex struct {
	summary domain.CaptureSummary
	bodies  map[string]captureBodyRef
	seen    map[[2]string]bool
}

func newCaptureArchiveIndex() *captureArchiveIndex {
	return &captureArchiveIndex{
		summary: domain.CaptureSummary{Reasons: make(map[string]int)},
		bodies:  make(map[string]captureBodyRef),
		seen:    make(map[[2]string]bool),
	}
}

func invalidCaptureArchive() *Error {
	return fail("capture_archive_invalid", "The response evidence archive is malformed or failed integrity checks.", 422)
}

func captureArchiveLimit() *Error {
	return fail("capture_archive_limit", "The response evidence archive exceeds its size or record limit.", 413)
}

func captureArchiveMiss() *Error {
	return fail("cache_miss", "The archive contains no complete response for this exact capture key.", 404)
}

func writeCaptureArchive(ctx context.Context, out io.Writer, session domain.Session, snapshot *domain.ResponseEvidence) (*domain.CaptureSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if snapshot == nil || snapshot.Stats.SessionID != session.ID || !validCaptureStats(snapshot.Stats) {
		return nil, invalidCaptureArchive()
	}
	if len(snapshot.Records) > domain.CaptureRecordLimit || len(snapshot.Bodies) > domain.CaptureRecordLimit {
		return nil, captureArchiveLimit()
	}
	policy, origins, err := captureArchiveScope(session.Capture, session.AllowedOrigins)
	if err != nil {
		return nil, err
	}

	index := newCaptureArchiveIndex()
	index.summary.Stats = snapshot.Stats
	index.summary.Truncated = snapshot.Truncated
	kept := make([]domain.CaptureRecord, 0, len(snapshot.Records))
	for _, record := range snapshot.Records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !captureRecordInScope(policy, origins, record) {
			// Ineligible observations may contribute to the aggregate totals.
			if record.State == "complete" || record.SHA256 != "" || record.Representation != "" || record.StoredBytes != 0 {
				return nil, invalidCaptureArchive()
			}
			continue
		}
		if err := index.add(policy, record); err != nil {
			return nil, err
		}
		kept = append(kept, record)
	}
	if index.summary.Records > snapshot.Stats.Requests || len(snapshot.Bodies) != index.summary.UniqueBodies {
		return nil, invalidCaptureArchive()
	}
	keys := slices.Sorted(maps.Keys(index.bodies))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, ok := snapshot.Bodies[key]
		if !ok || !validCaptureBody(body, key, index.bodies[key]) {
			return nil, invalidCaptureArchive()
		}
	}

	compressed := &captureBoundedWriter{ctx: ctx, out: out, left: domain.CaptureArchiveLimit}
	gz := gzip.NewWriter(compressed)
	lines := &captureBoundedWriter{ctx: ctx, out: gz, left: domain.CaptureArchiveLimit}
	header := captureArchiveHeader{
		Type: "summary", Version: captureArchiveVersion, Policy: *policy,
		AllowedOrigins: origins, Variant: policy.Variant, Summary: index.summary,
	}
	if err := writeCaptureLine(lines, header, captureSummaryLineMax); err != nil {
		return nil, err
	}
	for _, record := range kept {
		if err := writeCaptureLine(lines, captureArchiveRecordLine{Type: "record", Record: record}, captureRecordLineMax); err != nil {
			return nil, err
		}
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line := captureArchiveBodyLine{Type: "body", SHA256: key, BodyBase64: base64.StdEncoding.EncodeToString(snapshot.Bodies[key])}
		if err := writeCaptureLine(lines, line, captureBodyLineMax); err != nil {
			return nil, err
		}
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &index.summary, nil
}

func lookupCaptureArchive(ctx context.Context, in io.Reader, artifact domain.Artifact, query domain.CaptureLookup) (*domain.CapturedResponse, error) {
	query, queryErr := query.Normalize()
	archive, err := verifyCaptureArchive(ctx, in, artifact, query)
	if err != nil {
		return nil, err
	}
	if queryErr != nil {
		return nil, captureArchiveMiss()
	}
	record, err := archive.selectRecord(query)
	if err != nil {
		return nil, err
	}
	return &domain.CapturedResponse{Record: record, BodyBase64: base64.StdEncoding.EncodeToString(archive.body)}, nil
}

type verifiedCaptureEntry struct {
	record    domain.CaptureRecord
	ambiguous bool
}

type verifiedCaptureArchive struct {
	variant    string
	entries    map[domain.CaptureLookup]verifiedCaptureEntry
	textBodies map[string]bool
	body       []byte
}

func (a *verifiedCaptureArchive) selectRecord(query domain.CaptureLookup) (domain.CaptureRecord, error) {
	entry, ok := a.entries[query]
	if !ok {
		return domain.CaptureRecord{}, captureArchiveMiss()
	}
	if entry.ambiguous {
		return domain.CaptureRecord{}, fail("cache_ambiguous", "The archive contains different complete bodies for this exact capture key.", 409)
	}
	return entry.record, nil
}

// verifyCaptureArchive retains complete keys and at most one requested body.
// The results are usable only after all records, bodies and the gzip trailer pass verification.
func verifyCaptureArchive(ctx context.Context, in io.Reader, artifact domain.Artifact, query domain.CaptureLookup) (*verifiedCaptureArchive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if artifact.Bytes > domain.CaptureArchiveLimit {
		return nil, captureArchiveLimit()
	}
	if artifact.Kind != domain.CaptureArtifactKind || captureSessionID(artifact) == "" ||
		artifact.Bytes <= 0 || !validCaptureDigest(artifact.SHA256) {
		return nil, invalidCaptureArchive()
	}
	hash := sha256.New()
	rawLimit := &io.LimitedReader{R: captureContextReader{ctx: ctx, in: in}, N: artifact.Bytes + 1}
	compressed := bufio.NewReader(io.TeeReader(rawLimit, hash))
	gz, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, captureReadError(ctx)
	}
	defer gz.Close()
	gz.Multistream(false)
	if gz.Name != "" || gz.Comment != "" || len(gz.Extra) != 0 || !gz.ModTime.IsZero() {
		return nil, invalidCaptureArchive()
	}
	plainLimit := &io.LimitedReader{R: gz, N: domain.CaptureArchiveLimit + 1}
	lines := bufio.NewReaderSize(plainLimit, 32<<10)
	var header captureArchiveHeader
	if err := readCaptureLine(ctx, lines, &header, captureSummaryLineMax); err != nil {
		return nil, err
	}
	h := header.Summary
	if h.Records > domain.CaptureRecordLimit || h.UniqueBodies > domain.CaptureRecordLimit || h.StoredBytes > domain.CaptureTotalLimit {
		return nil, captureArchiveLimit()
	}
	if header.Type != "summary" || header.Version != captureArchiveVersion ||
		!validCaptureStats(h.Stats) || h.Stats.SessionID != captureSessionID(artifact) ||
		h.Records < 0 || h.Records > h.Stats.Requests || h.Complete < 0 || h.Complete > h.Records ||
		h.UniqueBodies < 0 || h.UniqueBodies > h.Complete || h.StoredBytes < 0 {
		return nil, invalidCaptureArchive()
	}
	policy, origins, err := captureArchiveScope(&header.Policy, header.AllowedOrigins)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(*policy, header.Policy) || !slices.Equal(origins, header.AllowedOrigins) || header.Variant != policy.Variant {
		return nil, invalidCaptureArchive()
	}
	if h.StoredBytes > policy.MaxTotalBytes {
		return nil, captureArchiveLimit()
	}

	index := newCaptureArchiveIndex()
	archive := &verifiedCaptureArchive{
		variant:    header.Variant,
		entries:    make(map[domain.CaptureLookup]verifiedCaptureEntry, h.Complete),
		textBodies: make(map[string]bool, h.UniqueBodies),
	}
	for range h.Records {
		var line captureArchiveRecordLine
		if err := readCaptureLine(ctx, lines, &line, captureRecordLineMax); err != nil {
			return nil, err
		}
		r := line.Record
		if line.Type != "record" || !captureRecordInScope(policy, origins, r) {
			return nil, invalidCaptureArchive()
		}
		if err := index.add(policy, r); err != nil {
			return nil, err
		}
		if r.State != "complete" {
			continue
		}
		key := domain.CaptureLookup{Method: r.Method, URL: r.URL, Resource: r.Resource, Variant: header.Variant}
		entry, exists := archive.entries[key]
		if !exists {
			entry.record = r
		} else if entry.record.SHA256 != r.SHA256 {
			entry.ambiguous = true
		}
		archive.entries[key] = entry
	}
	if h.Complete != index.summary.Complete || h.UniqueBodies != index.summary.UniqueBodies ||
		h.StoredBytes != index.summary.StoredBytes || h.Reasons == nil || !maps.Equal(h.Reasons, index.summary.Reasons) {
		return nil, invalidCaptureArchive()
	}

	selected := archive.entries[query]
	for _, key := range slices.Sorted(maps.Keys(index.bodies)) {
		var line captureArchiveBodyLine
		if err := readCaptureLine(ctx, lines, &line, captureBodyLineMax); err != nil {
			return nil, err
		}
		ref := index.bodies[key]
		if line.Type != "body" || line.SHA256 != key || len(line.BodyBase64) != base64.StdEncoding.EncodedLen(int(ref.size)) {
			return nil, invalidCaptureArchive()
		}
		body, err := base64.StdEncoding.Strict().DecodeString(line.BodyBase64)
		if err != nil || !validCaptureBody(body, key, ref) {
			return nil, invalidCaptureArchive()
		}
		archive.textBodies[key] = (ref.text || utf8.Valid(body)) && bytes.IndexByte(body, 0) < 0
		if selected.record.SHA256 == key && !selected.ambiguous {
			archive.body = body
		}
	}
	_, plainEnd := lines.ReadByte() // Forces gzip's trailer and checksum to be read.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if plainLimit.N == 0 {
		return nil, captureArchiveLimit()
	}
	if !errors.Is(plainEnd, io.EOF) {
		return nil, invalidCaptureArchive()
	}
	_, compressedEnd := compressed.ReadByte() // Rejects a second member or any trailing bytes.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !errors.Is(compressedEnd, io.EOF) || rawLimit.N != 1 || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return nil, invalidCaptureArchive()
	}
	return archive, nil
}

func captureArchiveScope(input *domain.CapturePolicy, origins []string) (*domain.CapturePolicy, []string, error) {
	if len(origins) > captureArchiveOrigins {
		return nil, nil, captureArchiveLimit()
	}
	for _, origin := range origins {
		if len(origin) > 2048 {
			return nil, nil, captureArchiveLimit()
		}
	}
	policy, err := domain.NormalizeCapture(input, origins)
	if err != nil || policy == nil {
		return nil, nil, invalidCaptureArchive()
	}
	canonical := make([]string, 0, len(origins))
	for _, raw := range origins {
		origin, err := domain.CanonicalOrigin(raw)
		if err != nil {
			return nil, nil, invalidCaptureArchive()
		}
		canonical = append(canonical, origin)
	}
	slices.Sort(canonical)
	return policy, slices.Compact(canonical), nil
}

func captureRecordInScope(policy *domain.CapturePolicy, origins []string, r domain.CaptureRecord) bool {
	if !policy.AllowsResponse(r.Resource, r.MIMEType) {
		return false
	}
	exact, _, ok := domain.NewDiagnosticRedactor().CaptureAddress(r.URL)
	if !ok || exact != r.URL {
		return false
	}
	origin, err := domain.CanonicalOrigin(exact)
	return err == nil && slices.Contains(origins, origin)
}

func (i *captureArchiveIndex) add(policy *domain.CapturePolicy, r domain.CaptureRecord) error {
	key := [2]string{r.PageID, r.RequestID}
	if !captureOpaqueID.MatchString(r.PageID) || !captureOpaqueID.MatchString(r.RequestID) || i.seen[key] ||
		!captureHTTPMethod.MatchString(r.Method) || (r.Status != 0 && (r.Status < 100 || r.Status > 599)) ||
		!validCaptureTime(r.StartedAt) || !validCaptureTime(r.FinishedAt) ||
		(r.EncodedBytes != nil && *r.EncodedBytes < 0) || (r.DecodedBytes != nil && *r.DecodedBytes < 0) {
		return invalidCaptureArchive()
	}
	switch r.ContentEncoding {
	case "", "identity", "gzip", "br", "deflate", "zstd":
	default:
		return invalidCaptureArchive()
	}
	switch r.State {
	case "complete":
		if r.Status != 200 || r.Method != "GET" || !policy.AllowsBody(r.Resource, r.MIMEType) ||
			r.Reason != "" || !validCaptureDigest(r.SHA256) || r.StoredBytes < 0 ||
			(r.Representation != "bytes" && r.Representation != "decoded_text") {
			return invalidCaptureArchive()
		}
		if r.StoredBytes > policy.MaxBodyBytesPerResponse {
			return captureArchiveLimit()
		}
		ref, ok := i.bodies[r.SHA256]
		if ok && ref.size != r.StoredBytes {
			return invalidCaptureArchive()
		}
		if !ok {
			i.summary.UniqueBodies++
			i.summary.StoredBytes += r.StoredBytes
			if i.summary.StoredBytes > policy.MaxTotalBytes {
				return captureArchiveLimit()
			}
		}
		i.bodies[r.SHA256] = captureBodyRef{size: r.StoredBytes, text: ref.text || r.Representation == "decoded_text"}
		i.summary.Complete++
	case "skipped_by_policy", "body_unavailable", "truncated":
		if r.SHA256 != "" || r.Representation != "" || r.StoredBytes != 0 ||
			len(r.Reason) > 64 || !captureSkipReason.MatchString(r.Reason) {
			return invalidCaptureArchive()
		}
		i.summary.Reasons[r.Reason]++
	default:
		return invalidCaptureArchive()
	}
	i.seen[key] = true
	i.summary.Records++
	return nil
}

func validCaptureTime(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 35 {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value)
	return err == nil
}

func validCaptureDigest(value string) bool {
	if len(value) != 2*sha256.Size {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validCaptureBody(body []byte, key string, ref captureBodyRef) bool {
	if int64(len(body)) != ref.size || ref.text && !utf8.Valid(body) {
		return false
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]) == key
}

func validCaptureStats(stats domain.CaptureStats) bool {
	if !stats.Enabled || !captureOpaqueID.MatchString(stats.SessionID) || stats.Requests < 0 || stats.DroppedBefore < 0 ||
		len(stats.ByPage) > captureMaxPageGroups || len(stats.ByResource) > 64 || !validCaptureTotals(stats.Totals) {
		return false
	}
	for key, totals := range stats.ByPage {
		if !captureOpaqueID.MatchString(key) || !validCaptureTotals(totals) {
			return false
		}
	}
	for key, totals := range stats.ByResource {
		// A request can be observed before Chromium supplies its resource type.
		if (key != "" && !captureOpaqueID.MatchString(key)) || !validCaptureTotals(totals) {
			return false
		}
	}
	return true
}

func validCaptureTotals(totals domain.TransferTotals) bool {
	return totals.Encoded.KnownBytes >= 0 && totals.Encoded.KnownCount >= 0 && totals.Encoded.PendingCount >= 0 &&
		totals.Encoded.UnknownFinishedCount >= 0 && totals.Decoded.MeasuredBytes >= 0 &&
		totals.Decoded.MeasuredCount >= 0 && totals.Decoded.UnknownCount >= 0 && totals.BlockedCount >= 0 &&
		totals.PlaceholderCount >= 0 && totals.CacheCount >= 0 && totals.FailedCount >= 0
}

type captureBoundedWriter struct {
	ctx  context.Context
	out  io.Writer
	left int
}

func (w *captureBoundedWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > w.left {
		return 0, captureArchiveLimit()
	}
	n, err := w.out.Write(p)
	w.left -= n
	if ctxErr := w.ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	if hasErrorCode(err, "capture_archive_limit") {
		return n, captureArchiveLimit()
	}
	if err != nil || n != len(p) {
		return n, fail("capture_archive_io", "The response evidence archive could not be written.", 500)
	}
	return n, nil
}

func writeCaptureLine(w io.Writer, row any, limit int) error {
	line, err := json.Marshal(row)
	if err != nil {
		return invalidCaptureArchive()
	}
	if len(line) >= limit {
		return captureArchiveLimit()
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

func readCaptureLine(ctx context.Context, r *bufio.Reader, row any, limit int) error {
	var line []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return captureArchiveLimit()
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, part...)
			continue
		}
		if err != nil {
			return captureReadError(ctx)
		}
		if line == nil {
			line = part
		} else {
			line = append(line, part...)
		}
		break
	}
	// The encoder defines the wire spelling. Round-tripping rejects duplicate
	// or unknown keys, missing required fields and invalid UTF-8 as well.
	line = line[:len(line)-1]
	if err := json.Unmarshal(line, row); err != nil {
		return invalidCaptureArchive()
	}
	canonical, err := json.Marshal(row)
	if err != nil || !bytes.Equal(line, canonical) {
		return invalidCaptureArchive()
	}
	return nil
}

type captureContextReader struct {
	ctx context.Context
	in  io.Reader
}

func (r captureContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}

func captureReadError(ctx context.Context) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return invalidCaptureArchive()
}
