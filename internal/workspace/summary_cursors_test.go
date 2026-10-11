package workspace_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestStableTaskAndRunListCursors(t *testing.T) {
	for _, kind := range []string{"task", "run"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			insert := func(id string) {
				t.Helper()
				value := map[string]any{"id": id, "name": id, "status": "completed", "createdAt": "2026-10-10T00:00:00.000Z"}
				if _, err := db.Exec("INSERT INTO documents(kind,id,data) VALUES(?,?,?)", kind, id, string(raw(value))); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range []string{"a", "b", "c"} {
				insert(id)
			}
			cursor := ""
			seen := map[string]bool{}
			for page := 0; ; page++ {
				out := run(t, w, domain.Command{Type: kind + ".list", Input: raw(map[string]any{"limit": 1, "cursor": cursor})}, agent)
				var data map[string]struct {
					Items []struct {
						ID string `json:"id"`
					} `json:"items"`
					NextCursor string `json:"nextCursor"`
				}
				if err := json.Unmarshal(raw(out.Data), &data); err != nil {
					t.Fatal(err)
				}
				p := data[kind+"s"]
				for _, item := range p.Items {
					if seen[item.ID] {
						t.Fatalf("repeated %s after append", item.ID)
					}
					seen[item.ID] = true
				}
				if page == 0 {
					insert("new")
				}
				cursor = p.NextCursor
				if cursor == "" {
					break
				}
			}
			if len(seen) != 3 || seen["new"] {
				t.Fatalf("unstable result: %v", seen)
			}
		})
	}
}
