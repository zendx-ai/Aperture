package browser

import (
	"context"

	"aperture/internal/domain"
)

type captureBatch struct {
	bodies map[string][]byte
	stored int64
	held   *runCapture
}

// Only the Run worker owns this buffer. Closing a detail tab retires
// Chromium's copy. The private bytes here never enter the diagnostic log,
// Session state, or a subsequent controller's export.
type runCapture struct {
	runtime   *Runtime
	session   string
	limit     int64
	stored    int64
	records   map[string]domain.CaptureRecord
	bodies    map[string][]byte
	truncated bool
}

var _ domain.RunCaptureRuntime = (*Runtime)(nil)

func (r *Runtime) NewRunCapture(id string) domain.RunCapture {
	s, err := r.get(id)
	if err != nil || !s.input.Run || !s.captureRequested() {
		return nil
	}
	p, err := domain.NormalizeCapture(s.input.Capture, s.input.AllowedOrigins)
	if err != nil || p == nil || p.CaptureBodies == "none" {
		return nil
	}
	return &runCapture{runtime: r, session: id, limit: p.MaxTotalBytes, records: make(map[string]domain.CaptureRecord), bodies: make(map[string][]byte)}
}

func (b *runCapture) RetainPage(ctx context.Context, pageID string) {
	// A second address can reuse an existing digest at the exact byte limit.
	// Charge only previously unseen bodies below.
	if pageID == "" || len(b.records) >= domain.CaptureRecordLimit {
		b.truncated = true
		return
	}
	data, err := b.runtime.captureEvidence(ctx, b.session, true, pageID, nil)
	if err != nil || ctx.Err() != nil {
		b.truncated = true
		return
	}
	b.truncated = b.truncated || data.Truncated
	for _, rec := range data.Records {
		if rec.State != "complete" || rec.PageID != pageID {
			continue
		}
		if len(b.records) >= domain.CaptureRecordLimit {
			b.truncated = true
			break
		}
		if _, ok := b.bodies[rec.SHA256]; !ok {
			body, exists := data.Bodies[rec.SHA256]
			if !exists || int64(len(body)) > b.limit-b.stored {
				b.truncated = true
				continue
			}
			b.bodies[rec.SHA256] = body
			b.stored += int64(len(body))
		}
		b.records[rec.RequestID] = rec
	}
}

// RequestID is the diagnostic sequence number, unique for this Session.
// A retained response only substitutes for the CDP read. The final export
// still checks the current request proof, redactions, scope, hash and budget.
func (b *runCapture) find(rec domain.CaptureRecord) ([]byte, string, bool) {
	if b == nil {
		return nil, "", false
	}
	old, ok := b.records[rec.RequestID]
	if !ok || old.PageID != rec.PageID || old.URL != rec.URL || old.Resource != rec.Resource ||
		old.Method != rec.Method || old.Status != rec.Status || old.MIMEType != rec.MIMEType ||
		old.ContentEncoding != rec.ContentEncoding || old.DecodedBytes == nil || rec.DecodedBytes == nil ||
		*old.DecodedBytes != *rec.DecodedBytes {
		return nil, "", false
	}
	data, ok := b.bodies[old.SHA256]
	if !ok || int64(len(data)) != old.StoredBytes {
		return nil, "", false
	}
	return data, old.Representation, true
}

func (b *runCapture) Evidence(ctx context.Context) (*domain.ResponseEvidence, error) {
	result, err := b.runtime.captureEvidence(ctx, b.session, true, "", b)
	if err == nil {
		result.Truncated = result.Truncated || b.truncated
	}
	return result, err
}

func (b *runCapture) Close() {
	for _, body := range b.bodies {
		clear(body)
	}
	clear(b.bodies)
	clear(b.records)
	b.stored = 0
}
