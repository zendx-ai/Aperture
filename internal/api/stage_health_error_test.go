package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/agent"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type stagedLaunchBrowser struct {
	matrixBrowser
	stageErr error
	health   domain.SessionHealth
	running  bool
}

func (b *stagedLaunchBrowser) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	if b.stageErr != nil {
		return domain.RuntimeSessionInfo{}, b.stageErr
	}
	b.running = true
	pageID := "p1"
	return domain.RuntimeSessionInfo{
		Version:      "test/1",
		ActivePageID: &pageID,
		Pages:        []domain.PageInfo{{ID: pageID, URL: "https://example.test/page", Title: "Example"}},
	}, nil
}

func (b *stagedLaunchBrowser) Health(context.Context, string) (domain.SessionHealth, error) {
	return b.health, nil
}

type stagedRuntimeError struct{ code, message, stage string }

func (e stagedRuntimeError) Error() string        { return e.message }
func (e stagedRuntimeError) CodeValue() string    { return e.code }
func (e stagedRuntimeError) MessageValue() string { return e.message }
func (e stagedRuntimeError) StageValue() string   { return e.stage }

func TestHTTPAndClientPreserveLaunchStageAndHealthDetails(t *testing.T) {
	dir := privateTempDir(t)
	rt := &stagedLaunchBrowser{
		stageErr: stagedRuntimeError{code: "ENGINE_LAUNCH_FAILED", message: "Worker did not attach.", stage: "cdp_attach"},
	}
	ws, err := workspace.New(dir, rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	svc, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close() })
	srv := httptest.NewServer(svc.Handler())
	t.Cleanup(srv.Close)

	token, meta, err := svc.tokens.Create("stage-test", "admin")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify HTTP error payload includes "stage".
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/command", strings.NewReader(`{"type":"session.quick"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var payload struct {
		Error struct {
			Code  string `json:"code"`
			Stage string `json:"stage"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != "engine_launch_failed" || payload.Error.Stage != "cdp_attach" {
		t.Fatalf("expected stage=cdp_attach in HTTP error, got %+v", payload.Error)
	}

	// 2. Verify CLI/agent client surfaces [stage=cdp_attach].
	t.Setenv("APERTURE_URL", srv.URL)
	t.Setenv("APERTURE_TOKEN", token)
	t.Setenv("APERTURE_CLIENT", "stage-cli")
	var out bytes.Buffer
	err = agent.RunCLI(t.Context(), dir, []string{"quick"}, &out)
	if err == nil || !strings.Contains(err.Error(), "[stage=cdp_attach]") {
		t.Fatalf("expected CLI error to include [stage=cdp_attach], got %v", err)
	}

	// 3. Verify HTTP error payload includes details.health when navigation fails fast on a crashed session.
	rt.stageErr = nil
	rt.health = domain.SessionHealth{SessionID: "dead", Status: "crashed", RuntimeReachable: false, Reason: "session_closed: exited"}
	started, err := ws.Execute(t.Context(), domain.Command{Type: "session.quick", URL: "https://example.test/page"}, domain.Principal{Kind: "agent", ID: "stage-cli", CredentialID: meta.ID})
	if err != nil {
		t.Fatal(err)
	}
	actBody, _ := json.Marshal(domain.Command{
		Type:      "session.act",
		SessionID: started.Data.Session.ID,
		Lease:     started.Data.Lease,
		Action:    &domain.BrowserAction{Type: "navigate", URL: "https://target.example.test/next"},
	})
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/command", bytes.NewReader(actBody))
	req2.Header.Set("Authorization", "Bearer "+token)
	req2.Header.Set("X-Aperture-Client", "stage-cli")
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var healthPayload struct {
		Error struct {
			Code    string                   `json:"code"`
			Details domain.ValidationDetails `json:"details"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&healthPayload); err != nil {
		t.Fatal(err)
	}
	if healthPayload.Error.Code != "session_not_running" || healthPayload.Error.Details.Health == nil || healthPayload.Error.Details.Health.TargetOrigin != "https://target.example.test" {
		t.Fatalf("expected details.health with pending target origin in HTTP error, got %+v", healthPayload.Error)
	}
}
