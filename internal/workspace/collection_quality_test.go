package workspace_test

import (
	"os"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestCollectionLimitCountsUsefulRecords(t *testing.T) {
	b := newFake()
	b.records = []domain.ResearchRecord{{Text: "  \n "}, {Text: ""}, {Text: "First", SourceURL: "https://example.test/"}, {Href: new("https://example.test/link"), SourceURL: "https://example.test/"}, {Text: "Beyond the limit"}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Research"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	result := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{Limit: new(2), Query: "fixture", ExpectedCount: new(3)})}, human).Data
	if result.Collection.RecordCount != 2 || *result.Added != 2 || result.Collection.ExpectedCount == nil || *result.Collection.ExpectedCount != 3 {
		t.Fatalf("useful bounded capture: %+v", result)
	}
	if result.Collection.Completeness != "partial" || !strings.Contains(result.Collection.TerminationReason, "limit") || !strings.Contains(result.Collection.TerminationReason, "8,000") {
		t.Fatalf("missing bounds: %+v", result.Collection)
	}
	rows := run(t, w, domain.Command{Type: "collection.records", CollectionID: result.Collection.ID}, human).Data.CollectionRecords.Items
	if rows[0].Text != "First" || rows[1].Href == nil || *rows[1].Href != "https://example.test/link" || rows[0].Query == nil || *rows[0].Query != "fixture" {
		t.Fatalf("fields or provenance lost: %+v", rows)
	}
	appended := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{CollectionID: result.Collection.ID, Limit: new(2), Query: "fixture"})}, human).Data
	if *appended.Added != 0 || *appended.Duplicates != 2 || appended.Collection.RecordCount != 2 || appended.Collection.ExpectedCount == nil || *appended.Collection.ExpectedCount != 3 {
		t.Fatalf("append bounds/provenance changed: %+v", appended)
	}
	b.records = []domain.ResearchRecord{{Text: "Another capture", SourceURL: "https://example.test/"}}
	mixed := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{CollectionID: result.Collection.ID, Query: "another query", ExpectedCount: new(1)})}, human).Data.Collection
	if mixed.RecordCount != 3 || mixed.ExpectedCount != nil || !strings.Contains(mixed.TerminationReason, "mixed") {
		t.Fatalf("mixed query applied an unrelated expected count: %+v", mixed)
	}
	rows = run(t, w, domain.Command{Type: "collection.records", CollectionID: result.Collection.ID}, human).Data.CollectionRecords.Items
	if rows[0].Query == nil || *rows[0].Query != "fixture" || rows[2].Query == nil || *rows[2].Query != "another query" {
		t.Fatalf("append replaced first capture provenance: %+v", rows)
	}
}

func TestAppendedCollectionKeepsClippingEvidence(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	capture := func(id string, record domain.ResearchRecord) *domain.CollectionSummary {
		b.records = []domain.ResearchRecord{record}
		return run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{CollectionID: id})}, human).Data.Collection
	}
	first := capture("", domain.ResearchRecord{Text: "Beginning", Truncated: true})
	second := capture(first.ID, domain.ResearchRecord{Text: "Entire article"})
	third := capture(second.ID, domain.ResearchRecord{Text: "Entire article"})
	if third.RecordCount != 2 || strings.Count(third.TerminationReason, "were clipped") != 1 {
		t.Error("appending a short record or duplicate lost the original clipping warning")
	}
	for _, format := range []string{"json", "csv", "markdown"} {
		artifact := run(t, w, domain.Command{Type: "collection.export", CollectionID: first.ID, Format: format}, human).Data.Artifact
		path, _, _, err := w.ArtifactFile(artifact.ID)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), "were clipped") {
			t.Errorf("%s export lost the clipping warning", format)
		}
	}
	t.Run("clipped duplicates retain coverage without rewriting the original record", func(t *testing.T) {
		boundary := strings.Repeat("a", 8000)
		collection := capture("", domain.ResearchRecord{Text: boundary})
		dup := capture(collection.ID, domain.ResearchRecord{Text: boundary, Truncated: true})
		if dup.RecordCount != 1 || !strings.Contains(dup.TerminationReason, "were clipped") {
			t.Fatal("missing immediate warning for a clipped duplicate")
		}
		later := capture(collection.ID, domain.ResearchRecord{Text: "Unrelated"})
		if later.RecordCount != 2 || !later.TextClipped || strings.Count(later.TerminationReason, "were clipped") != 1 {
			t.Fatal("append lost the warning about a clipped duplicate")
		}
		rows := run(t, w, domain.Command{Type: "collection.records", CollectionID: collection.ID}, human).Data.CollectionRecords.Items
		if rows[0].Truncated || rows[0].Text != boundary {
			t.Fatal("duplicate changed the first record")
		}
	})
}
