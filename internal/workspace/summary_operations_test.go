package workspace_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestOperationSummaryAndAppendStablePages(t *testing.T) {
	w, db, _ := summaryFixture(t, 100)
	for _, status := range []string{"running", "waiting", "uncertain"} {
		op := domain.Operation{ID: status, Status: status, CreatedAt: "2025-01-01T00:00:00.000Z", SessionID: new("selected"), Summary: "https://person:secret@example.test/path", Detail: new("https://person:secret@example.test/path")}
		if _, err := db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)", op.ID, op.CreatedAt, op.Status, *op.SessionID, string(raw(op))); err != nil {
			t.Fatal(err)
		}
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.OperationCount != 103 || state.OperationsOmitted != 50 || len(state.Operations) != 53 {
		t.Fatalf("state window: total=%d omitted=%d shown=%d", state.OperationCount, state.OperationsOmitted, len(state.Operations))
	}
	if strings.Contains(string(raw(state)), "person:secret") {
		t.Fatal("state leaked credentials")
	}
	seen := map[string]bool{}
	cursor := ""
	previous := ""
	for page := 0; ; page++ {
		out := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]any{"limit": 17, "cursor": cursor})}, agent)
		var data struct {
			Page domain.OperationPage `json:"operations"`
		}
		if err := json.Unmarshal(raw(out.Data), &data); err != nil {
			t.Fatal(err)
		}
		for _, op := range data.Page.Items {
			key := op.CreatedAt + ":" + op.ID
			if seen[op.ID] || previous != "" && key >= previous {
				t.Fatalf("repeated or unordered operation %s", op.ID)
			}
			if strings.Contains(string(raw(op)), "person:secret") {
				t.Fatal("history leaked credentials")
			}
			seen[op.ID] = true
			previous = key
		}
		if page == 0 {
			op := domain.Operation{ID: "later", Status: "succeeded", CreatedAt: "2026-10-10T00:00:00.000Z"}
			if _, err := db.Exec("INSERT INTO operations(id,created_at,status,data) VALUES(?,?,?,?)", op.ID, op.CreatedAt, op.Status, string(raw(op))); err != nil {
				t.Fatal(err)
			}
		}
		cursor = data.Page.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) != 103 || seen["later"] {
		t.Fatalf("unstable history: %d entries", len(seen))
	}
	filtered := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]any{"status": "uncertain", "sessionId": "selected"})}, agent).Data.Operations
	if len(filtered.Items) != 1 || filtered.Items[0].ID != "uncertain" || filtered.NextCursor != "" {
		t.Fatalf("filter: %+v", filtered)
	}
}

func TestPagedReadValidationAndCursorScope(t *testing.T) {
	w, _, _ := summaryFixture(t, 2)
	page := run(t, w, domain.Command{Type: "collection.records", CollectionID: "collection-00", Input: raw(map[string]any{"limit": 1})}, agent).Data.CollectionRecords
	for _, c := range []domain.Command{
		{Type: "collection.records", CollectionID: "collection-01", Input: raw(map[string]any{"cursor": page.NextCursor})},
		{Type: "operation.list", Input: raw(map[string]any{"cursor": page.NextCursor})},
	} {
		if _, err := w.Execute(context.Background(), c, agent); code(err) != "cursor_invalid" {
			t.Fatalf("cursor scope accepted: %v", err)
		}
	}
	for _, kind := range []string{"collection.records", "operation.list"} {
		for _, limit := range []int{0, -1, 501} {
			c := domain.Command{Type: kind, Input: raw(map[string]any{"limit": limit})}
			if kind == "collection.records" {
				c.CollectionID = "collection-00"
			}
			if _, err := w.Execute(context.Background(), c, agent); code(err) != "validation_error" {
				t.Fatalf("limit %d accepted: %v", limit, err)
			}
		}
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "collection.records", CollectionID: "missing"}, agent); code(err) != "collection_not_found" {
		t.Fatalf("missing collection: %v", err)
	}
	page = run(t, w, domain.Command{Type: "collection.records", CollectionID: "collection-00"}, agent).Data.CollectionRecords
	if len(page.Items) != 100 {
		t.Fatalf("default limit: %d", len(page.Items))
	}
	op := run(t, w, domain.Command{Type: "operation.list", Input: raw(map[string]any{"limit": 1})}, agent).Data.Operations
	if _, err := w.Execute(context.Background(), domain.Command{Type: "operation.list", Input: raw(map[string]any{"cursor": op.NextCursor, "status": "failed"})}, agent); code(err) != "cursor_invalid" {
		t.Fatalf("filter cursor reused: %v", err)
	}
}

func TestCollectionCaptureReturnsSummaryAndCounts(t *testing.T) {
	w, _, _ := summaryFixture(t, 0)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	// The fixture runtime has no rows, so zero counts must remain explicit.
	out := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{})}, human)
	var data map[string]json.RawMessage
	if err := json.Unmarshal(raw(out.Data), &data); err != nil {
		t.Fatal(err)
	}
	if string(data["added"]) != "0" || string(data["duplicates"]) != "0" || strings.Contains(string(data["collection"]), `"records"`) {
		t.Fatalf("capture result: %s", raw(out.Data))
	}
}
