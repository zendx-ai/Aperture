package browser_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"aperture/internal/agent"
	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDisplayDefaultsThroughHTTPCLIAndMCP(t *testing.T) {
	dir := t.TempDir()
	r := &displayRuntime{}
	w, err := workspace.New(dir, r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	launch, err := url.Parse(service.LaunchURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/bootstrap", nil)
	req.Header.Set("X-Aperture-Bootstrap", strings.TrimPrefix(launch.Fragment, "bootstrap="))
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(response.Cookies()) != 1 {
		t.Fatal("human bootstrap failed")
	}
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/api/connection/tokens", strings.NewReader(`{"name":"Display agent","scope":"run"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(response.Cookies()[0])
	response, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var credential struct{ Token string }
	err = json.NewDecoder(response.Body).Decode(&credential)
	response.Body.Close()
	if err != nil || credential.Token == "" {
		t.Fatal("agent credential was not created")
	}
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", credential.Token)
	req, _ = http.NewRequest(http.MethodPost, server.URL+"/api/command", strings.NewReader(`{"type":"session.quick"}`))
	req.Header.Set("Authorization", "Bearer "+credential.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Aperture-Client", "display-http")
	response, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var result domain.CommandResult
	err = json.NewDecoder(response.Body).Decode(&result)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || result.Data.Session == nil || result.Data.Session.Display != domain.DisplayHeadless {
		t.Fatalf("HTTP agent default: %+v, %v", result.Data.Session, err)
	}
	if _, err = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: result.Data.Session.ID}, domain.Principal{Kind: "human", ID: "operator"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want domain.DisplayMode
	}{
		{[]string{"quick"}, domain.DisplayHeadless},
		{[]string{"quick", "--display", "background"}, domain.DisplayBackground},
		{[]string{"quick", "--headless=false"}, domain.DisplayWindow},
	} {
		var output bytes.Buffer
		if err = agent.RunCLI(context.Background(), dir, tc.args, &output); err != nil {
			t.Fatal(err)
		}
		var data domain.CommandData
		if err = json.Unmarshal(output.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if data.Session == nil || data.Session.Display != tc.want {
			t.Fatalf("CLI %v display: %+v", tc.args, data.Session)
		}
		if _, err = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: data.Session.ID}, domain.Principal{Kind: "human", ID: "operator"}); err != nil {
			t.Fatal(err)
		}
	}
	// Stop between transport phases to keep the real workspace's default capacity.
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range state.Sessions {
		if _, err = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: s.ID}, domain.Principal{Kind: "human", ID: "operator"}); err != nil {
			t.Fatal(err)
		}
	}
	client, err := agent.NewClient(dir, "display-mcp", false)
	if err != nil {
		t.Fatal(err)
	}
	peer := mcp.NewClient(&mcp.Implementation{Name: "display-test", Version: "1"}, nil)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := agent.NewMCPServer(client).Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := peer.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, tc := range []struct {
		args map[string]any
		want domain.DisplayMode
	}{{map[string]any{}, domain.DisplayHeadless}, {map[string]any{"display": "background"}, domain.DisplayBackground}, {map[string]any{"headless": false}, domain.DisplayWindow}} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_start", Arguments: tc.args})
		if err != nil || res.IsError {
			t.Fatalf("MCP start: %+v, %v", res, err)
		}
		var data domain.CommandData
		if err = json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &data); err != nil {
			t.Fatal(err)
		}
		if data.Session == nil || data.Session.Display != tc.want {
			t.Fatalf("MCP display: %+v", data.Session)
		}
	}
}
