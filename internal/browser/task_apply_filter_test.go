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

func newHeadlessTestWorkspace(t *testing.T) *workspace.Workspace {
	t.Helper()
	root := t.TempDir()
	ws, err := workspace.New(root, &headlessTaskRuntime{Runtime: New(root)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	})
	return ws
}

func testCommands(t *testing.T, ws *workspace.Workspace) (context.Context, func(domain.Command) domain.CommandData) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx, func(c domain.Command) domain.CommandData {
		t.Helper()
		r, err := ws.Execute(ctx, c, domain.Principal{Kind: "human", ID: "test-operator"})
		if err != nil {
			t.Fatalf("%s: %v", c.Type, err)
		}
		return r.Data
	}
}

func TestTaskApplyFilterRejectsAmbiguousSelectorBeforeDispatch(t *testing.T) {
	checkTaskStopsBeforeApply(t, `<!doctype html><main id="records"><article data-id="A"><h2>Alpha</h2></article></main><button id="first" class="apply" onclick="document.querySelector('#dispatch').textContent='1'">Apply first</button><button class="apply" onclick="document.querySelector('#dispatch').textContent='2'">Apply second</button><p>Dispatched: <span id="dispatch">0</span></p>`, nil, "target_ambiguous")
}

func TestTaskRevalidatesAllBindingsBeforeApply(t *testing.T) {
	checkTaskStopsBeforeApply(t, `<!doctype html>
    <input id="branch">
    <input id="region" oninput="document.querySelector('#branch').value=''">
    <button class="apply" id="first" onclick="document.querySelector('#dispatch').textContent='1'">Apply</button>
    <main id="records"><article data-id="A">Alpha</article></main>
    <p>Dispatched: <span id="dispatch">0</span></p>`, []domain.FieldBinding{
		{Selector: "#branch", Value: domain.ValueRef{Kind: "text", Text: new("east")}},
		{Selector: "#region", Value: domain.ValueRef{Kind: "text", Text: new("us")}},
	}, "binding_mismatch")
}

func TestTaskRefusesApplyWhenPointerEntryClearsABinding(t *testing.T) {
	checkTaskStopsBeforeApply(t, `<!doctype html>
    <input id="branch">
    <button style="position:absolute;left:300px;top:120px" class="apply" id="first"
      onmouseenter="document.querySelector('#branch').value=''"
      onclick="document.querySelector('#dispatch').textContent='1'">Apply</button>
    <main id="records"><article data-id="A">Alpha</article></main>
    <p>Dispatched: <span id="dispatch">0</span></p>`, []domain.FieldBinding{
		{Selector: "#branch", Value: domain.ValueRef{Kind: "text", Text: new("east")}},
	}, "binding_mismatch")
}

func checkTaskStopsBeforeApply(t *testing.T, markup string, bindings []domain.FieldBinding, reason string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, markup)
	}))
	t.Cleanup(server.Close)
	ctx, request := testCommands(t, newHeadlessTestWorkspace(t))
	profile := request(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Filter integrity","interaction":"instant"}`)}).Profile
	config := domain.TaskConfig{
		Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.ID, Parameters: map[string]string{},
		Source: domain.SourceSpec{URL: server.URL, Ready: &domain.PageCondition{Selector: "#records", State: "visible"}, ApplyFilter: &domain.FilterAction{Selector: "button.apply"}, Bindings: bindings},
		Collection: domain.CollectionSpec{
			Rows: "article", Identity: []string{"id"},
			Fields: []domain.FieldSpec{{Name: "id", Type: "string", Source: domain.FieldSource{Read: "attribute", Attribute: "data-id"}, Required: true, Normalize: "none"}},
			Next:   domain.PaginationSpec{Kind: "none"},
		},
		Limits: domain.DefaultRunLimits(), AllowedOrigins: []string{server.URL}, InputMode: "instant", Formats: []string{"json"},
	}
	payload, err := json.Marshal(map[string]any{"name": "Filter integrity", "config": config})
	if err != nil {
		t.Fatal(err)
	}
	task := request(domain.Command{Type: "task.save", RequestID: "save", Input: payload}).Task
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
	if result == nil || result.Status != "waiting-human" || result.Result.StopReason != reason || result.Progress.Records != 0 {
		t.Fatalf("expected %s before collection, got %+v", reason, result)
	}
	observation := request(domain.Command{Type: "session.observe", SessionID: result.SessionID}).Observation
	if !strings.Contains(observation.Text, "Dispatched: 0") {
		t.Fatalf("unexpected filter dispatch: %s", observation.Text)
	}
	request(domain.Command{Type: "session.takeover", SessionID: result.SessionID})
	request(domain.Command{Type: "session.act", SessionID: result.SessionID, Action: &domain.BrowserAction{Type: "click", Selector: "#first"}})
	observation = request(domain.Command{Type: "session.observe", SessionID: result.SessionID}).Observation
	if !strings.Contains(observation.Text, "Dispatched: 1") {
		t.Fatalf("unique-selector control did not exercise the live fixture: %s", observation.Text)
	}
}
