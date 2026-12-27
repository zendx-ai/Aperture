package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/agent"
	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Both destinations are served by the fixture itself. It never dials a remote host.
func TestStaticProxyThroughAgentAndChrome(t *testing.T) {
	ctx := t.Context()
	dir := privateTempDir(t)
	runtime := browser.New(dir)
	ws, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	engines, err := runtime.Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	available := false
	for _, e := range engines {
		if e.ID == "chromium" && e.Available {
			available = true
		}
	}
	if !available {
		t.Skip("native Chrome unavailable")
	}
	const exit = "203.0.113.7"
	const private = "private-proxy-fixture"
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("local-user:"+private))
	var checks, pages atomic.Int32
	var changed atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != auth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="local"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		switch {
		case r.Method == http.MethodConnect && r.Host == "echo.invalid:80":
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
			req, err := http.ReadRequest(rw.Reader)
			if err != nil || req.URL.Path != "/exit" || req.Header.Get("Proxy-Authorization") != "" {
				return
			}
			defer req.Body.Close()
			checks.Add(1)
			ip := exit
			if changed.Load() {
				ip = "203.0.113.8"
			}
			body := "ip=" + ip + "\nloc=GB\n"
			fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
		case r.Method == http.MethodGet && r.URL.Hostname() == "portal.invalid" && r.URL.Path == "/work":
			pages.Add(1)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<title>Assigned connection</title><article>Local test</article>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	if _, err := ws.Execute(ctx, domain.Command{Type: "settings.update", Input: json.RawMessage(`{"echoUrl":"http://echo.invalid/exit"}`)}, domain.Principal{Kind: "human", ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	token, _, err := service.tokens.Create("Route test", "admin")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_TOKEN", token)
	client, err := agent.NewClient(dir, "assigned-mcp", false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	// Supply the synthetic secret to the authenticated HTTP client, never a process argument.
	payload, _ := json.Marshal(map[string]string{"name": "Assigned endpoint", "server": upstream.URL, "username": "local-user", "password": private})
	saved, err := client.Send(ctx, domain.Command{Type: "proxy.create", RequestID: "save-proxy", Input: payload})
	if err != nil || saved.Data.Proxy == nil {
		t.Fatal("failed to save fixture proxy")
	}
	id := saved.Data.Proxy.ID
	var out bytes.Buffer
	if err := agent.RunCLI(ctx, dir, []string{"command", `{"type":"proxy.list","limit":1}`}, &out); err != nil || strings.Contains(out.String(), private) || !strings.Contains(out.String(), id) {
		t.Fatal("CLI did not return the redacted saved connection")
	}
	connect := func(t *testing.T, client *agent.Client) *mcp.ClientSession {
		t.Helper()
		st, ct := mcp.NewInMemoryTransports()
		ss, err := agent.NewMCPServer(client).Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ss.Close() })
		peer := mcp.NewClient(&mcp.Implementation{Name: "route-test", Version: "1"}, nil)
		cs, err := peer.Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return cs
	}
	cs := connect(t, client)
	call := func(tool string, args map[string]any, problem string) domain.CommandData {
		t.Helper()
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || len(result.Content) != 1 {
			t.Fatalf("%s command failed: %v", tool, err)
		}
		data := result.Content[0].(*mcp.TextContent).Text
		if strings.Contains(data, private) || strings.Contains(data, "local-user") || strings.Contains(data, auth) || strings.Contains(data, token) {
			t.Fatal("private value in agent reply")
		}
		if result.IsError != (problem != "") || !strings.Contains(data, problem) {
			t.Fatalf("unexpected %s result (expected code %q): %.180s", tool, problem, data)
		}
		if problem == "proxy_ip_mismatch" {
			var failure struct {
				Code   string                 `json:"code"`
				Detail domain.ProxyIPMismatch `json:"proxyIpMismatch"`
			}
			if json.Unmarshal([]byte(data), &failure) != nil || failure.Code != problem || failure.Detail.Expected != exit || failure.Detail.Observed != "203.0.113.8" || failure.Detail.CheckedAt == "" {
				t.Fatal("MCP mismatch missing the exact launch observation")
			}
		}
		var parsed domain.CommandData
		if !result.IsError && json.Unmarshal([]byte(data), &parsed) != nil {
			t.Fatalf("invalid %s result", tool)
		}
		return parsed
	}
	px := call("aperture_proxy", map[string]any{"operation": "check", "proxyId": id}, "").Proxy
	if px == nil || px.LastCheck == nil || px.LastCheck.ExitIP != exit || checks.Load() != 1 {
		t.Fatal("expected a verified route through the saved endpoint")
	}
	profile := call("aperture_create_profile", map[string]any{"name": "Office portal", "engine": "chromium", "startUrl": "http://portal.invalid/work"}, "").Profile
	if profile == nil {
		t.Fatal("profile missing")
	}
	bind := map[string]any{"operation": "bind", "profileId": profile.ID, "proxyId": id, "expectedProxyIp": exit}
	bind["proxyGuard"] = map[string]any{"selectedId": id, "revision": px.Revision, "check": px.LastCheck}
	bound := call("aperture_proxy", bind, "").Profile
	if bound == nil || bound.ExpectedProxyIP != exit || bound.ProxyID == nil || *bound.ProxyID != id {
		t.Fatal("wrong assigned connection")
	}
	start := map[string]any{"profileId": profile.ID, "display": "headless", "allowedOrigins": []string{"http://portal.invalid"}}
	for _, scope := range []string{"read", "run"} {
		t.Run(scope, func(t *testing.T) {
			credential, _, err := service.tokens.Create("Route "+scope, scope)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("APERTURE_TOKEN", credential)
			limited, err := agent.NewClient(dir, "restricted-"+scope, false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { limited.Close() })
			session := connect(t, limited)
			for _, args := range []map[string]any{
				{"operation": "list"}, {"operation": "check", "proxyId": id}, bind, {"operation": "unpin", "profileId": profile.ID},
			} {
				allowed := args["operation"] == "list" || (args["operation"] == "check" && scope == "run")
				result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "aperture_proxy", Arguments: args})
				if err != nil || result.IsError == allowed {
					t.Fatalf("unexpected permission for %s %v: %v", scope, args["operation"], err)
				}
				if !allowed && !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "SCOPE_REQUIRED") {
					t.Fatal("denial missing scope information")
				}
			}
		})
	}
	if checks.Load() != 2 {
		t.Fatal("scope check reached network unexpectedly")
	}
	changed.Store(true)
	call("aperture_start", start, "proxy_ip_mismatch")
	if pages.Load() != 0 || checks.Load() != 3 {
		t.Fatal("stale success allowed the origin request")
	}
	changed.Store(false)
	s := call("aperture_start", start, "").Session
	if s == nil || s.Route == nil || s.Route.ExitIP != exit || s.Route.ProxyID != id || pages.Load() == 0 || checks.Load() != 4 {
		t.Fatal("missing verified Chrome navigation through assigned connection")
	}
	obs := call("aperture_observe", map[string]any{"sessionId": s.ID}, "").Observation
	if obs == nil || obs.Title != "Assigned connection" {
		t.Fatal("Chrome did not show the proxied document")
	}
	call("aperture_control", map[string]any{"operation": "stop", "sessionId": s.ID}, "")
	guard := map[string]any{"assignedId": id, "expectedProxyIp": exit, "selectedId": id, "revision": px.Revision, "check": px.LastCheck}
	unpin := map[string]any{"operation": "unpin", "profileId": profile.ID, "proxyGuard": guard}
	call("aperture_proxy", unpin, "proxy_changed")
	delete(guard, "check")
	unpinned := call("aperture_proxy", unpin, "").Profile
	if unpinned == nil || unpinned.ProxyID == nil || *unpinned.ProxyID != id || unpinned.ExpectedProxyIP != "" {
		t.Fatal("unpin changed the connection")
	}
}
