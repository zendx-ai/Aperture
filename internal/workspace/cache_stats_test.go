package workspace_test

import (
	"context"
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestPublicCacheStatsAreReadOnlyAndEmptyAtStartup(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	got, err := w.Execute(t.Context(), domain.Command{Type: "cache.stats", OmitState: true}, agent)
	if err != nil {
		t.Fatalf("cache statistics unavailable: %v", err)
	}
	if got.State != nil || domain.CommandAuthority("cache.stats") != domain.AuthorityRead {
		t.Fatal("expected a read-only command without a state refresh")
	}
	raw, _ := json.Marshal(got.Data)
	var out struct {
		Stats map[string]any `json:"cacheStats"`
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"hits", "requests", "hitRate", "savedBytes", "entries", "storedBytes"} {
		if out.Stats[field] != float64(0) {
			t.Fatalf("unexpected initial %s in %s", field, raw)
		}
	}
}

type publicReadDuringRefresh struct{ *changingEngineLookup }

func (*publicReadDuringRefresh) Fetch(context.Context, string, domain.FetchInput) (domain.FetchResult, error) {
	return domain.FetchResult{CacheStatus: "hit", Status: 200, Body: "controlled read"}, nil
}

func TestPublicFetchRejectsRevocationDuringStateRefresh(t *testing.T) {
	b := &publicReadDuringRefresh{&changingEngineLookup{fakeBrowser: newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	start := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	revoked := false
	b.update = func() error {
		_, err := w.Execute(t.Context(), domain.Command{Type: "session.takeover", SessionID: start.Session.ID, OmitState: true}, human)
		revoked = err == nil
		return err
	}
	c := domain.Command{Type: "session.fetch", SessionID: start.Session.ID, Lease: start.Lease, Input: raw(domain.FetchInput{URL: "https://example.test/data", Cache: "public"})}
	out, err := w.Execute(t.Context(), c, agent)
	if !revoked || code(err) != "stale_lease" || out.Data.Fetch != nil || out.State != nil {
		t.Fatalf("published a read across a takeover: changed=%t returnedPayload=%t error=%v", revoked, out.Data.Fetch != nil, err)
	}
}
