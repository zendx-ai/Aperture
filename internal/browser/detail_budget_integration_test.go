package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// This headed, native-browser regression crosses the public Workspace and real
// Store boundaries. The server holds load-more until the first saved batch is
// inspected, so provenance assertions compare an acknowledged earlier capture.
func TestHeadedWorkspaceLoadMorePreservesDetailBudgetAndProvenance(t *testing.T) {
	if os.Getenv("APERTURE_TEST_HEADED") != "1" {
		t.Skip("set APERTURE_TEST_HEADED=1 in an interactive desktop session; this required headed gate needs a native browser")
	}
	moreRequested, releaseMore := make(chan struct{}), make(chan struct{})
	var requestedOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseMore) }) }
	var readsMu sync.Mutex
	detailReads := map[string]int{}
	article := func(key string) string {
		return fmt.Sprintf(`<article data-id="%s"><h2>Record %s 中文</h2><a class="detail" href="/detail/%s">Details</a></article>`, key, key, key)
	}
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		out.Header().Set("Content-Type", "text/html; charset=utf-8")
		out.Header().Set("Cache-Control", "no-store")
		switch {
		case request.URL.Path == "/records":
			fmt.Fprintf(out, `<!doctype html><main id="records" data-stage="initial">%s%s%s</main><button id="more" onclick="fetch('/more').then(r=>r.text()).then(html=>{document.querySelector('#records').insertAdjacentHTML('beforeend',html);document.querySelector('#records').dataset.stage='complete';this.remove()})">Load more</button>`, article("A"), article("B"), article("C"))
		case request.URL.Path == "/more":
			requestedOnce.Do(func() { close(moreRequested) })
			select {
			case <-releaseMore:
				fmt.Fprint(out, article("D"), article("E"))
			case <-request.Context().Done():
				return
			}
		case strings.HasPrefix(request.URL.Path, "/detail/"):
			key := strings.TrimPrefix(request.URL.Path, "/detail/")
			if len(key) != 1 || !strings.Contains("ABCDE", key) {
				http.NotFound(out, request)
				return
			}
			readsMu.Lock()
			detailReads[key]++
			readsMu.Unlock()
			fmt.Fprintf(out, `<!doctype html><p id="description">Detail %s 中文 000012345678901234567890 👋</p>`, key)
		default:
			http.NotFound(out, request)
		}
	}))
	defer server.Close()
	defer release()
	root := t.TempDir()
	runtime := New(root)
	ws, err := workspace.New(root, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	human := domain.Principal{Kind: "human", ID: "headed-detail-operator"}
	encode := func(value any) json.RawMessage {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	execute := func(command domain.Command) domain.CommandData {
		t.Helper()
		result, err := ws.Execute(ctx, command, human)
		if err != nil {
			t.Fatalf("%s: %T %v", command.Type, err, err)
		}
		return result.Data
	}
	profile := execute(domain.Command{Type: "profile.create", Input: encode(map[string]any{"name": "Cumulative native details", "engine": "chromium", "interaction": "instant"})}).Profile
	limits := domain.DefaultRunLimits()
	limits.MaxRecords = 5
	limits.MaxDetails = 5
	config := domain.TaskConfig{
		Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.ID, Parameters: map[string]string{},
		Source: domain.SourceSpec{URL: server.URL + "/records", Ready: &domain.PageCondition{Selector: "#records", State: "visible"}},
		Collection: domain.CollectionSpec{
			Rows: "article", Identity: []string{"id"},
			Fields: []domain.FieldSpec{
				{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"},
				{Name: "title", Type: "string", Source: domain.FieldSource{Selector: "h2", Read: "text"}, Required: true, Normalize: "none"},
			},
			Next:   domain.PaginationSpec{Kind: "load-more", Selector: "#more", Ready: &domain.PageCondition{Selector: `#records[data-stage="complete"]`, State: "visible"}},
			Detail: &domain.DetailSpec{Link: domain.FieldSource{Selector: "a.detail", Read: "attribute", Attribute: "href"}, Ready: &domain.PageCondition{Selector: "#description", State: "visible"}, Fields: []domain.FieldSpec{{Name: "description", Type: "string", Source: domain.FieldSource{Selector: "#description", Read: "text"}, Required: true, Normalize: "none"}}},
		},
		Limits: limits, AllowedOrigins: []string{server.URL}, InputMode: "instant", Formats: []string{"json"},
	}
	task := execute(domain.Command{Type: "task.save", RequestID: "save-details", Input: encode(map[string]any{"name": "Cumulative native details", "config": config})}).Task
	started := execute(domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start-details"}).Run
	select {
	case <-moreRequested:
	case <-ctx.Done():
		t.Fatal("native browser never requested load-more", ctx.Err())
	}
	original := execute(domain.Command{Type: "run.records", RunID: started.ID}).Records
	first := execute(domain.Command{Type: "run.get", RunID: started.ID}).Run
	if original.Total != 3 || len(original.Items) != 3 || first.Progress.Pages != 1 || first.Progress.Details != 3 {
		t.Fatalf("first native page was not acknowledged: run=%+v rows=%+v", first, original)
	}
	release()
	var finished *domain.Run
	for {
		finished = execute(domain.Command{Type: "run.get", RunID: started.ID}).Run
		if finished.Status == "completed" {
			break
		}
		if finished.Status == "failed" || finished.Status == "waiting-human" || finished.Status == "uncertain" {
			t.Fatalf("native detail run stopped: status=%s reason=%s error=%s progress=%+v", finished.Status, finished.Result.StopReason, finished.LastError, finished.Progress)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if finished.Progress.Pages != 2 || finished.Progress.Records != 5 || finished.Progress.Details != 5 || finished.Progress.Duplicates != 3 || finished.Progress.Conflicts != 0 || finished.Progress.Missing != 0 || finished.Progress.FailedDetails != 0 || finished.Result.Completeness != "complete-within-scope" {
		t.Fatalf("native cumulative rows consumed the wrong budget: %+v", finished)
	}
	records := execute(domain.Command{Type: "run.records", RunID: started.ID}).Records
	if records.Total != 5 || len(records.Items) != 5 {
		t.Fatalf("native run lost fitting records: %+v", records)
	}
	for i, row := range records.Items {
		key := string("ABCDE"[i])
		identity := row.Fields["id"]
		detail := row.Fields["description"]
		if identity.Value == nil || *identity.Value != key || detail.Value == nil || *detail.Value != "Detail "+key+" 中文 000012345678901234567890 👋" || detail.SourceURL != server.URL+"/detail/"+key || detail.CapturedAt == "" || detail.MissingReason != "" {
			t.Fatalf("native detail lost value/provenance: %+v", row)
		}
		if _, err := time.Parse(time.RFC3339Nano, detail.CapturedAt); err != nil {
			t.Fatalf("invalid detail capture time: %+v", detail)
		}
		if i < 3 && !reflect.DeepEqual(row, original.Items[i]) {
			t.Fatalf("cumulative replay rewrote acknowledged record: original=%+v final=%+v", original.Items[i], row)
		}
	}
	readsMu.Lock()
	for _, key := range []string{"A", "B", "C", "D", "E"} {
		if detailReads[key] != 1 {
			t.Errorf("native detail %s read %d times; all requests=%v", key, detailReads[key], detailReads)
		}
	}
	readsMu.Unlock()
	artifact := execute(domain.Command{Type: "run.export", RunID: started.ID, RequestID: "export-details", Format: "json"}).Artifact
	path, _, _, err := ws.ArtifactFile(artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var packet struct {
		Records []domain.CapturedRecord `json:"records"`
	}
	if err = json.Unmarshal(data, &packet); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(packet.Records, records.Items) {
		t.Fatalf("native export changed retained records/provenance: %s", data)
	}
	t.Log("headed native Chromium: two cumulative pages, five records, five distinct detail GETs, three pinned duplicates, zero conflicts, original stored and JSON-export provenance preserved")
}
