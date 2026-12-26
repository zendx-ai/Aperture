package workspace_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// Exercise the exact shipped example. A legal selector can still be unusable:
// a readiness condition must resolve once, even on a page with many rows.
func TestShippedAgentTaskCollectsMultipleRowsAcrossPages(t *testing.T) {
	if os.Getenv("APERTURE_TEST_DISPATCH_CLASSIFICATION") != "1" {
		t.Skip("requires native Chrome integration")
	}
	t.Setenv("APERTURE_TEST_DISPLAY", "headless")
	data, err := os.ReadFile("../../.agents/skills/aperture-tasks/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile("(?s)aperture cli task-save '([^']+)'").FindSubmatch(data)
	if len(example) != 2 {
		t.Fatal("missing runnable task-save example")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/items" || r.URL.Query().Get("q") != "widgets" {
			http.NotFound(w, r)
			return
		}
		page := r.URL.Query().Get("page")
		indices := []int{1, 2, 3}
		if page == "2" {
			indices = []int{4, 5}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Catalog</title><main>`)
		for _, i := range indices {
			fmt.Fprintf(w, `<article data-record data-id="row-%d"><h2>Record %d</h2></article>`, i, i)
		}
		if page == "" {
			fmt.Fprint(w, `<a class="next" href="/items?q=widgets&amp;page=2">Next</a>`)
		}
		fmt.Fprint(w, "</main>")
	}))
	defer site.Close()
	dir := t.TempDir()
	w, err := workspace.New(dir, browser.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Skill fixture", "engine": "chromium", "startUrl": "about:blank"})}, human).Data.Profile
	config := strings.NewReplacer("PROFILE_ID", profile.ID, "https://example.test", site.URL).Replace(string(example[1]))
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save-skill", Input: []byte(config)}, adminPrincipal).Data.Task
	origins := []string{site.URL}
	previewSession := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID, Display: "headless", AllowedOrigins: &origins}, adminPrincipal).Data
	run(t, w, domain.Command{Type: "session.act", RequestID: "preview-source-001", SessionID: previewSession.Session.ID, Lease: previewSession.Lease, Action: &domain.BrowserAction{Type: "navigate", URL: site.URL + "/items?q=widgets"}}, adminPrincipal)
	preview := run(t, w, domain.Command{Type: "task.preview", SessionID: previewSession.Session.ID, Lease: previewSession.Lease, TaskID: task.ID}, adminPrincipal).Data.Preview
	if preview == nil || !preview.SchemaMatched || len(preview.Records) != 3 {
		t.Fatal("the skill's first-page preview should contain three records")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: previewSession.Session.ID, Lease: previewSession.Lease}, adminPrincipal)
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "run-skill"}, adminPrincipal).Data.Run
	deadline := time.Now().Add(90 * time.Second)
	for {
		result := run(t, w, domain.Command{Type: "run.get", RunID: started.ID}, adminPrincipal).Data.Run
		if result.Status == domain.RunCompleted {
			if result.Progress.Pages != 2 || result.Progress.Records != 5 {
				t.Fatalf("unexpected page or record totals: %+v", result.Progress)
			}
			break
		}
		if result.Status.Suspended() || result.Status.Terminal() || time.Now().After(deadline) {
			t.Fatalf("shipped Task stopped at %s, attention %+v", result.Status, result.Attention)
		}
		time.Sleep(100 * time.Millisecond)
	}
	records := run(t, w, domain.Command{Type: "run.records", RunID: started.ID, Input: raw(map[string]any{"limit": 5})}, adminPrincipal).Data.Records
	if records.Total != 5 || len(records.Items) != 5 || records.NextCursor != "" {
		t.Fatal("expected all five saved records")
	}
	for i, row := range records.Items {
		id, title := row.Fields["id"].Value, row.Fields["title"].Value
		if id == nil || title == nil || *id != fmt.Sprintf("row-%d", i+1) || *title != fmt.Sprintf("Record %d", i+1) {
			t.Fatalf("row %d has incorrect field values", i+1)
		}
	}
}
