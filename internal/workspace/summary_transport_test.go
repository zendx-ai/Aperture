package workspace_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentclient "aperture/internal/agent"
	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSummaryReadsThroughHTTPCLIAndMCP(t *testing.T) {
	w, _, dir := summaryFixture(t, 3)
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/connection/tokens", strings.NewReader(`{"name":"Summary reader","scope":"read"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var credential struct {
		Token string `json:"token"`
	}
	err = json.NewDecoder(res.Body).Decode(&credential)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || credential.Token == "" {
		t.Fatalf("read token HTTP %d: %v", res.StatusCode, err)
	}
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", credential.Token)
	client, err := agentclient.NewClient(dir, "summary-mcp", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []domain.Command{{Type: "collection.records", CollectionID: "collection-00"}, {Type: "operation.list"}} {
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/command", bytes.NewReader(raw(c)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !json.Valid(body) {
			t.Fatalf("HTTP read %d: %s %v", res.StatusCode, body, err)
		}
		var output bytes.Buffer
		if err := agentclient.RunCLI(context.Background(), dir, []string{"command", string(raw(c))}, &output); err != nil {
			t.Fatal(err)
		}
		if !json.Valid(output.Bytes()) {
			t.Fatalf("CLI result: %s", output.Bytes())
		}
	}
	s := agentclient.NewMCPServer(client)
	peer := mcp.NewClient(&mcp.Implementation{Name: "summary-test", Version: "1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, params := range []*mcp.CallToolParams{
		{Name: "aperture_collection_records", Arguments: map[string]any{"collectionId": "collection-00", "limit": 2}},
		{Name: "aperture_operations", Arguments: map[string]any{"limit": 2}},
	} {
		result, err := cs.CallTool(context.Background(), params)
		if err != nil || result.IsError {
			t.Fatalf("MCP %s: %+v %v", params.Name, result, err)
		}
		var data map[string]struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &data); err != nil {
			t.Fatal(err)
		}
		field := "operations"
		if params.Name == "aperture_collection_records" {
			field = "collectionRecords"
		}
		if len(data[field].Items) != 2 || data[field].NextCursor == "" {
			t.Fatalf("MCP page: %v", data)
		}
	}
}

type skippedRecordingBrowser struct {
	*fakeBrowser
	directory string
}

func (b *skippedRecordingBrowser) Record(_ context.Context, _ string, enabled bool) (*domain.RuntimeArtifact, error) {
	if enabled {
		return nil, nil
	}
	path := filepath.Join(b.directory, "artifacts", "earlier-frames.webm")
	if err := os.WriteFile(path, []byte("earlier frames"), 0600); err != nil {
		return nil, err
	}
	return &domain.RuntimeArtifact{Path: path, Name: "recording.webm", MIMEType: "video/webm", SkippedFrames: 3}, nil
}

func TestRecordingArtifactRetainsSkippedFrameCount(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &skippedRecordingBrowser{fakeBrowser: newFake(), directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	run(t, w, domain.Command{Type: "session.record", SessionID: s.ID, Enabled: new(true)}, human)
	a := run(t, w, domain.Command{Type: "session.record", SessionID: s.ID, Enabled: new(false)}, human).Data.Artifact
	if a == nil || a.SkippedFrames != 3 {
		t.Fatalf("recording artifact: %+v", a)
	}
	path, _, _, err := w.ArtifactFile(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := os.ReadFile(path)
	if err != nil || string(frames) != "earlier frames" {
		t.Fatalf("recording content %s: %v", frames, err)
	}
}
