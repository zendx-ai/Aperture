package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"fmt"
	"maps"
	"slices"
	"strings"
)

func appendUnique(v []string, s string) []string {
	if !slices.Contains(v, s) {
		v = append(v, s)
	}
	return v
}

// A list observation signature excludes timestamps: an unchanged cumulative
// row is identified by stable identity, list values/evidence and detail URL.
func listObservationSignature(row domain.CapturedRecord, spec domain.CollectionSpec) string {
	keys, valid := identityValues(row.Fields, spec.Identity)
	if !valid {
		return ""
	}
	// Detail reuse excludes missing evidence; persisted stable keys retain the
	// historical value-only rule even when a field has a MissingReason.
	for _, name := range spec.Identity {
		if row.Fields[name].MissingReason != "" {
			return ""
		}
	}
	fields := map[string]any{}
	for _, field := range spec.Fields {
		v, ok := row.Fields[field.Name]
		if !ok {
			return ""
		}
		fields[field.Name] = []any{v.Value, v.MissingReason, v.Truncated}
	}
	return hash(canonicalJSON([]any{keys, fields, row.DetailURL}))
}

func reusableDetailSignature(row domain.CapturedRecord, spec domain.CollectionSpec) string {
	if row.DetailURL == "" {
		return ""
	}
	for _, field := range spec.Detail.Fields {
		v, ok := row.Fields[field.Name]
		if !ok {
			return ""
		}
		// A pinned failure or skip is also evidence. Replaying an unchanged
		// row does not authorize enrichment or a new detail-budget charge.
		if strings.HasPrefix(v.MissingReason, "detail_") {
			continue
		}
		if v.SourceURL == "" || v.CapturedAt == "" {
			return ""
		}
	}
	return listObservationSignature(row, spec)
}

func markDetailUnavailable(row *domain.CapturedRecord, spec *domain.DetailSpec, reason string) {
	for _, field := range spec.Fields {
		row.Fields[field.Name] = domain.CapturedField{MissingReason: reason, Source: field.Source, SourceURL: domain.PublicURL(row.DetailURL)}
	}
}

func recordContentDigest(fields map[string]domain.CapturedField, destination string) string {
	values := map[string]*string{}
	for name, field := range fields {
		values[name] = field.Value
	}
	if destination == "" {
		return hash(canonicalJSON(values))
	}
	return hash(canonicalJSON([]any{values, destination}))
}

func (w *Workspace) commitRunPageLocked(r *domain.Run, c domain.PageCapture, digest string) (*runStop, error) {
	existing, e := w.store.AllRunRecords(r.ID)
	if e != nil {
		return nil, e
	}
	byID := map[string]bool{}
	byKey := map[string]bool{}
	for _, old := range existing {
		// Comparison keys are ephemeral: never rewrite saved IDs/digests,
		// including rows captured before destination-sensitive identity.
		byID[hash([]byte(old.SourceKey+":"+recordContentDigest(old.Fields, old.DetailURL)))] = true
		byKey[old.SourceKey] = true
	}
	newRows := []domain.CapturedRecord{}
	stop := ""
	for i, row := range c.Records {
		row, missing := normalizeRecord(row, c, r.Config.Collection.Identity, r.Progress.Pages+1, i)
		if byID[row.ID] {
			r.Progress.Duplicates++
			continue
		}
		if byKey[row.SourceKey] {
			row.Conflict = true
			r.Progress.Conflicts++
			row.KeyStatus = "conflict"
		}
		size := int64(len(canonicalJSON(row)))
		if r.Progress.Bytes+size > r.Config.Limits.MaxBytes {
			stop = "byte_limit"
			break
		}
		if r.Progress.Records >= r.Config.Limits.MaxRecords {
			stop = "record_limit"
			break
		}
		r.Progress.Missing += missing
		r.Progress.Bytes += size
		r.Progress.Records++
		byID[row.ID] = true
		byKey[row.SourceKey] = true
		newRows = append(newRows, row)
	}
	r.Progress.Pages++
	r.Progress.Stage = "collecting"
	r.Result.Revision++
	r.Result.Completeness = "partial"
	for _, issue := range c.Issues {
		r.Result.Issues = appendUnique(r.Result.Issues, issue)
	}
	if r.Cursor == nil {
		r.Cursor = &domain.RunCursor{Visited: []string{}, PageDigests: []string{}}
	}
	r.Cursor.URL = domain.PublicURL(c.URL)
	r.Cursor.NextURL = domain.PublicURL(c.NextURL)
	r.Cursor.PageSequence = r.Progress.Pages
	r.Cursor.Visited = append(r.Cursor.Visited, domain.PublicURL(c.URL))
	r.Cursor.PageDigests = append(r.Cursor.PageDigests, digest)
	if c.Truncated && stop == "" {
		stop = "capture_limit"
		if r.Progress.Records >= r.Config.Limits.MaxRecords {
			stop = "record_limit"
		}
	}
	outcome := collectionPageOutcome(*r, c, stop)
	if outcome != nil && outcome.To == domain.RunCompleted {
		// Save the completion marker in the same transaction as the last
		// page. A pause, restart or takeover during export cannot require
		// another source visit to finalize the already collected results.
		r.Cursor.CollectionStop = outcome.Reason
		if archivePending(*r) {
			r.Progress.Stage = "archiving"
		}
	}
	prepared := *r
	updated, applied, err := w.updateRunLocked(r.ID, atEpoch(r.Epoch, domain.RunRunning), func(r *domain.Run) error { *r = prepared; return nil }, func(tx *store.Tx, current domain.Run) error {
		for _, row := range newRows {
			if e := tx.AddRunRecord(r.ID, row); e != nil {
				return e
			}
		}
		if e := tx.AddRunPage(r.ID, r.Progress.Pages, map[string]any{"sourceUrl": domain.PublicURL(c.URL), "capturedAt": c.CapturedAt, "rows": len(newRows), "nextUrl": domain.PublicURL(c.NextURL)}); e != nil {
			return e
		}
		return tx.AddRunEvent(runEvent(*r, "page-committed", fmt.Sprintf("Captured page %d; %d saved records.", r.Progress.Pages, r.Progress.Records)))
	})
	if err == nil && !applied {
		err = fail("run_state_conflict", "Run control changed.", 409)
	}
	if applied {
		*r = updated
	}
	return outcome, err
}

func pageContentDigest(c domain.PageCapture) string {
	rows := make([]map[string]any, 0, len(c.Records))
	for _, row := range c.Records {
		fields := map[string]any{}
		for key, field := range row.Fields {
			fields[key] = []any{field.Value, field.MissingReason, field.Truncated}
		}
		rows = append(rows, map[string]any{"fields": fields, "detailUrl": row.DetailURL})
	}
	return hash(canonicalJSON(rows))
}

func identityValues(fields map[string]domain.CapturedField, identity []string) ([]string, bool) {
	keys := []string{}
	for _, name := range identity {
		value, ok := fields[name]
		if !ok || value.Value == nil || *value.Value == "" || value.Truncated {
			return nil, false
		}
		keys = append(keys, *value.Value)
	}
	return keys, true
}

func normalizeRecord(row domain.CapturedRecord, c domain.PageCapture, identity []string, pageSequence, index int) (domain.CapturedRecord, int) {
	row.Fields = maps.Clone(row.Fields)
	missing := 0
	row.SourceURL = domain.PublicURL(c.URL)
	row.CapturedAt = c.CapturedAt
	row.PageID = c.PageID
	row.Revision = c.Revision
	row.PageSequence = pageSequence
	for k, v := range row.Fields {
		if v.SourceURL == "" {
			v.SourceURL = domain.PublicURL(c.URL)
			v.CapturedAt = c.CapturedAt
			row.Fields[k] = v
		}
		if v.MissingReason != "" || v.Truncated {
			missing++
		}
	}
	row.ContentDigest = recordContentDigest(row.Fields, row.DetailURL)
	keys, valid := identityValues(row.Fields, identity)
	row.KeyStatus = "stable"
	if valid {
		row.SourceKey = hash(canonicalJSON(keys))
	} else {
		row.SourceKey = hash(canonicalJSON([]any{c.URL, index, row.ContentDigest}))
		row.KeyStatus = "missing"
		missing++
	}
	row.ID = hash([]byte(row.SourceKey + ":" + row.ContentDigest))
	return row, missing
}
