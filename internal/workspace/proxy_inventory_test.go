package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"bytes"
	"fmt"
	"slices"
	"testing"
)

func TestProxyInventoryPagesAndStateAgree(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	list := func(cursor string, limit *int) *domain.ProxyPage {
		t.Helper()
		return run(t, w, domain.Command{Type: "proxy.list", Limit: limit, Cursor: cursor, OmitState: true}, human).Data.Proxies
	}
	if empty := list("", nil); empty.Items == nil || len(empty.Items) > 0 || empty.Total != 0 || empty.NextCursor != "" {
		t.Fatal("empty proxy list must contain an empty array")
	}
	lines := make([]string, 503)
	for i := range lines {
		lines[i] = fmt.Sprintf("http://local:private-placeholder@inventory-%d.invalid:8080", i)
	}
	pasted := run(t, w, domain.Command{Type: "proxy.paste", RequestID: "page-fixture", Input: raw(map[string]any{"lines": lines})}, human)
	ids := make([]string, len(lines))
	for _, item := range pasted.Data.PasteOutcomes {
		if item.Status != "created" {
			t.Fatal("fixture proxy was not saved")
		}
		ids[item.Index] = item.ID
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	state := pasted.State
	head := list("", new(500))
	if head.Total != len(ids) || len(head.Items) != 500 || head.NextCursor == "" || !state.ProxiesTruncated || state.ProxyCount != len(ids) || len(state.Proxies) != 500 || len(list("", nil).Items) != 100 {
		t.Fatal("wrong limit, count or cursor")
	}
	for i, p := range head.Items {
		if p.ID != ids[i] || state.Proxies[i].ID != p.ID || !p.HasPassword || !p.HasUsername || p.Tags == nil {
			t.Fatalf("unexpected public metadata at index %d", i)
		}
	}
	if bytes.Contains(raw(head), []byte("private-placeholder")) {
		t.Fatal("credential appeared in a proxy page")
	}
	// Delete the cursor row. Its value must still identify the same boundary.
	run(t, w, domain.Command{Type: "proxy.delete", ProxyID: ids[499]}, human)
	run(t, w, domain.Command{Type: "proxy.create", RequestID: "later", Input: raw(map[string]any{"name": "New", "line": "http://new.invalid:8080"})}, human)
	tail := list(head.NextCursor, new(3))
	if len(tail.Items) != 3 || tail.Total != len(ids) || tail.NextCursor != "" {
		t.Fatal("wrong end of inventory")
	}
	for i, item := range tail.Items {
		if item.ID != ids[500+i] {
			t.Fatal("a later insertion or deletion shifted the remaining page")
		}
	}
}
