package browser

import (
	"aperture/internal/domain"
	"context"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestHeadedScopedNativeLaunch(t *testing.T) {
	if os.Getenv("APERTURE_TEST_HEADED") != "1" {
		t.Skip("set APERTURE_TEST_HEADED=1 in an interactive desktop session")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<main id="records"><article data-id="0001"><h2>Scoped headed fixture</h2></article></main>`)
	}))
	defer server.Close()
	root := t.TempDir()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, info, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 800}, StartURL: "about:blank"}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{server.URL}
		in.Display = domain.DisplayWindow
	})
	if err != nil {
		t.Fatalf("headed scoped launch: %T: %v", err, err)
	}
	if info.ActivePageID == nil {
		t.Fatal("scoped session did not retain a page")
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	capture, err := r.CapturePage(ctx, id, domain.PageCaptureInput{AllowedOrigins: []string{server.URL}, Limit: 20, Ready: &domain.PageCondition{Selector: "#records", State: "visible"}, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"}}}})
	if err != nil || !capture.SchemaMatched || len(capture.Records) != 1 {
		t.Fatalf("headed collection: %+v %v", capture, err)
	}
}
