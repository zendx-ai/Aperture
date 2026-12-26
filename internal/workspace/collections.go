package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func collectionQuery(records []domain.CollectionRecord, initial string) *string {
	if len(records) == 0 {
		return &initial
	}
	var first *string
	for i, r := range records {
		if i == 0 {
			first = r.Query
			continue
		}
		if (first == nil) != (r.Query == nil) || first != nil && r.Query != nil && *first != *r.Query {
			return nil
		}
	}
	return first
}
func normalizeCollection(c domain.Collection) domain.Collection {
	for i := range c.Records {
		r := &c.Records[i]
		r.SourceURL = domain.PublicURL(r.SourceURL)
		if r.Href != nil {
			v := domain.PublicURL(*r.Href)
			r.Href = &v
		}
	}
	c.ExpectedCount, c.TerminationReason = domain.NormalizeCollectionExpectedCount(c.ExpectedCount, c.TerminationReason, collectionQuery(c.Records, c.Query) != nil)
	if c.Records == nil {
		c.Records = []domain.CollectionRecord{}
	}
	return c
}
func recordKey(r domain.ResearchRecord) string {
	return hash(canonicalJSON(map[string]any{"text": r.Text, "href": r.Href, "sourceUrl": r.SourceURL, "parentId": r.ParentID}))
}

func (w *Workspace) extract(ctx context.Context, sessionID string, input domain.ExtractInput, p domain.Principal, lease *domain.Lease, target *domain.ExpectedTarget) (domain.CommandData, error) {
	var d domain.CommandData
	generation, grantErr := w.grant(sessionID, p, lease)
	if grantErr != nil {
		return d, grantErr
	}
	m := w.lock(sessionID)
	m.Lock()
	defer m.Unlock()
	ctx, grantErr = w.guardExpectedTarget(ctx, sessionID, target, p, lease)
	if grantErr != nil {
		return d, grantErr
	}
	inputCtx, cancel, grantErr := w.beginInput(ctx, sessionID, p, generation, lease)
	if grantErr != nil {
		return d, grantErr
	}
	defer cancel()
	session, err := w.running(sessionID)
	if err != nil {
		return d, err
	}
	limit := 200
	if input.Limit != nil {
		limit = *input.Limit
	}
	if limit < 1 || limit > domain.ExtractionMaxRecords || !validSelector(input.Selector) || textLength(input.Name) > 200 || textLength(input.Query) > 4000 || input.ExpectedCount != nil && (*input.ExpectedCount < 0 || *input.ExpectedCount > domain.ExtractionMaxExpectedCount) {
		return d, fail("invalid_extraction", "Collection settings are invalid.", 400)
	}
	input.Limit = &limit
	capture, err := w.runtime.Extract(inputCtx, sessionID, input)
	if err == nil {
		err = inputCtx.Err()
	}
	if err != nil {
		return d, asError(err)
	}
	if err = w.checkGeneration(sessionID, p, generation, lease); err != nil {
		return d, err
	}
	w.collectionMu.Lock()
	defer w.collectionMu.Unlock()
	var previous *domain.Collection
	if input.CollectionID != "" {
		p, e := w.collection(input.CollectionID)
		if e != nil {
			return d, e
		}
		if p.ProfileID != session.ProfileID {
			return d, fail("collection_profile_mismatch", "Append records using the collection’s profile.", 409)
		}
		previous = &p
	}
	w.touch(sessionID)
	query := input.Query
	if query == "" {
		query = input.Selector
	}
	if query == "" {
		query = "Visible page content"
	}
	at := now()
	c := domain.Collection{ID: newID(), Name: input.Name, ProfileID: session.ProfileID, Query: query, Records: []domain.CollectionRecord{}, Completeness: "partial", TerminationReason: "Visible matching content only. Pagination and hidden records were not traversed.", CreatedAt: at, UpdatedAt: at}
	if c.Name == "" {
		c.Name = "Visible research"
	}
	if previous != nil {
		c = *previous
		c.UpdatedAt = at
		c.TerminationReason = "Visible matching content only. Pagination and hidden records were not traversed."
	}
	c.TerminationReason += " Record text is bounded to 8,000 UTF-16 code units."
	seen := map[string]bool{}
	for _, r := range c.Records {
		seen[recordKey(r.ResearchRecord)] = true
		c.TextClipped = c.TextClipped || r.Truncated
	}
	added, duplicates, captured := 0, 0, 0
	for _, r := range capture.Records {
		if captured >= limit {
			break
		}
		if strings.TrimSpace(r.Text) == "" && r.Href == nil {
			continue
		}
		captured++
		// Truncation can make a longer match look identical to an earlier
		// complete record. Preserve the loss without changing that record.
		c.TextClipped = c.TextClipped || r.Truncated
		r.SourceURL = domain.PublicURL(r.SourceURL)
		if r.Href != nil {
			v := domain.PublicURL(*r.Href)
			r.Href = &v
		}
		if r.CapturedAt == "" {
			r.CapturedAt = at
		}
		key := recordKey(r)
		if seen[key] {
			duplicates++
			continue
		}
		seen[key] = true
		added++
		r.ID = key
		c.Records = append(c.Records, domain.CollectionRecord{ResearchRecord: r, Query: &query})
	}
	c.OmittedByReadLimit = c.OmittedByReadLimit || capture.OmittedByReadLimit
	if c.OmittedByReadLimit {
		c.TerminationReason += " Some matches were omitted because the text or node limit was reached before readable content. Use a narrower selector."
	}
	if c.TextClipped {
		c.TerminationReason += " One or more records were clipped by the text or node limit."
	}
	if captured >= limit {
		c.TerminationReason += " This capture reached its record limit; additional matching content may remain."
	}
	scope := collectionQuery(c.Records, c.Query)
	var oldScope *string
	if previous != nil {
		oldScope = collectionQuery(previous.Records, previous.Query)
	}
	if scope != nil && *scope == query && input.ExpectedCount != nil {
		c.ExpectedCount = input.ExpectedCount
	} else if scope != nil && oldScope != nil && *scope == *oldScope && previous != nil {
		c.ExpectedCount = previous.ExpectedCount
	} else {
		c.ExpectedCount = nil
	}
	if input.ExpectedCount != nil && (scope == nil || *scope != query) {
		c.TerminationReason += " Supplied expected count was not applied because it does not cover the saved records' query context."
	}
	if scope == nil {
		c.TerminationReason += " Expected count is unavailable for mixed or unrecorded capture queries."
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	if actual, e := w.grantLocked(sessionID, p, lease); e != nil || actual != generation {
		if e != nil {
			return d, e
		}
		return d, fail("stale_lease", "Control changed before capture committed.", 409)
	}
	if err = w.store.Set("collection", c.ID, c, nil); err != nil {
		return d, err
	}
	summary := summarizeCollection(c)
	d.Collection, d.Added, d.Duplicates = &summary, &added, &duplicates
	return d, nil
}
func (w *Workspace) saveArtifact(name, kind string, profileID *string, owner *domain.ArtifactOwner, mime string, data []byte) (*domain.Artifact, error) {
	id := newID()
	path := filepath.Join(w.dataDir, "artifacts", id)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	a := domain.Artifact{ID: id, Name: filepath.Base(name), Kind: kind, ProfileID: profileID, Owner: owner, MIMEType: mime, Bytes: int64(len(data)), CreatedAt: now()}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("artifact", id, a, nil); err != nil {
			return err
		}
		return tx.Set("artifact-path", id, path, nil)
	}); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return &a, nil
}
func (w *Workspace) runtimeArtifact(source domain.RuntimeArtifact, profileID string) (*domain.Artifact, error) {
	root, e := filepath.EvalSymlinks(filepath.Join(w.dataDir, "artifacts"))
	if e != nil {
		return nil, e
	}
	path, e := filepath.EvalSymlinks(source.Path)
	if e != nil {
		return nil, e
	}
	rel, e := filepath.Rel(root, path)
	if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return nil, fail("invalid_artifact", "The browser returned an artifact outside its private directory.", 500)
	}
	info, e := os.Stat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() {
		return nil, fail("invalid_artifact", "The browser artifact is not a file.", 500)
	}
	os.Chmod(path, 0600)
	a := domain.Artifact{ID: newID(), Name: filepath.Base(source.Name), Kind: "recording", SkippedFrames: source.SkippedFrames, ProfileID: &profileID, Owner: &domain.ArtifactOwner{Kind: "profile", ID: profileID}, MIMEType: source.MIMEType, Bytes: info.Size(), CreatedAt: now()}
	if e = w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("artifact", a.ID, a, nil); err != nil {
			return err
		}
		return tx.Set("artifact-path", a.ID, path, nil)
	}); e != nil {
		return nil, e
	}
	return &a, nil
}

var exportFilename = regexp.MustCompile(`[^\p{L}\p{N}_-]`)

func csvCell(v string) string {
	trim := strings.TrimLeft(v, " \t\r\n\x00")
	if strings.HasPrefix(trim, "=") || strings.HasPrefix(trim, "+") || strings.HasPrefix(trim, "@") || strings.HasPrefix(trim, "-") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") || strings.HasPrefix(v, "\n") {
		return "'" + v
	}
	return v
}
func csvEscape(v string) string { return `"` + strings.ReplaceAll(csvCell(v), `"`, `""`) + `"` }
func markdownEscape(v string) string {
	v = strings.ReplaceAll(v, "<", "&lt;")
	for _, mark := range []string{"\\", "`", "|"} {
		v = strings.ReplaceAll(v, mark, "\\"+mark)
	}
	return markdownLineStart.ReplaceAllString(v, `${1}\${2}`)
}

var markdownLineStart = regexp.MustCompile(`(?m)^([ \t]*)([#>\-])`)

func (w *Workspace) exportCollection(collectionID, format string) (*domain.Artifact, error) {
	c, err := w.collection(collectionID)
	if err != nil {
		return nil, err
	}
	var content, mime, ext string
	switch format {
	case "json":
		b, _ := json.MarshalIndent(c, "", "  ")
		content = string(b)
		mime = "application/json"
		ext = "json"
	case "csv":
		var b strings.Builder
		b.WriteRune('\ufeff')
		heads := []string{"text", "href", "sourceUrl", "capturedAt", "parentId", "query", "queryRecorded", "completeness", "boundary"}
		writeRow := func(cells []string) {
			for i, cell := range cells {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(csvEscape(cell))
			}
		}
		writeRow(heads)
		for _, r := range c.Records {
			b.WriteString("\r\n")
			href, parent, query := "", "", ""
			if r.Href != nil {
				href = *r.Href
			}
			if r.ParentID != nil {
				parent = *r.ParentID
			}
			recorded := "false"
			if r.Query != nil {
				query = *r.Query
				recorded = "true"
			}
			cells := []string{r.Text, href, r.SourceURL, r.CapturedAt, parent, query, recorded, c.Completeness, c.TerminationReason}
			writeRow(cells)
		}
		content = b.String()
		mime = "text/csv; charset=utf-8"
		ext = "csv"
	case "markdown":
		var b strings.Builder
		b.WriteString("# " + markdownEscape(c.Name) + "\n\nInitial query: " + markdownEscape(c.Query) + "\n\nCoverage: " + c.Completeness + ". " + c.TerminationReason + "\n\n")
		for i, r := range c.Records {
			if i > 0 {
				b.WriteString("\n\n")
			}
			query := "Not recorded (legacy)"
			if r.Query != nil {
				query = markdownEscape(*r.Query)
			}
			b.WriteString("- " + markdownEscape(r.Text) + "\n  Source: " + markdownEscape(r.SourceURL) + "\n  Captured: " + r.CapturedAt + "\n  Query: " + query)
			if r.Href != nil {
				b.WriteString("\n  Link: " + markdownEscape(*r.Href))
			}
		}
		content = b.String()
		mime = "text/markdown; charset=utf-8"
		ext = "md"
	default:
		return nil, fail("invalid_export", "Choose JSON, CSV, or Markdown.", 400)
	}
	name := exportFilename.ReplaceAllString(c.Name, "_")
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	return w.saveArtifact(name+"."+ext, format, &c.ProfileID, &domain.ArtifactOwner{Kind: "collection", ID: c.ID}, mime, []byte(content))
}

func summarizeCollection(c domain.Collection) domain.CollectionSummary {
	c = normalizeCollection(c)
	return domain.CollectionSummary{
		ID: c.ID, Name: c.Name, ProfileID: c.ProfileID, Query: c.Query,
		RecordCount: len(c.Records), ExpectedCount: c.ExpectedCount,
		Completeness: c.Completeness, TerminationReason: c.TerminationReason,
		TextClipped: c.TextClipped, OmittedByReadLimit: c.OmittedByReadLimit,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}
