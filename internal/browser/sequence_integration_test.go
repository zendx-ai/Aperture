package browser

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestHeadedWorkspaceSequentialRunsWithStatePolling(t *testing.T) {
	if os.Getenv("APERTURE_TEST_HEADED") != "1" {
		t.Skip("set APERTURE_TEST_HEADED=1 in an interactive desktop session")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		_, _ = fmt.Fprint(w, `<main id="records">`)
		for n := (page-1)*2 + 1; n <= page*2 && n <= 5; n++ {
			_, _ = fmt.Fprintf(w, `<article data-id="%03d"><h2>Record %d 中文</h2></article>`, n, n)
		}
		_, _ = fmt.Fprint(w, `</main>`)
		if page < 3 {
			_, _ = fmt.Fprintf(w, `<a rel="next" href="?page=%d">Next</a>`, page+1)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	r := New(root)
	w, err := workspace.New(root, r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	human := domain.Principal{Kind: "human", ID: "local-user"}
	encode := func(value any) json.RawMessage {
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	execute := func(command domain.Command) domain.CommandData {
		t.Helper()
		result, err := w.Execute(ctx, command, human)
		if err != nil {
			t.Fatalf("%s: %T %v", command.Type, err, err)
		}
		return result.Data
	}
	pollCtx, stopPolling := context.WithCancel(ctx)
	var poll sync.WaitGroup
	poll.Add(1)
	go func() {
		defer poll.Done()
		for pollCtx.Err() == nil {
			_, _ = w.State(pollCtx)
			select {
			case <-pollCtx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	defer func() { stopPolling(); poll.Wait() }()
	for cycle := 0; cycle < 3; cycle++ {
		profile := execute(domain.Command{Type: "profile.create", Input: encode(map[string]any{"name": fmt.Sprintf("Sequence %d", cycle), "engine": "chromium", "startUrl": server.URL})}).Profile
		session := execute(domain.Command{Type: "session.start", ProfileID: profile.ID}).Session
		execute(domain.Command{Type: "session.stop", SessionID: session.ID})
		config := domain.TaskConfig{Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.ID, Parameters: map[string]string{}, Source: domain.SourceSpec{URL: server.URL, Ready: &domain.PageCondition{Selector: "#records", State: "visible"}}, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Normalize: "none", Required: true}}, Next: domain.PaginationSpec{Kind: "next-link", Selector: "a[rel=next]"}}, Limits: domain.DefaultRunLimits(), AllowedOrigins: []string{server.URL}, InputMode: "rules", Formats: []string{"json"}}
		task := execute(domain.Command{Type: "task.save", RequestID: uuid.NewString(), Input: encode(map[string]any{"name": "Sequence collection", "config": config})}).Task
		run := execute(domain.Command{Type: "run.start", TaskID: task.ID, RequestID: uuid.NewString()}).Run
		for {
			run = execute(domain.Command{Type: "run.get", RunID: run.ID}).Run
			if run.Status == "completed" {
				break
			}
			if run.Status == "waiting-human" || run.Status == "failed" {
				t.Fatalf("cycle=%d status=%s reason=%s error=%s pages=%d records=%d", cycle, run.Status, run.Result.StopReason, run.LastError, run.Progress.Pages, run.Progress.Records)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
		if run.Progress.Pages != 3 || run.Progress.Records != 5 {
			t.Fatalf("cycle %d incomplete result: %+v", cycle, run.Progress)
		}
		t.Logf("cycle %d completed three pages/five rows", cycle)
	}
}
