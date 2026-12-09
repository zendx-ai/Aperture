package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type failedOpenLeaseRuntime struct{ *openRuntime }

func (b *failedOpenLeaseRuntime) Act(ctx context.Context, id string, action domain.BrowserAction, policy ...domain.InputPolicy) error {
	if err := b.openRuntime.Act(ctx, id, action, policy...); err != nil {
		return err
	}
	if action.Type == "newPage" {
		return &workspace.Error{Code: "target_not_found", Message: "Inspect the page before retrying.", StatusCode: 400}
	}
	return nil
}

func TestFailedOpenLeaseSurvivesHTTPCLIAndMCP(t *testing.T) {
	for _, adapter := range []string{"http", "cli", "mcp"} {
		t.Run(adapter, func(t *testing.T) {
			dir := t.TempDir()
			b := &failedOpenLeaseRuntime{&openRuntime{}}
			w, err := workspace.New(dir, b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			human := domain.Principal{Kind: "human", ID: "local-user"}
			profile, err := w.Execute(t.Context(), domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Failed open"}`)}, human)
			if err != nil {
				t.Fatal(err)
			}
			start, err := w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: profile.Data.Profile.ID}, human)
			if err != nil {
				t.Fatal(err)
			}
			id := start.Data.Session.ID
			if _, err = w.Execute(t.Context(), domain.Command{Type: "session.release", SessionID: id}, human); err != nil {
				t.Fatal(err)
			}
			server, err := api.New(w, api.Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			var mu sync.Mutex
			var leases []domain.Lease
			handler := server.Handler()
			httpServer := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, req)
				if req.URL.Path == "/api/command" && recorder.Code == 400 {
					var body struct {
						Error struct{ Code string }
						Data  domain.CommandData
					}
					if json.Unmarshal(recorder.Body.Bytes(), &body) != nil || body.Error.Code != "target_not_found" || body.Data.Lease == nil {
						t.Error("failed acquired open lost error.code or data.lease")
					} else {
						mu.Lock()
						leases = append(leases, *body.Data.Lease)
						mu.Unlock()
					}
				}
				for key, values := range recorder.Header() {
					out.Header()[key] = values
				}
				out.WriteHeader(recorder.Code)
				_, _ = out.Write(recorder.Body.Bytes())
			}))
			defer httpServer.Close()
			t.Setenv("APERTURE_URL", httpServer.URL)
			t.Setenv("APERTURE_TOKEN", "")
			t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
			t.Setenv("APERTURE_CLIENT", "failed-open")
			command := domain.Command{Type: "profile.open", ProfileID: profile.Data.Profile.ID, URL: "https://example.test/record", RequestID: "failed-open"}
			act := domain.Command{Type: "session.act", SessionID: id, Action: &domain.BrowserAction{Type: "click", Selector: "button"}, RequestID: "later-act"}
			switch adapter {
			case "http":
				client, err := NewClient(dir, "failed-open", true)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				for range 2 {
					result, err := client.Send(t.Context(), command)
					if err == nil || !strings.Contains(err.Error(), "target_not_found") || result.Data.Lease == nil {
						t.Fatalf("failed open did not return its acquired lease: %v", err)
					}
				}
				if _, err = client.Send(t.Context(), act); err != nil {
					t.Fatal(err)
				}
			case "cli":
				var output bytes.Buffer
				for range 2 {
					if err := RunCLI(t.Context(), dir, []string{"open", command.ProfileID, command.URL, "--request-id", command.RequestID}, &output); err == nil || !strings.Contains(err.Error(), "target_not_found") {
						t.Fatalf("CLI failed open: %v", err)
					}
				}
				if err := RunCLI(t.Context(), dir, []string{"act", id, `{"type":"click","selector":"button"}`}, &output); err != nil {
					t.Fatal(err)
				}
			case "mcp":
				client, err := NewClient(dir, "failed-open", true)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				if err = client.OwnGrants(t.Context()); err != nil {
					t.Fatal(err)
				}
				st, ct := mcp.NewInMemoryTransports()
				ss, err := NewMCPServer(client).Connect(t.Context(), st, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer ss.Close()
				cs, err := mcp.NewClient(&mcp.Implementation{Name: "failed-open", Version: "1"}, nil).Connect(t.Context(), ct, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer cs.Close()
				for range 2 {
					result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_open", Arguments: map[string]any{"profileId": command.ProfileID, "url": command.URL, "requestId": command.RequestID}})
					if err != nil || !result.IsError {
						t.Fatalf("MCP failed open: %v", err)
					}
				}
				result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_act", Arguments: map[string]any{"sessionId": id, "action": act.Action, "requestId": act.RequestID}})
				if err != nil || result.IsError {
					t.Fatalf("MCP later act: %v %+v", err, result)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(leases) != 2 || leases[0] != leases[1] {
				t.Fatal("replay did not return the same acquired lease")
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.actions) != 2 || b.actions[0].Type != "newPage" || b.actions[1].Type != "click" {
				t.Fatalf("replay dispatched fresh input: %#v", b.actions)
			}
		})
	}
}
