package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"aperture/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func captureFixture(t *testing.T, owner string) (string, string, <-chan domain.Command, domain.Lease) {
	t.Helper()
	calls := make(chan domain.Command, 20)
	grant := domain.Lease{SessionID: "evidence-session", Owner: owner, Generation: 3, Token: "fixture-private-grant"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-Aperture-Client") != owner {
			t.Error("wrong named client")
		}
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "fixture-capture", Client: owner})
		case "/api/command":
			var command domain.Command
			if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
				t.Errorf("invalid command: %v", err)
				http.Error(w, "invalid command", http.StatusBadRequest)
				return
			}
			calls <- command
			if command.Type == "session.capture.export" && (command.Lease == nil || *command.Lease != grant || command.RequestID == "") {
				http.Error(w, "expected full grant and request ID", http.StatusForbidden)
				return
			}
			response := domain.CommandData{}
			switch command.Type {
			case "session.start", "session.quick":
				response.Lease = &grant
			case "session.capture.stats":
				response.CaptureStats = &domain.CaptureStats{SessionID: grant.SessionID, Enabled: true, Requests: 2}
			case "session.capture.export":
				response.Artifact = &domain.Artifact{ID: "evidence-artifact", Kind: domain.CaptureArtifactKind}
				response.CaptureSummary = &domain.CaptureSummary{Records: 2}
			case "capture.lookup":
				response.CapturedResponse = &domain.CapturedResponse{BodyBase64: "PGh0bWw+PC9odG1sPg=="}
			case "capture.replay":
				response.CaptureReplay = &domain.CaptureReplay{ArtifactID: command.ArtifactID, CacheOnly: true}
			}
			json.NewEncoder(w).Encode(domain.CommandResult{Data: response})
		default:
			t.Errorf("unexpected fixture endpoint %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "capture-test-token")
	t.Setenv("APERTURE_TOKEN_FILE", "")
	dir := t.TempDir()
	t.Setenv("APERTURE_DATA_DIR", dir)
	return dir, server.URL, calls, grant
}

func captureCallReceived(t *testing.T, calls <-chan domain.Command, kind string) domain.Command {
	t.Helper()
	select {
	case command := <-calls:
		if command.Type != kind || !command.OmitState {
			t.Fatalf("got %s with omitState=%t, want %s without state", command.Type, command.OmitState, kind)
		}
		return command
	default:
		t.Fatalf("missing %s request", kind)
		return domain.Command{}
	}
}

func captureStdin(t *testing.T, input string) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer write.Close()
		_, _ = io.WriteString(write, input)
	}()
	previous := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = previous
		read.Close()
	})
}

func TestCLICaptureTransport(t *testing.T) {
	dir, origin, calls, grant := captureFixture(t, "evidence-cli")
	run := func(t *testing.T, want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := RunCLI(t.Context(), dir, append([]string{"--client", grant.Owner}, args...), &out); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		if strings.Contains(out.String(), grant.Token) || strings.Contains(out.String(), `"lease"`) || !strings.Contains(out.String(), want) {
			t.Fatalf("%s output: %s", args[0], &out)
		}
	}

	run(t, `"control"`, "quick")
	if got := captureCallReceived(t, calls, "session.quick"); got.Capture != nil {
		t.Fatal("ordinary quick session enabled capture")
	}
	run(t, `"control"`, "start", "saved-profile", "--capture", "metadata", "--allowed-origin", origin)
	if got := captureCallReceived(t, calls, "session.start"); got.ProfileID != "saved-profile" || got.Capture == nil || !got.Capture.Enabled || got.Capture.CaptureBodies != "none" || got.AllowedOrigins == nil || (*got.AllowedOrigins)[0] != origin || got.PageLoading != nil {
		t.Fatalf("saved profile capture: %+v", got.Capture)
	}
	run(t, `"control"`, "quick", origin, "--capture-variant", "sample_v1", "--capture", "documents", "--allowed-origin", origin)
	if got := captureCallReceived(t, calls, "session.quick"); got.Capture == nil || got.Capture.CaptureBodies != "documents" || got.Capture.Variant != "sample_v1" || got.URL != origin {
		t.Fatalf("quick capture policy: %+v", got.Capture)
	}
	t.Run("advanced policy", func(t *testing.T) {
		captureStdin(t, `{"type":"session.quick","allowedOrigins":["`+origin+`"],"capture":{"enabled":true,"captureBodies":"all","excludeResourceTypes":["document"],"maxBodyBytesPerResponse":512}}`)
		run(t, `"control"`, "command", "-")
		if got := captureCallReceived(t, calls, "session.quick"); got.Capture == nil || got.Capture.CaptureBodies != "all" || len(got.Capture.ExcludeResourceTypes) != 1 || got.Capture.MaxBodyBytesPerResponse != 512 {
			t.Fatalf("raw capture policy: %+v", got.Capture)
		}
	})
	run(t, `"captureStats"`, "capture-stats", grant.SessionID)
	if got := captureCallReceived(t, calls, "session.capture.stats"); got.SessionID != grant.SessionID || got.Lease != nil || got.RequestID != "" {
		t.Fatal("stats should send only the session selector")
	}
	run(t, `"captureSummary"`, "capture-export", grant.SessionID, "--request-id", "retry-one")
	if got := captureCallReceived(t, calls, "session.capture.export"); got.SessionID != grant.SessionID || got.RequestID != "retry-one" || got.Lease == nil || *got.Lease != grant {
		t.Fatal("export lost the request ID or private grant")
	}
	run(t, `"evidence-artifact"`, "capture-export", grant.SessionID)
	if got := captureCallReceived(t, calls, "session.capture.export"); got.RequestID == "" {
		t.Fatal("export omitted its generated request ID")
	}
	t.Run("offline replay", func(t *testing.T) {
		run(t, `"cacheOnly": true`, "capture-replay", "evidence-artifact")
		if got := captureCallReceived(t, calls, "capture.replay"); len(got.Input) > 0 || got.ArtifactID != "evidence-artifact" {
			t.Fatal("unexpected replay index input")
		}
		captureStdin(t, `{"method":"GET","url":"`+origin+`/fixture","resource":"document"}`)
		run(t, `"cacheOnly": true`, "capture-replay", "evidence-artifact", "-")
		if got := captureCallReceived(t, calls, "capture.replay"); len(got.Input) == 0 || got.SessionID != "" || got.Lease != nil {
			t.Fatal("expected offline key without a browser grant")
		}
	})
	t.Run("lookup", func(t *testing.T) {
		captureStdin(t, `{"method":"GET","url":"`+origin+`/fixture","resource":"document","variant":"sample_v1"}`)
		run(t, `"bodyBase64": "PGh0bWw+PC9odG1sPg=="`, "capture-lookup", "evidence-artifact", "-")
		got := captureCallReceived(t, calls, "capture.lookup")
		var lookup domain.CaptureLookup
		if err := json.Unmarshal(got.Input, &lookup); err != nil || got.ArtifactID != "evidence-artifact" || got.SessionID != "" || got.Lease != nil || lookup != (domain.CaptureLookup{Method: "GET", URL: origin + "/fixture", Resource: "document", Variant: "sample_v1"}) {
			t.Fatalf("lookup: %+v, %v", lookup, err)
		}
	})
}

func TestCLICaptureRejectsMalformedRequests(t *testing.T) {
	dir, origin, calls, _ := captureFixture(t, "evidence-cli")
	for _, args := range [][]string{
		{"quick", "--capture", "documents"},
		{"quick", "--capture", "none", "--allowed-origin", origin},
		{"quick", "--capture", "documents", "--capture", "all", "--allowed-origin", origin},
		{"quick", "--capture"},
		{"quick", "--capture", "all", "--allowed-origin", "--console-capture"},
		{"quick", "--capture", "all", "--allowed-origin", origin + "/path"},
		{"quick", "--capture", "all", "--allowed-origin", origin, "--allowed-origin", origin + "/"},
		{"quick", "--capture-variant", "variant"},
		{"quick", "--capture", "all", "--capture-variant", "one", "--capture-variant", "two", "--allowed-origin", origin},
		{"quick", "--capture", "all", "--capture-variant", "bad variant", "--allowed-origin", origin},
		{"capture-stats", "session", "extra"},
		{"capture-export", "session", "--request-id", "--extra"},
		{"capture-export", "session", "--request-id", "one", "--request-id", "two"},
		{"capture-lookup", "artifact", `{"method":"GET"}`},
	} {
		if err := RunCLI(t.Context(), dir, append([]string{"--client", "evidence-cli"}, args...), io.Discard); err == nil {
			t.Errorf("accepted invalid arguments %v", args)
		}
	}
	t.Run("invalid raw policy", func(t *testing.T) {
		captureStdin(t, `{"type":"session.quick","allowedOrigins":["`+origin+`"],"capture":{"enabled":false}}`)
		if err := RunCLI(t.Context(), dir, []string{"--client", "evidence-cli", "command", "-"}, io.Discard); err == nil {
			t.Error("accepted a capture policy without explicit opt-in")
		}
	})
	for name, input := range map[string]string{
		"missing method": `{"url":"` + origin + `/fixture","resource":"document"}`,
		"wrong method":   `{"method":"POST","url":"` + origin + `/fixture","resource":"document"}`,
		"duplicate":      `{"method":"POST","method":"GET","url":"` + origin + `/fixture","resource":"document"}`,
		"field alias":    `{"Method":"GET","url":"` + origin + `/fixture","resource":"xhr"}`,
		"null variant":   `{"method":"GET","url":"` + origin + `/fixture","resource":"fetch","variant":null}`,
		"query":          `{"method":"GET","url":"` + origin + `/fixture?fixture_secret=1","resource":"document"}`,
		"unknown":        `{"method":"GET","url":"` + origin + `/fixture","resource":"document","fixture_secret":true}`,
		"trailing":       `{"method":"GET","url":"` + origin + `/fixture","resource":"document"} {}`,
		"oversized":      strings.Repeat(" ", 16<<10) + `{"method":"GET","url":"` + origin + `/fixture","resource":"document"}`,
	} {
		t.Run(name, func(t *testing.T) {
			captureStdin(t, input)
			if err := RunCLI(t.Context(), dir, []string{"--client", "evidence-cli", "capture-lookup", "artifact", "-"}, io.Discard); err == nil || strings.Contains(err.Error(), "fixture_secret") {
				t.Errorf("expected a redacted validation error, got %v", err)
			}
		})
	}
	if len(calls) != 0 {
		t.Fatal("invalid capture request reached the command API")
	}
}

func TestMCPCaptureTransport(t *testing.T) {
	dir, origin, calls, grant := captureFixture(t, "evidence-mcp")
	client, err := NewClient(dir, grant.Owner, false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	st, ct := mcp.NewInMemoryTransports()
	ctx := t.Context()
	server, err := NewMCPServer(client).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	peer, err := mcp.NewClient(&mcp.Implementation{Name: "capture-fixture", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		result, err := peer.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	valid := []struct {
		tool, kind, want string
		args             map[string]any
	}{
		{"aperture_start", "session.quick", "control", map[string]any{"allowedOrigins": []string{origin}, "capture": map[string]any{"enabled": true, "captureBodies": "all", "includeResourceTypes": []string{"xhr", "fetch"}, "maxTotalBytes": 4096}}},
		{"aperture_capture", "session.capture.stats", "captureStats", map[string]any{"operation": "stats", "sessionId": grant.SessionID}},
		{"aperture_capture", "capture.replay", "captureReplay", map[string]any{"operation": "replay", "artifactId": "evidence-artifact"}},
		{"aperture_capture", "capture.replay", "cacheOnly", map[string]any{"operation": "replay", "artifactId": "evidence-artifact", "input": map[string]any{"method": "GET", "url": origin + "/fixture", "resource": "document"}}},
		{"aperture_capture", "session.capture.export", "captureSummary", map[string]any{"operation": "export", "sessionId": grant.SessionID, "requestId": "mcp-retry"}},
		{"aperture_capture", "capture.lookup", "bodyBase64", map[string]any{"operation": "lookup", "artifactId": "evidence-artifact", "input": map[string]any{"method": "GET", "url": origin + "/fixture", "resource": "xhr"}}},
	}
	for _, tc := range valid {
		result := call(tc.tool, tc.args)
		public, err := json.Marshal(result)
		if err != nil || result.IsError || !bytes.Contains(public, []byte(tc.want)) || bytes.Contains(public, []byte(grant.Token)) {
			t.Fatalf("%s failed: %s, %v", tc.kind, public, err)
		}
		command := captureCallReceived(t, calls, tc.kind)
		switch tc.kind {
		case "session.quick":
			if command.Capture == nil || !command.Capture.Enabled || command.Capture.CaptureBodies != "all" || command.Capture.MaxTotalBytes != 4096 || len(command.Capture.IncludeResourceTypes) != 2 {
				t.Fatal("MCP start lost capture options")
			}
		case "session.capture.export":
			if command.RequestID != "mcp-retry" || command.Lease == nil || *command.Lease != grant {
				t.Fatal("MCP export lost the request ID or private grant")
			}
		case "capture.lookup":
			var lookup domain.CaptureLookup
			if err := json.Unmarshal(command.Input, &lookup); err != nil || command.ArtifactID != "evidence-artifact" || command.Lease != nil || lookup != (domain.CaptureLookup{Method: "GET", URL: origin + "/fixture", Resource: "xhr"}) {
				t.Fatalf("MCP lookup: %+v, %v", lookup, err)
			}
		}
	}
	for _, args := range []any{
		map[string]any{"operation": "stats"},
		map[string]any{"operation": "replay", "artifactId": "saved", "sessionId": grant.SessionID},
		map[string]any{"operation": "replay", "artifactId": "saved", "input": map[string]any{"url": "https://example.test"}},
		map[string]any{"operation": "stats", "sessionId": grant.SessionID, "requestId": ""},
		map[string]any{"operation": "export", "sessionId": grant.SessionID, "artifactId": "artifact"},
		map[string]any{"operation": "export", "sessionId": grant.SessionID, "lease": grant},
		map[string]any{"operation": "lookup", "artifactId": "artifact", "input": map[string]any{"method": "GET", "url": origin, "resource": "document", "headers": map[string]any{}}},
		map[string]any{"operation": "lookup", "artifactId": "artifact", "input": map[string]any{"method": "GET", "url": origin + "?test=1", "resource": "document"}},
		map[string]any{"operation": "lookup", "artifactId": "artifact", "input": nil},
		json.RawMessage(`{"operation":"export","operation":"stats","sessionId":"evidence-session"}`),
	} {
		if result := call("aperture_capture", args); !result.IsError {
			t.Errorf("MCP accepted invalid capture arguments")
		}
	}
	for _, args := range []any{
		map[string]any{"capture": map[string]any{"enabled": true}},
		map[string]any{"allowedOrigins": []string{origin}, "capture": map[string]any{"enabled": false}},
		map[string]any{"allowedOrigins": []string{origin}, "capture": map[string]any{"enabled": true, "captureBodies": "metadata"}},
		map[string]any{"allowedOrigins": []string{origin}, "capture": nil},
		json.RawMessage(`{"allowedOrigins":["` + origin + `"],"capture":{"enabled":false,"enabled":true}}`),
	} {
		if result := call("aperture_start", args); !result.IsError {
			t.Error("MCP start accepted invalid capture settings")
		}
	}
	if len(calls) != 0 {
		t.Fatal("MCP invalid arguments reached the command API")
	}
}
