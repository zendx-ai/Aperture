package browser

import (
	"aperture/internal/domain"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestLiveTabsKeepOpeningOrderAcrossReadsAndRemoval(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<title>Local tabs</title>")) }))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(domain.HumanInputContext(context.Background()), 60*time.Second)
	defer cancel()
	const session = "tab-order"
	r, info, err := startSession(t, root, ctx, session, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{*info.ActivePageID}
	for _, path := range []string{"/second", "/third"} {
		if err := r.Act(ctx, session, domain.BrowserAction{Type: "newPage", URL: site.URL + path}); err != nil {
			t.Fatal(err)
		}
		info, err = r.Info(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, *info.ActivePageID)
	}
	check := func(want []string) {
		t.Helper()
		for range 12 {
			info, err := r.Info(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, page := range info.Pages {
				if slices.Contains(ids, page.ID) {
					got = append(got, page.ID)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatal("session pages no longer match the order in which tabs opened")
			}
		}
	}
	check(ids)
	if err := r.Act(ctx, session, domain.BrowserAction{Type: "closePage", PageID: ids[1]}); err != nil {
		t.Fatal(err)
	}
	check([]string{ids[0], ids[2]})
}
