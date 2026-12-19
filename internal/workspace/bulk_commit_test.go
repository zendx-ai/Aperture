package workspace_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestBulkProfileCommitAndReceiptStayTogether(t *testing.T) {
	for _, action := range []string{"setGroup", "assignProxies", "trash"} {
		for _, failure := range []string{"receipt", "progress"} {
			t.Run(action+"/"+failure, func(t *testing.T) {
				dir := t.TempDir()
				w, err := workspace.New(dir, newFake())
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Profile"})}, human).Data.Profile
				params := map[string]any{}
				if action == "trash" {
					run(t, w, domain.Command{Type: "profile.trash", ProfileID: profile.ID}, human)
				} else if action == "setGroup" {
					params["groupId"] = run(t, w, domain.Command{Type: "group.create", Input: raw(map[string]any{"name": "Team"})}, human).Data.Group.ID
				} else {
					params["proxyId"] = run(t, w, domain.Command{Type: "proxy.create", RequestID: "proxy", Input: raw(map[string]any{"name": "Saved", "line": "http://proxy.test:8080"})}, human).Data.Proxy.ID
				}
				db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				trigger := "BEFORE INSERT ON requests WHEN NEW.id LIKE 'bulkitem:%'"
				if failure == "progress" {
					trigger = "BEFORE INSERT ON documents WHEN NEW.kind='bulk' AND EXISTS (SELECT 1 FROM documents WHERE kind='bulk')"
				}
				if _, err = db.Exec("CREATE TRIGGER reject_write " + trigger + " BEGIN SELECT RAISE(ABORT,'write failure'); END;"); err != nil {
					t.Fatal(err)
				}
				cmd := domain.Command{Type: "profile.bulk", RequestID: "bulk", Input: raw(map[string]any{"profileIds": []string{profile.ID}, "action": action, "params": params})}
				op := run(t, w, cmd, human).Data.Bulk
				if failure == "receipt" {
					if finished := waitBulkSettled(t, w, op.ID); finished.Counts.Failed != 1 {
						t.Fatalf("missing receipt reported as success: %+v", finished.Counts)
					}
				} else {
					deadline := time.Now().Add(5 * time.Second)
					for {
						var n int
						if err = db.QueryRow("SELECT COUNT(*) FROM requests WHERE id=?", "bulkitem:"+op.ID+":"+profile.ID).Scan(&n); err != nil {
							t.Fatal(err)
						}
						if n == 1 {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("receipt was not committed")
						}
						time.Sleep(10 * time.Millisecond)
					}
				}
				if err = w.Close(); err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("DROP TRIGGER reject_write"); err != nil {
					t.Fatal(err)
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
				restored, err := workspace.New(dir, newFake())
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close()
				result := run(t, restored, cmd, human).Data.Bulk
				st, err := restored.State(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				// The trash case starts already trashed. It still needs a
				// receipt even though there is no new profile change.
				applied := false
				if action != "trash" {
					saved := st.Profiles[0]
					applied = saved.GroupID != nil || saved.ProxyID != nil
				}
				want := "succeeded"
				if failure == "receipt" {
					want = "failed"
				}
				if result.ID != op.ID || applied != (failure == "progress" && action != "trash") || result.Items[0].Status != want || result.Status != want {
					t.Fatalf("profile change=%v, bulk=%s, item=%+v", applied, result.Status, result.Items[0])
				}
			})
		}
	}
}
