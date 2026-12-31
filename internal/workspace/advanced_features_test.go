package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type advancedBrowser struct {
	*fakeBrowser
	fetches []domain.FetchInput
	loading *domain.PageLoading
}

func (b *advancedBrowser) Fetch(_ context.Context, _ string, in domain.FetchInput) (domain.FetchResult, error) {
	b.fetches = append(b.fetches, in)
	return domain.FetchResult{URL: in.URL, Status: 200, Body: `{"ok":true}`, Bytes: 11}, nil
}

func (b *advancedBrowser) SetPageLoading(_ context.Context, _ string, settings *domain.PageLoading) (*domain.PageLoading, error) {
	b.loading = settings
	return settings, nil
}

func TestSessionFetchLiveLoadingAndWarmClone(t *testing.T) {
	dir := t.TempDir()
	base := newFake()
	b := &advancedBrowser{fakeBrowser: base}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	started := run(t, w, domain.Command{Type: "session.quick", URL: "https://example.test/app"}, agent)
	sid, lease := started.Data.Session.ID, started.Data.Lease
	fetched := run(t, w, domain.Command{Type: "session.fetch", SessionID: sid, Lease: lease, Input: raw(domain.FetchInput{URL: "https://example.test/data/graphql", Method: "POST", Body: `{"query":"{}"}`})}, agent)
	if fetched.Data.Fetch == nil || fetched.Data.Fetch.Status != 200 || len(b.fetches) != 1 || b.fetches[0].Method != "POST" {
		t.Fatalf("session.fetch result = %+v, calls=%+v", fetched.Data.Fetch, b.fetches)
	}
	set := run(t, w, domain.Command{Type: "session.pageLoading", SessionID: sid, Lease: lease, Input: raw(map[string]any{"pageLoading": domain.MinimalSSRPageLoading()})}, agent)
	if set.Data.PageLoading == nil || b.loading == nil || len(b.loading.Rules) != 3 || !set.Data.PageLoading.BlockMedia {
		t.Fatalf("live loading set failed: %+v / %+v", set.Data.PageLoading, b.loading)
	}
	presetSet := run(t, w, domain.Command{Type: "session.pageLoading", SessionID: sid, Lease: lease, Input: raw(map[string]any{"preset": "minimal-ssr"})}, agent)
	if presetSet.Data.PageLoading == nil || b.loading == nil || len(b.loading.Rules) != 3 || !presetSet.Data.PageLoading.BlockMedia {
		t.Fatalf("live loading preset failed: %+v / %+v", presetSet.Data.PageLoading, b.loading)
	}
	cleared := run(t, w, domain.Command{Type: "session.pageLoading", SessionID: sid, Lease: lease, Input: raw(map[string]any{"pageLoading": nil})}, agent)
	if cleared.Data.PageLoading != nil || b.loading != nil {
		t.Fatalf("live loading clear failed: %+v / %+v", cleared.Data.PageLoading, b.loading)
	}

	source := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "warm source", "startUrl": "https://example.test/app"})}, human).Data.Profile
	sourceDir := filepath.Join(dir, "profiles", source.ID, "Default")
	if err := os.MkdirAll(sourceDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "Cookies"), []byte("warm-cookie-state"), 0600); err != nil {
		t.Fatal(err)
	}
	cloned := run(t, w, domain.Command{Type: "profile.cloneWarm", ProfileID: source.ID}, human).Data.Profile
	if cloned == nil || cloned.ID == source.ID || cloned.Seed == source.Seed {
		t.Fatalf("warm clone did not create a distinct profile: %+v", cloned)
	}
	copied, err := os.ReadFile(filepath.Join(dir, "profiles", cloned.ID, "Default", "Cookies"))
	if err != nil || string(copied) != "warm-cookie-state" {
		t.Fatalf("warm state was not cloned: %q, %v", copied, err)
	}
	original, err := os.ReadFile(filepath.Join(sourceDir, "Cookies"))
	if err != nil || string(original) != "warm-cookie-state" {
		t.Fatalf("warm source changed: %q, %v", original, err)
	}
}
