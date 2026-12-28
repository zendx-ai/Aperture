package workspace

import (
	"aperture/internal/domain"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type pageInput struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type queryCursor struct {
	RunID    string `json:"runId"`
	After    int64  `json:"after"`
	Snapshot int64  `json:"snapshot"`
	Kind     string `json:"kind"`
}

func parsePage(raw json.RawMessage) (pageInput, error) {
	in := pageInput{Limit: 100}
	if len(raw) > 0 {
		if e := strict(raw, &in); e != nil {
			return in, e
		}
	}
	return in, in.validate()

}

func encodeCursor(v queryCursor) string {
	return base64.RawURLEncoding.EncodeToString(canonicalJSON(v))
}

func decodeCursor(raw, id, kind string) (queryCursor, error) {
	v := queryCursor{RunID: id, Kind: kind}
	if raw == "" {
		return v, nil
	}
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil || strict(b, &v) != nil || v.RunID != id || v.Kind != kind || v.After < 0 || v.Snapshot < 0 {
		return v, fail("cursor_invalid", "This cursor does not belong to the requested result.", 400)
	}
	return v, nil
}

func (w *Workspace) readRunRecords(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	if _, e := w.getRun(c.RunID); e != nil {
		return d, e
	}
	in, e := parsePage(c.Input)
	if e != nil {
		return d, e
	}
	cursor, e := decodeCursor(in.Cursor, c.RunID, "records")
	if e != nil {
		return d, e
	}
	items, last, snapshot, total, e := w.store.RunRecords(c.RunID, cursor.After, cursor.Snapshot, in.Limit)
	if e != nil {
		return d, e
	}
	page := domain.RecordPage{Items: items, Total: total, Snapshot: snapshot}
	if last < snapshot && len(items) > 0 {
		page.NextCursor = encodeCursor(queryCursor{RunID: c.RunID, Kind: "records", After: last, Snapshot: snapshot})
	}
	d.Records = &page
	return d, nil
}

func (w *Workspace) readRunEvents(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	if _, e := w.getRun(c.RunID); e != nil {
		return d, e
	}
	in, e := parsePage(c.Input)
	if e != nil {
		return d, e
	}
	cursor, e := decodeCursor(in.Cursor, c.RunID, "events")
	if e != nil {
		return d, e
	}
	items, total, e := w.store.RunEvents(c.RunID, cursor.After, in.Limit)
	if e != nil {
		return d, e
	}
	page := domain.EventPage{Items: items, Total: total}
	if len(items) == in.Limit {
		page.NextCursor = encodeCursor(queryCursor{RunID: c.RunID, Kind: "events", After: items[len(items)-1].Sequence})
	}
	d.Events = &page
	return d, nil
}

type listInput struct {
	pageInput
	Query  string `json:"query,omitempty"`
	TaskID string `json:"taskId,omitempty"`
	Status string `json:"status,omitempty"`
}

func parseList(raw json.RawMessage) (listInput, error) {
	in := listInput{pageInput: pageInput{Limit: 100}}
	if len(raw) > 0 {
		if e := strict(raw, &in); e != nil {
			return in, e
		}
	}
	if len(in.Query) > 1000 {
		return in, fail("validation_error", "Invalid list query or page limit.", 400)
	}
	return in, in.validate()
}

func paginate[T any](items []T, limit int, cursor queryCursor) domain.Page[T] {
	total := len(items)
	start := min(int(cursor.After), total)
	end := min(start+limit, total)
	page := domain.Page[T]{Items: items[start:end], Total: total}
	if end < total {
		page.NextCursor = encodeCursor(queryCursor{RunID: cursor.RunID, Kind: cursor.Kind, After: int64(end)})
	}
	return page
}

type resourceCursor struct {
	Kind      string `json:"kind"`
	Scope     string `json:"scope"`
	CreatedAt string `json:"createdAt"`
	ID        string `json:"id"`
}

func decodeResourceCursor(raw, kind, scope string) (resourceCursor, error) {
	v := resourceCursor{Kind: kind, Scope: scope}
	if raw == "" {
		return v, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || strict(b, &v) != nil || v.Kind != kind || v.Scope != scope || v.ID == "" {
		return v, fail("cursor_invalid", "This cursor does not belong to the requested result.", 400)
	}
	return v, nil
}
func encodeResourceCursor(v resourceCursor) string {
	return base64.RawURLEncoding.EncodeToString(canonicalJSON(v))
}
func keysetPage[T any](items []T, limit int, cursor resourceCursor, key func(T) (string, string)) domain.Page[T] {
	slices.SortFunc(items, func(a, b T) int {
		at, aid := key(a)
		bt, bid := key(b)
		if cmp := strings.Compare(bt, at); cmp != 0 {
			return cmp
		}
		return strings.Compare(bid, aid)
	})
	page := domain.Page[T]{Items: []T{}, Total: len(items)}
	for _, item := range items {
		at, id := key(item)
		if cursor.ID != "" && (at > cursor.CreatedAt || at == cursor.CreatedAt && id >= cursor.ID) {
			continue
		}
		if len(page.Items) == limit {
			lastAt, lastID := key(page.Items[len(page.Items)-1])
			page.NextCursor = encodeResourceCursor(resourceCursor{Kind: cursor.Kind, Scope: cursor.Scope, CreatedAt: lastAt, ID: lastID})
			break
		}
		page.Items = append(page.Items, item)
	}
	return page
}
func (w *Workspace) listTasks(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	in, e := parseList(c.Input)
	if e != nil {
		return d, e
	}
	cursor, e := decodeResourceCursor(in.Cursor, "task-list", in.Query)
	if e != nil {
		return d, e
	}
	tasks, e := w.store.TaskSummaries()
	if e != nil {
		return d, e
	}
	items := []domain.TaskSummary{}
	for _, t := range tasks {
		if in.Query == "" || strings.Contains(strings.ToLower(t.Name+" "+t.Description), strings.ToLower(in.Query)) {
			items = append(items, t)
		}
	}
	page := keysetPage(items, in.Limit, cursor, func(t domain.TaskSummary) (string, string) { return t.CreatedAt, t.ID })
	d.Tasks = &page
	return d, nil
}
func (w *Workspace) listRuns(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	in, e := parseList(c.Input)
	if e != nil {
		return d, e
	}
	scope := hash(canonicalJSON([]string{in.TaskID, in.Status, in.Query}))
	cursor, e := decodeResourceCursor(in.Cursor, "run-list", scope)
	if e != nil {
		return d, e
	}
	runs, e := w.store.RunSummaries()
	if e != nil {
		return d, e
	}
	items := []domain.RunSummary{}
	for _, r := range runs {
		if in.TaskID != "" && r.TaskID != in.TaskID || in.Status != "" && r.Status != domain.RunStatus(in.Status) || in.Query != "" && !strings.Contains(strings.ToLower(r.Name), strings.ToLower(in.Query)) {
			continue
		}
		items = append(items, r)
	}
	page := keysetPage(items, in.Limit, cursor, func(r domain.RunSummary) (string, string) { return r.CreatedAt, r.ID })
	d.Runs = &page
	return d, nil
}

func (w *Workspace) listOperations(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	var in struct {
		pageInput
		Status    string `json:"status,omitempty"`
		SessionID string `json:"sessionId,omitempty"`
	}
	in.Limit = 100
	if len(c.Input) > 0 {
		if e := strict(c.Input, &in); e != nil {
			return d, e
		}
	}
	if e := in.validate(); e != nil {
		return d, e
	}
	if len(in.SessionID) > 120 {
		return d, fail("validation_error", "Session ID must not exceed 120 bytes.", 400)
	}
	switch in.Status {
	case "", "running", "waiting", "uncertain", "succeeded", "failed":
	default:
		return d, fail("validation_error", "Choose running, waiting, uncertain, succeeded, or failed status.", 400)
	}
	scope := hash(canonicalJSON([]string{in.Status, in.SessionID}))
	cursor, e := decodeResourceCursor(in.Cursor, "operation-list", scope)
	if e != nil {
		return d, e
	}
	items, e := w.store.Operations(cursor.CreatedAt, cursor.ID, in.Status, in.SessionID, in.Limit+1)
	if e != nil {
		return d, e
	}
	page := domain.OperationPage{Items: items}
	if len(items) > in.Limit {
		page.Items = items[:in.Limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = encodeResourceCursor(resourceCursor{Kind: "operation-list", Scope: scope, CreatedAt: last.CreatedAt, ID: last.ID})
	}
	for i := range page.Items {
		page.Items[i] = publicOperation(page.Items[i])
	}
	d.Operations = &page
	return d, nil
}

func (w *Workspace) readCollectionRecords(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	in, e := parsePage(c.Input)
	if e != nil {
		return d, e
	}
	cursor, e := decodeCursor(in.Cursor, c.CollectionID, "collection-records")
	if e != nil {
		return d, e
	}
	items, total, found, e := w.store.CollectionRecords(c.CollectionID, cursor.After, in.Limit)
	if e != nil {
		return d, e
	}
	if !found {
		return d, fail("collection_not_found", "Collection not found.", 404)
	}
	for i := range items {
		items[i].SourceURL = domain.PublicURL(items[i].SourceURL)
		if items[i].Href != nil {
			items[i].Href = new(domain.PublicURL(*items[i].Href))
		}
	}
	page := domain.CollectionRecordPage{Items: items, Total: total}
	after := cursor.After + int64(len(items))
	if after < int64(total) && len(items) > 0 {
		page.NextCursor = encodeCursor(queryCursor{RunID: c.CollectionID, Kind: "collection-records", After: after})
	}
	d.CollectionRecords = &page
	return d, nil
}

func comparisonConfig(c domain.TaskConfig) string {
	c.Limits = domain.RunLimits{}
	c.InputMode = ""
	c.Formats = nil
	c.Capture = nil
	return hash(canonicalJSON(c))
}

func (w *Workspace) compareRun(c domain.Command) (domain.CommandData, error) {
	var d domain.CommandData
	var in struct {
		pageInput
		BaselineRunID string `json:"baselineRunId,omitempty"`
	}
	in.Limit = 100
	if len(c.Input) > 0 {
		if e := strict(c.Input, &in); e != nil {
			return d, e
		}
	}
	if e := in.validate(); e != nil {
		return d, e
	}
	r, e := w.getRun(c.RunID)
	if e != nil {
		return d, e
	}
	if in.BaselineRunID == "" {
		t, e := w.task(r.TaskID)
		if e != nil {
			return d, e
		}
		in.BaselineRunID = t.AcceptedRunID
	}
	out := domain.RunComparison{RunID: r.ID, BaselineRunID: in.BaselineRunID, Counts: map[string]int{"added": 0, "changed": 0, "unchanged": 0, "ambiguous": 0, "not-observed": 0, "removed": 0}, Changes: []domain.RunChange{}}
	d.Comparison = &out
	if in.BaselineRunID == "" {
		out.Reason = "No accepted baseline has been selected."
		return d, nil
	}
	base, e := w.getRun(in.BaselineRunID)
	if e != nil {
		return d, e
	}
	if r.ID == base.ID {
		out.Reason = "Choose a different baseline run."
		return d, nil
	}
	if comparisonConfig(r.Config) != comparisonConfig(base.Config) {
		out.Reason = "The source, parameters, key or field schema differ."
		return d, nil
	}
	if r.Identity.PageLoadingDigest != base.Identity.PageLoadingDigest {
		out.Reason = "The page loading settings differ. Choose a baseline collected with the same rules."
		return d, nil
	}
	out.Compatible = true
	current, e := w.store.AllRunRecords(r.ID)
	if e != nil {
		return d, e
	}
	old, e := w.store.AllRunRecords(base.ID)
	if e != nil {
		return d, e
	}
	a, b := map[string][]domain.CapturedRecord{}, map[string][]domain.CapturedRecord{}
	keys := map[string]bool{}
	for _, row := range old {
		a[row.SourceKey] = append(a[row.SourceKey], row)
		keys[row.SourceKey] = true
	}
	for _, row := range current {
		b[row.SourceKey] = append(b[row.SourceKey], row)
		keys[row.SourceKey] = true
	}
	changes := []domain.RunChange{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		before, after := a[k], b[k]
		change := domain.RunChange{Key: k}
		if len(before) > 0 {
			change.Before = new(before[0])
		}
		if len(after) > 0 {
			change.After = new(after[0])
		}
		switch {
		case len(before) > 1 || len(after) > 1 || len(before) > 0 && before[0].KeyStatus != "stable" || len(after) > 0 && after[0].KeyStatus != "stable":
			change.Kind = "ambiguous"
		case len(before) == 0:
			change.Kind = "added"
		case len(after) == 0:
			change.Kind = "not-observed"
			if r.Result.Completeness == "complete-within-scope" && base.Result.Completeness == "complete-within-scope" {
				change.Kind = "removed"
			}
		// Compare retained evidence, not the persisted digest-format version.
		// Historical IDs/digests remain valid exact references.
		case recordContentDigest(before[0].Fields, before[0].DetailURL) == recordContentDigest(after[0].Fields, after[0].DetailURL):
			change.Kind = "unchanged"
		default:
			change.Kind = "changed"
		}
		out.Counts[change.Kind]++
		changes = append(changes, change)
	}
	scope := fmt.Sprintf("%s:%d:%s:%d", r.ID, r.Result.Revision, base.ID, base.Result.Revision)
	cursor, e := decodeCursor(in.Cursor, scope, "comparison")
	if e != nil {
		return d, e
	}
	page := paginate(changes, in.Limit, cursor)
	out.Changes, out.NextCursor = page.Items, page.NextCursor
	return d, nil
}

func (in pageInput) validate() error {
	if in.Limit < 1 || in.Limit > 500 {
		return fail("validation_error", "Page limit must be between 1 and 500.", 400)
	}
	return nil
}
