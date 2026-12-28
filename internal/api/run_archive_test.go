package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/agent"
	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTaskArchiveThroughMCPAndOfflineCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	ws, dir := chromiumCLIWorkspace(t, ctx, "admin")
	var visits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/catalogue" && r.URL.Path != "/detail" {
			w.WriteHeader(404)
			return
		}
		visits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public")
		if r.URL.Path == "/detail" {
			io.WriteString(w, "<!doctype html><title>Detail</title><link rel=icon href=data:,><p>Saved detail value</p>")
			return
		}
		io.WriteString(w, "<!doctype html><title>Catalogue</title><link rel=icon href=data:,><article>Public catalogue item<a href=/detail>Details</a></article>")
	}))
	defer site.Close()
	owner := domain.Principal{Kind: "human", ID: "local-user"}
	profile, err := ws.Execute(ctx, domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Catalogues","engine":"chromium","startUrl":"about:blank"}`)}, owner)
	if err != nil {
		t.Fatal(err)
	}
	client, err := agent.NewClient(dir, "scope-fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	st, ct := mcp.NewInMemoryTransports()
	server, err := agent.NewMCPServer(client).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	peer, err := mcp.NewClient(&mcp.Implementation{Name: "archive-fixture", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	call := func(name string, args map[string]any) domain.CommandData {
		t.Helper()
		result, err := peer.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || len(result.Content) != 1 {
			t.Fatalf("%s failed: %v", name, err)
		}
		payload := result.Content[0].(*mcp.TextContent).Text
		var data domain.CommandData
		if result.IsError || json.Unmarshal([]byte(payload), &data) != nil || data.Lease != nil {
			t.Fatalf("%s failed: %.300s", name, payload)
		}
		return data
	}
	address := site.URL + "/catalogue"
	config := domain.TaskConfig{
		Recipe: domain.RecipeRef{Kind: "portal-collect", Version: 1}, ProfileID: profile.Data.Profile.ID, Parameters: map[string]string{},
		Source: domain.SourceSpec{URL: address}, Collection: domain.CollectionSpec{Rows: "article", Identity: []string{"title"}, Fields: []domain.FieldSpec{{Name: "title", Type: "string", Source: domain.FieldSource{Read: "text"}, Required: true, Normalize: "trim"}}, Next: domain.PaginationSpec{Kind: "none"}},
		AllowedOrigins: []string{site.URL}, Limits: domain.DefaultRunLimits(), InputMode: "rules", Formats: []string{"json"},
		Capture: &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents", Variant: "en"},
	}
	config.Collection.Detail = &domain.DetailSpec{Link: domain.FieldSource{Selector: "a", Read: "attribute", Attribute: "href"}, Fields: []domain.FieldSpec{{Name: "detail", Type: "string", Source: domain.FieldSource{Selector: "p", Read: "text"}, Required: true, Normalize: "trim"}}}
	config.NormalizeForSave()
	task := call("aperture_save_task", map[string]any{"name": "Catalogue", "config": config, "requestId": "catalogue-save"}).Task
	if task == nil || task.Config.Capture == nil || task.Config.Capture.Variant != "en" {
		t.Fatal("lost policy")
	}
	args := map[string]any{"operation": "start", "taskId": task.ID, "captureRevision": task.Revision, "requestId": "approved-start"}
	run := call("aperture_run", args).Run
	if run == nil {
		t.Fatal("no queued Run")
	}
	for !run.Status.Terminal() {
		if run.Status.Suspended() {
			t.Fatalf("Run suspended: %s", run.Result.StopReason)
		}
		select {
		case <-time.After(70 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		run = call("aperture_run_output", map[string]any{"view": "get", "runId": run.ID}).Run
	}
	a := run.Result.Archive
	if a == nil || a.Status != "saved" || a.Complete != 2 || run.Progress.Records != 1 || run.Progress.Details != 1 || run.Progress.FailedDetails != 0 {
		t.Fatalf("unexpected response archive %+v", a)
	}
	retry := call("aperture_run", args).Run
	if retry.ID != run.ID || retry.Result.Archive.ArtifactID != a.ArtifactID {
		t.Fatal("retry did not return original result")
	}
	var buf bytes.Buffer
	if err := agent.RunCLI(ctx, dir, []string{"capture-replay", a.ArtifactID}, &buf); err != nil {
		t.Fatal(err)
	}
	var data domain.CommandData
	if json.Unmarshal(buf.Bytes(), &data) != nil || data.CaptureReplay == nil || !data.CaptureReplay.CacheOnly || len(data.CaptureReplay.Entries) != 2 || data.CaptureReplay.Entries[0].URL != address {
		t.Fatal("CLI could not open the archive index")
	}
	replay := call("aperture_capture", map[string]any{"operation": "replay", "artifactId": a.ArtifactID, "input": domain.CaptureLookup{Method: "GET", Resource: "document", URL: address, Variant: "en"}}).CaptureReplay
	if replay == nil || replay.Document == nil || len(replay.Document.Blocks) == 0 || !strings.Contains(replay.Document.Blocks[0].Text, "Public catalogue item") || visits.Load() != 2 {
		t.Fatal("unexpected content or network access during cache-only replay")
	}
	detail := call("aperture_capture", map[string]any{"operation": "replay", "artifactId": a.ArtifactID, "input": domain.CaptureLookup{Method: "GET", Resource: "document", URL: site.URL + "/detail", Variant: "en"}}).CaptureReplay
	if detail == nil || detail.Document == nil || len(detail.Document.Blocks) != 1 || detail.Document.Blocks[0].Text != "Saved detail value" || visits.Load() != 2 {
		t.Fatal("the closed detail tab was unavailable or fetched twice")
	}
}
