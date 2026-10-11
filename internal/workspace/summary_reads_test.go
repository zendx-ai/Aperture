package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func summaryFixture(t testing.TB, operations int) (*workspace.Workspace, *sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 20 {
		c := domain.Collection{ID: fmt.Sprintf("collection-%02d", i), Name: "Research", Query: "article", Completeness: "partial", CreatedAt: "2026-10-10T00:00:00.000Z", UpdatedAt: "2026-10-10T00:00:00.000Z"}
		for j := range 500 {
			c.Records = append(c.Records, domain.CollectionRecord{ResearchRecord: domain.ResearchRecord{ID: fmt.Sprintf("%d-%d", i, j), Text: "example.com (beta)+", SourceURL: "https://example.test/research", CapturedAt: c.CreatedAt}, Query: new(c.Query)})
		}
		if _, err = tx.Exec("INSERT INTO documents(kind,id,data) VALUES('collection',?,?)", c.ID, string(raw(c))); err != nil {
			t.Fatal(err)
		}
	}
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	query := "INSERT INTO documents(kind,id,data) VALUES('operation',?,?)"
	if version >= 4 {
		query = "INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)"
	}
	stmt, err := tx.Prepare(query)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for i := range operations {
		op := domain.Operation{ID: fmt.Sprintf("op-%06d", i), CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Second).Format("2006-01-02T15:04:05.000Z"), Status: "succeeded", Summary: "Saved operation"}
		args := []any{op.ID, string(raw(op))}
		if version >= 4 {
			args = []any{op.ID, op.CreatedAt, op.Status, nil, string(raw(op))}
		}
		if _, err = stmt.Exec(args...); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return w, db, dir
}

func BenchmarkSummaryState(b *testing.B) {
	w, _, _ := summaryFixture(b, 100000)
	for b.Loop() {
		state, err := w.State(context.Background())
		if err != nil || state.OperationCount != 100000 || len(state.Collections) != 20 {
			b.Fatalf("state: operations %d, collections %d, error %v", state.OperationCount, len(state.Collections), err)
		}
	}
}

func TestSummaryStateCost(t *testing.T) {
	w, _, dir := summaryFixture(t, 100000)
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	times := []time.Duration{}
	for range 5 {
		start := time.Now()
		state, err := w.State(context.Background())
		times = append(times, time.Since(start))
		if err != nil || len(state.Collections) != 20 {
			t.Fatalf("state: %v, collections %d", err, len(state.Collections))
		}
	}
	slices.Sort(times)
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/state", nil)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || !json.Valid(body) {
		t.Fatalf("state HTTP %d: %v", res.StatusCode, err)
	}
	t.Logf("100000 operations, 20 x 500 rows: State median=%s range=%s..%s HTTP bytes=%d", times[2], times[0], times[4], len(body))
	if times[4] >= 100*time.Millisecond || len(body) >= 300000 {
		t.Errorf("state exceeds budget: slowest=%s bytes=%d", times[4], len(body))
	}
}

func TestCollectionsSummaryAndAppendStablePages(t *testing.T) {
	w, db, _ := summaryFixture(t, 0)
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Collections []map[string]json.RawMessage `json:"collections"`
	}
	if err = json.Unmarshal(raw(state), &view); err != nil {
		t.Fatal(err)
	}
	for _, c := range view.Collections {
		if _, rows := c["records"]; rows || string(c["recordCount"]) != "500" {
			t.Fatalf("collection state contains rows or lacks count: records=%t recordCount=%s", rows, c["recordCount"])
		}
	}
	for i := range 20 {
		id := fmt.Sprintf("collection-%02d", i)
		seen := map[string]bool{}
		cursor := ""
		for pageIndex := 0; ; pageIndex++ {
			result := run(t, w, domain.Command{Type: "collection.records", CollectionID: id, Input: raw(map[string]any{"cursor": cursor, "limit": 100})}, agent)
			var data struct {
				Page struct {
					Items      []domain.CollectionRecord `json:"items"`
					NextCursor string                    `json:"nextCursor"`
					Total      int                       `json:"total"`
				} `json:"collectionRecords"`
			}
			if err = json.Unmarshal(raw(result.Data), &data); err != nil {
				t.Fatal(err)
			}
			for _, item := range data.Page.Items {
				if seen[item.ID] {
					t.Fatalf("repeated %s", item.ID)
				}
				seen[item.ID] = true
			}
			if pageIndex == 0 {
				row := domain.CollectionRecord{ResearchRecord: domain.ResearchRecord{ID: id + "-appended", Text: "Later row"}, Query: new("article")}
				if _, err = db.Exec("UPDATE documents SET data=json_insert(data,'$.records[#]',json(?)) WHERE kind='collection' AND id=?", string(raw(row)), id); err != nil {
					t.Fatal(err)
				}
			}
			cursor = data.Page.NextCursor
			if cursor == "" {
				if data.Page.Total != 501 {
					t.Fatalf("total %d", data.Page.Total)
				}
				break
			}
		}
		if len(seen) != 501 {
			t.Fatalf("read %d rows of %s", len(seen), id)
		}
	}
}
