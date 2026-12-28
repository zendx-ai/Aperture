package api

import (
	"bytes"
	"context"
	"encoding/json"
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
)

func TestScopedNavigationAndBlankEvaluationThroughCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	ws, dir := chromiumCLIWorkspace(t, ctx, "run")
	var reached atomic.Bool
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/fixture-private-path" {
			reached.Store(true)
		}
		_, _ = w.Write([]byte("<!doctype html><title>Fixture excluded</title>"))
	}))
	defer denied.Close()
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/redirect" {
			http.Redirect(w, req, denied.URL+"/fixture-private-path?token=fixture-private-query#fixture-private-fragment", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><title>Fixture allowed</title><script>console.info("approved fixture output")</script>`))
	}))
	defer allowed.Close()
	human := domain.Principal{Kind: "human", ID: "scope-fixture-human"}
	profile, err := ws.Execute(ctx, domain.Command{
		Type: "profile.create", Input: json.RawMessage(`{"name":"Scope fixture","engine":"chromium"}`),
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	cli := func(args ...string) error {
		t.Helper()
		output.Reset()
		return agent.RunCLI(ctx, dir, args, &output)
	}
	if err := cli("start", profile.Data.Profile.ID, "--display", "headless", "--allowed-origin", allowed.URL, "--console-capture"); err != nil {
		t.Fatal(err)
	}
	var started domain.CommandData
	if err := json.Unmarshal(output.Bytes(), &started); err != nil || started.Session == nil {
		t.Fatalf("missing session: %v", err)
	}
	sid := started.Session.ID
	checkOperation := func(message, wantStatus, wantControl string) {
		t.Helper()
		_, operation, ok := strings.Cut(message, " Operation ID: ")
		if !ok {
			t.Fatalf("missing operation ID: %s", message)
		}
		operation, _, _ = strings.Cut(operation, ".")
		state, err := ws.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		foundSession := false
		for _, session := range state.Sessions {
			if session.ID != sid {
				continue
			}
			foundSession = true
			if session.Control != wantControl {
				t.Fatalf("control = %s, want %s", session.Control, wantControl)
			}
		}
		if !foundSession {
			t.Fatal("session missing")
		}
		for _, receipt := range state.Operations {
			if receipt.ID == operation {
				if receipt.Status != wantStatus {
					t.Fatalf("operation status = %s, want %s", receipt.Status, wantStatus)
				}
				return
			}
		}
		t.Fatal("operation receipt missing")
	}
	err = cli("evaluate", sid, "document.title", "--request-id", "blank-fixture")
	if err == nil || !strings.HasPrefix(err.Error(), "frame_out_of_scope: The page is at about:blank.") || !strings.Contains(err.Error(), "Navigate to an allowed origin before evaluating") {
		t.Fatalf("blank evaluation: %v", err)
	}
	checkOperation(err.Error(), "failed", "agent")
	if replay := cli("evaluate", sid, "document.title", "--request-id", "blank-fixture"); replay == nil || replay.Error() != err.Error() {
		t.Fatalf("blank evaluation replay: %v", replay)
	}
	frameErr := cli("evaluate", sid, "document.title", "--frame", "#nested", "--request-id", "blank-frame-fixture")
	if frameErr == nil || !strings.HasPrefix(frameErr.Error(), "frame_out_of_scope: The page is at about:blank.") {
		t.Fatalf("scoped blank evaluation traversed frames: %v", frameErr)
	}
	checkOperation(frameErr.Error(), "failed", "agent")
	navigate := func(address, requestID string) error {
		t.Helper()
		action, _ := json.Marshal(domain.BrowserAction{Type: "navigate", URL: address})
		return cli("act", sid, string(action), "--request-id", requestID)
	}
	if err := navigate(allowed.URL, "allowed-fixture"); err != nil {
		t.Fatal(err)
	}
	if err := cli("evaluate", sid, "document.title"); err != nil || !strings.Contains(output.String(), "Fixture allowed") {
		t.Fatalf("allowed evaluation: %v", err)
	}
	if err := cli("console", sid); err != nil || !strings.Contains(output.String(), "approved fixture output") {
		t.Fatalf("missing allowed console output: %v", err)
	}
	err = navigate(allowed.URL+"/redirect", "redirect-fixture")
	if err == nil || !strings.HasPrefix(err.Error(), "scope_violation: The browser reached a destination outside the allowed origins ("+denied.URL+").") || strings.Contains(err.Error(), "fixture-private-") || !reached.Load() {
		t.Fatalf("redirect scope violation: %v", err)
	}
	checkOperation(err.Error(), "uncertain", "attention")
	if replay := navigate(allowed.URL+"/redirect", "redirect-fixture"); replay == nil || replay.Error() != err.Error() {
		t.Fatalf("redirect replay: %v", replay)
	}
}

func chromiumCLIWorkspace(t *testing.T, ctx context.Context, scope string) (*workspace.Workspace, string) {
	t.Helper()
	dir := privateTempDir(t)
	runtime := browser.New(dir)
	ws, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	engines, err := runtime.Engines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	chromeAvailable := false
	for _, engine := range engines {
		chromeAvailable = chromeAvailable || engine.ID == "chromium" && engine.Available
	}
	if !chromeAvailable {
		t.Skip("native Chromium unavailable")
	}
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	token, _, err := service.tokens.Create("Local browser fixture", scope)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", token)
	t.Setenv("APERTURE_CLIENT", "scope-fixture")

	return ws, dir
}
