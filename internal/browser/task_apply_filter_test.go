package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type headlessTaskRuntime struct{ *Runtime }

func (r *headlessTaskRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	in.Display = domain.DisplayHeadless
	return r.Runtime.Launch(ctx, in)
}

// This is a public Workspace recipe regression with a real browser. Merely
// returning an ambiguity error is insufficient: neither filter may be clicked.
func TestTaskApplyFilterRejectsAmbiguousSelectorBeforeDispatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><main id="records"><article data-id="A"><h2>Alpha</h2></article></main><button id="first" class="apply" onclick="document.querySelector('#dispatch').textContent='1'">Apply first</button><button class="apply" onclick="document.querySelector('#dispatch').textContent='2'">Apply second</button><p>Dispatched: <span id="dispatch">0</span></p>`)
	}))
	defer server.Close()
	root := t.TempDir()
	runtime := &headlessTaskRuntime{Runtime: New(root)}
	ws, err := workspace.New(root, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	human := domain.Principal{Kind: "human", ID: "test-operator"}
	request := func(c domain.Command) domain.CommandData {
		t.Helper()
		r, e := ws.Execute(ctx, c, human)
		if e != nil {
			t.Fatalf("%s: %v", c.Type, e)
		}
		return r.Data
	}
	encode := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	profile := request(domain.Command{Type: "profile.create", Input: encode(map[string]any{"name": "Ambiguous filter", "interaction": "instant"})}).Profile
	config := domain.TaskConfig{Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.ID, Parameters: map[string]string{}, Source: domain.SourceSpec{URL: server.URL, Ready: &domain.PageCondition{Selector: "#records", State: "visible"}, ApplyFilter: &domain.FilterAction{Selector: "button.apply"}}, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"id"}, Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"}}, Next: domain.PaginationSpec{Kind: "none"}}, Limits: domain.DefaultRunLimits(), AllowedOrigins: []string{server.URL}, InputMode: "instant", Formats: []string{"json"}}
	task := request(domain.Command{Type: "task.save", RequestID: "save", Input: encode(map[string]any{"name": "Ambiguous filter", "config": config})}).Task
	started := request(domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}).Run
	var result *domain.Run
	for ctx.Err() == nil {
		result = request(domain.Command{Type: "run.get", RunID: started.ID}).Run
		if result.Status == "waiting-human" || result.Status == "completed" || result.Status == "failed" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if result == nil || result.Status != "waiting-human" || result.Result.StopReason != "target_ambiguous" {
		t.Fatalf("ambiguous apply-filter did not stop before input: %+v", result)
	}
	observation := request(domain.Command{Type: "session.observe", SessionID: result.SessionID}).Observation
	if !strings.Contains(observation.Text, "Dispatched: 0") {
		t.Fatalf("an ambiguous filter dispatched: %s", observation.Text)
	}
	request(domain.Command{Type: "session.takeover", SessionID: result.SessionID})
	request(domain.Command{Type: "session.act", SessionID: result.SessionID, Action: &domain.BrowserAction{Type: "click", Selector: "#first"}})
	observation = request(domain.Command{Type: "session.observe", SessionID: result.SessionID}).Observation
	if !strings.Contains(observation.Text, "Dispatched: 1") {
		t.Fatalf("unique-selector control did not exercise the live fixture: %s", observation.Text)
	}
}
