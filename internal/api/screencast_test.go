package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/api/apitest"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/coder/websocket"
)

type fakeScreencastRuntime struct {
	matrixBrowser
	mu       sync.Mutex
	frames   chan domain.ScreencastFrame
	inputs   chan domain.ScreencastInput
	released chan string
}

func (f *fakeScreencastRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	v := "test"
	return []domain.EngineStatus{{ID: "chromium", Name: "Chromium", Available: true, Version: &v}}, nil
}

func (f *fakeScreencastRuntime) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	pid := "page1"
	return domain.RuntimeSessionInfo{Version: "test", Pages: []domain.PageInfo{{ID: pid, Title: "Test", URL: "https://example.test", Revision: 1}}, ActivePageID: &pid}, nil
}

func (f *fakeScreencastRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}

func (f *fakeScreencastRuntime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	pid := "page1"
	return domain.RuntimeSessionInfo{Version: "test", Pages: []domain.PageInfo{{ID: pid, Title: "Test", URL: "https://example.test", Revision: 1}}, ActivePageID: &pid}, nil
}

func (f *fakeScreencastRuntime) StartScreencast(ctx context.Context, _ string, _ []string) (<-chan domain.ScreencastFrame, func(), error) {
	f.mu.Lock()
	ch := make(chan domain.ScreencastFrame, 4)
	f.frames = ch
	f.mu.Unlock()
	ch <- domain.ScreencastFrame{
		Type:              "frame",
		PageID:            "page1",
		DocKey:            "frame1:1",
		FrameID:           "f1",
		Origin:            "https://example.test",
		Width:             800,
		Height:            600,
		DeviceScaleFactor: 1,
		PageScaleFactor:   1,
		MIMEType:          "image/jpeg",
		Data:              "AQID",
	}
	return ch, func() {
		f.mu.Lock()
		if f.frames == ch {
			f.frames = nil
			close(ch)
		}
		f.mu.Unlock()
	}, nil
}

func (f *fakeScreencastRuntime) ScreencastInput(_ context.Context, _ string, _ []string, in domain.ScreencastInput) error {
	f.inputs <- in
	return nil
}

func (f *fakeScreencastRuntime) ReleaseScreencastInputs(sessionID string) {
	select {
	case f.released <- sessionID:
	default:
	}
}

func TestHTTPScreencastAuthSingleViewerSerializationAndControlLoss(t *testing.T) {
	dir := privateTempDir(t)
	rt := &fakeScreencastRuntime{
		inputs:   make(chan domain.ScreencastInput, 8),
		released: make(chan string, 4),
	}
	ws, err := workspace.New(dir, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	srv, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	human := domain.Principal{Kind: "human", ID: "local-user"}
	prof, err := ws.Execute(context.Background(), domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"WS Test","engine":"chromium","startUrl":"https://example.test"}`),
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	started, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.start",
		ProfileID: prof.Data.Profile.ID,
		Display:   domain.DisplayHeadless,
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	sid := started.Data.Session.ID

	// Admin bearer token must be rejected from screencast WebSocket endpoint.
	adminTok := apitest.GeneratedToken(t, dir)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/sessions/" + sid + "/screencast"
	if _, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + adminTok}},
	}); err == nil {
		t.Fatal("expected admin bearer token to be rejected")
	} else if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("expected 403 for admin token, got err=%v resp=%v", err, resp)
	}

	cookie := bootstrapUI(t, srv, ts.URL)

	// Cross-origin request must be refused.
	if _, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}, "Origin": {"https://evil.test"}},
	}); err == nil {
		t.Fatal("expected cross-origin screencast connection to fail")
	} else if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("expected 403 for cross-origin, got err=%v resp=%v", err, resp)
	}

	// Valid human WebSocket connects, receives initial frame, rejects second viewer, forwards input, and closes on control release.
	c1, _, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}},
	})
	if err != nil {
		t.Fatalf("first screencast WS dial failed: %v", err)
	}
	defer c1.CloseNow()

	// Second simultaneous viewer must be rejected atomically with 409.
	if _, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}},
	}); err == nil {
		t.Fatal("expected second concurrent viewer to be rejected")
	} else if resp == nil || resp.StatusCode != 409 {
		t.Fatalf("expected 409 viewer_active, got err=%v resp=%v", err, resp)
	}

	// Read frame from server.
	rCtx, rCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, frameRaw, err := c1.Read(rCtx)
	rCancel()
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var frame domain.ScreencastFrame
	if err := json.Unmarshal(frameRaw, &frame); err != nil || frame.FrameID != "f1" {
		t.Fatalf("unexpected frame payload: %s (%v)", frameRaw, err)
	}

	// Send click input and verify Workspace serialized dispatch reached runtime.
	inPayload, _ := json.Marshal(domain.ScreencastInput{
		Type: "mouseDown", PageID: "page1", DocKey: "frame1:1", FrameID: "f1", Width: 800, Height: 600, X: 100, Y: 120, Button: "left",
	})
	if err := c1.Write(context.Background(), websocket.MessageText, inPayload); err != nil {
		t.Fatalf("write input: %v", err)
	}
	select {
	case got := <-rt.inputs:
		if got.Type != "mouseDown" || got.X != 100 || got.Y != 120 {
			t.Fatalf("unexpected forwarded input: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forwarded screencast input")
	}

	// Releasing human control immediately closes active screencast WS and clears inputs.
	if _, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.release",
		SessionID: sid,
	}, human); err != nil {
		t.Fatalf("session.release: %v", err)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _, readErr := c1.Read(closeCtx)
	closeCancel()
	if readErr == nil {
		t.Fatal("expected WebSocket to close immediately after control release")
	}
	select {
	case relID := <-rt.released:
		if relID != sid {
			t.Fatalf("unexpected released session ID: %q", relID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected ReleaseScreencastInputs on control loss")
	}

	// Priority release queue preserves mouseUp / keyUp cleanly across sessions.
	sess2 := startSession(t, ws, human)
	c2, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/sessions/"+sess2+"/screencast", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}, "Origin": {ts.URL}},
	})
	if err != nil {
		t.Fatalf("dial second screencast: %v", err)
	}
	defer c2.CloseNow()
	_, frame2Raw, err := c2.Read(context.Background())
	if err != nil {
		t.Fatalf("read second frame: %v", err)
	}
	var f2 domain.ScreencastFrame
	_ = json.Unmarshal(frame2Raw, &f2)
	relPayload, _ := json.Marshal(domain.ScreencastInput{
		Type: "mouseUp", PageID: f2.PageID, DocKey: f2.DocKey, FrameID: f2.FrameID, Width: f2.Width, Height: f2.Height, X: 10, Y: 10, Button: "left",
	})
	if err := c2.Write(context.Background(), websocket.MessageText, relPayload); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-rt.inputs:
		if got.Type != "mouseUp" {
			t.Fatalf("expected mouseUp, got %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for release input")
	}
}

func startSession(t *testing.T, ws *workspace.Workspace, human domain.Principal) string {
	t.Helper()
	prof, err := ws.Execute(context.Background(), domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"Screencast Helper","engine":"chromium","startUrl":"https://example.test"}`),
	}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ws.Execute(context.Background(), domain.Command{
		Type:      "session.start",
		ProfileID: prof.Data.Profile.ID,
		Display:   domain.DisplayHeadless,
	}, human)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = ws.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: res.Data.Session.ID}, human)
	})
	return res.Data.Session.ID
}
