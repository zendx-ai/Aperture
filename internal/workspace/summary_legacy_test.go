package workspace_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestStateCollectionSummariesNormalizeLegacyExpectedCount(t *testing.T) {
	w, db, _ := summaryFixture(t, 0)
	for _, queries := range [][]*string{{nil}, {new("a"), new("b")}, {new("a"), new("a")}, {}} {
		c := domain.Collection{ID: "legacy", Query: "initial", ExpectedCount: new(12), TerminationReason: "Visible rows", Completeness: "partial"}
		for i, query := range queries {
			c.Records = append(c.Records, domain.CollectionRecord{ResearchRecord: domain.ResearchRecord{ID: string(rune('a' + i)), Text: "row"}, Query: query})
		}
		if _, err := db.Exec("INSERT OR REPLACE INTO documents(kind,id,data) VALUES('collection',?,?)", c.ID, string(raw(c))); err != nil {
			t.Fatal(err)
		}
		state, err := w.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var found *domain.CollectionSummary
		for _, item := range state.Collections {
			if item.ID == c.ID {
				found = &item
				break
			}
		}
		unknown := len(queries) == 1 && queries[0] == nil || len(queries) == 2 && *queries[0] != *queries[1]
		if found == nil || found.RecordCount != len(queries) {
			t.Fatalf("summary missing or wrong count: %+v", found)
		}
		if unknown {
			if found.ExpectedCount != nil || !strings.Contains(found.TerminationReason, "Expected count is unavailable for mixed or unrecorded capture queries.") {
				t.Fatalf("legacy summary claims an expected count: %+v", found)
			}
		} else if found.ExpectedCount == nil || *found.ExpectedCount != 12 || found.TerminationReason != c.TerminationReason {
			t.Fatalf("known query was changed: %+v", found)
		}
		page := run(t, w, domain.Command{Type: "collection.records", CollectionID: c.ID}, agent).Data.CollectionRecords
		if page.Total != len(queries) {
			t.Fatalf("records changed: %+v", page)
		}
		var saved domain.Collection
		var data string
		if err := db.QueryRow("SELECT data FROM documents WHERE kind='collection' AND id=?", c.ID).Scan(&data); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(data), &saved); err != nil {
			t.Fatal(err)
		}
		if saved.ExpectedCount == nil || *saved.ExpectedCount != 12 {
			t.Fatal("a state read rewrote private collection data")
		}
	}
}
