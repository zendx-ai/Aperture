package api

import (
	"bufio"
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
)

type sseFrame struct {
	ID    string
	Event string
	Data  string
}

func readSSEFrames(t *testing.T, r *http.Response, out chan<- sseFrame, errCh chan<- error) {
	t.Helper()
	scanner := bufio.NewScanner(r.Body)
	var cur sseFrame
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if cur.Event != "" || cur.Data != "" || cur.ID != "" {
				out <- cur
				cur = sseFrame{}
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			out <- sseFrame{Event: "_comment", Data: strings.TrimSpace(strings.TrimPrefix(line, ":"))}
			continue
		}
		switch {
		case strings.HasPrefix(line, "id:"):
			cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			part := strings.TrimPrefix(line, "data:")
			part = strings.TrimPrefix(part, " ")
			if cur.Data == "" {
				cur.Data = part
			} else {
				cur.Data += "\n" + part
			}
		}
	}
	if err := scanner.Err(); err != nil {
		errCh <- err
		return
	}
	errCh <- nil
}

func nextSSEFrame(t *testing.T, frames <-chan sseFrame, timeout time.Duration, skipComments bool) sseFrame {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatal("sse channel closed")
			}
			if skipComments && f.Event == "_comment" {
				continue
			}
			return f
		case <-deadline:
			t.Fatalf("timed out waiting %v for SSE frame", timeout)
		}
	}
}

func TestHTTPEventStreamReplayResetHeartbeatAndLimits(t *testing.T) {
	dataDir := privateTempDir(t)
	ws, err := workspace.New(dataDir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	srv, err := New(ws, Options{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	srv.sseHeartbeat = 40 * time.Millisecond
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	token := apitest.GeneratedToken(t, dataDir)
	openStream := func(lastID string) (*http.Response, error) {
		req, err := http.NewRequest("GET", ts.URL+"/api/events", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if lastID != "" {
			req.Header.Set("Last-Event-ID", lastID)
		}
		return http.DefaultClient.Do(req)
	}

	// Reject query string credentials.
	for _, query := range []string{"?token=abc", "?access_token=abc"} {
		req, _ := http.NewRequest("GET", ts.URL+"/api/events"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("%s status %d, want 400", query, resp.StatusCode)
		}
	}

	// Open initial stream, receive ready + heartbeat comment + ping.
	resp, err := openStream("")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body.Close()
		t.Fatalf("unexpected SSE headers: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	frames := make(chan sseFrame, 32)
	errCh := make(chan error, 1)
	go readSSEFrames(t, resp, frames, errCh)

	ready := nextSSEFrame(t, frames, time.Second, true)
	if ready.Event != "ready" || ready.ID == "" {
		resp.Body.Close()
		t.Fatalf("unexpected ready frame: %+v", ready)
	}

	sawComment := false
	sawPing := false
	deadline := time.Now().Add(time.Second)
	for (!sawComment || !sawPing) && time.Now().Before(deadline) {
		f := nextSSEFrame(t, frames, time.Second, false)
		if f.Event == "_comment" && f.Data == "heartbeat" {
			sawComment = true
		}
		if f.Event == "ping" {
			sawPing = true
		}
	}
	if !sawComment || !sawPing {
		resp.Body.Close()
		t.Fatalf("expected heartbeat comment & ping event, got comment=%v ping=%v", sawComment, sawPing)
	}
	resp.Body.Close()

	// Trigger a real committed mutation and check replay via Last-Event-ID.
	res, err := ws.Execute(context.Background(), domain.Command{
		Type:  "profile.create",
		Input: json.RawMessage(`{"name":"SSE Profile secret-bearer-leak","engine":"chromium","startUrl":"https://example.test"}`),
	}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data.Profile == nil {
		t.Fatal("missing created profile")
	}

	respReplay, err := openStream(ready.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer respReplay.Body.Close()
	rFrames := make(chan sseFrame, 16)
	rErr := make(chan error, 1)
	go readSSEFrames(t, respReplay, rFrames, rErr)
	replayReady := nextSSEFrame(t, rFrames, time.Second, true) // ready
	if replayReady.Event != "ready" || replayReady.ID != ready.ID {
		respReplay.Body.Close()
		t.Fatalf("expected ready to keep client resume cursor %q, got %+v", ready.ID, replayReady)
	}
	ev := nextSSEFrame(t, rFrames, time.Second, true)
	if ev.Event != "state" || strings.Contains(ev.Data, "secret-bearer-leak") {
		t.Fatalf("unexpected replayed event: %+v", ev)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(ev.Data), &payload); err != nil || payload["command"] != "profile.create" {
		t.Fatalf("unexpected event payload: %s (%v)", ev.Data, err)
	}
	respReplay.Body.Close()

	// Future / malformed / wrong-boot cursor triggers reset.
	for _, cursor := range []string{"00000000:1", ready.ID[:len(ready.ID)-1] + "999999", "not-a-cursor"} {
		rBad, err := openStream(cursor)
		if err != nil {
			t.Fatal(err)
		}
		badFrames := make(chan sseFrame, 8)
		badErr := make(chan error, 1)
		go readSSEFrames(t, rBad, badFrames, badErr)
		fReset := nextSSEFrame(t, badFrames, time.Second, true)
		fReady := nextSSEFrame(t, badFrames, time.Second, true)
		rBad.Body.Close()
		if fReset.Event != "reset" || fReady.Event != "ready" {
			t.Fatalf("cursor %q got (%+v, %+v), want reset then ready", cursor, fReset, fReady)
		}
	}

	// Enforce 8-stream limit per credential and slot release on disconnect.
	limitSecret, limitMeta, err := srv.tokens.Create("sse-limit-test", "read")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = srv.tokens.Revoke(limitMeta.ID) }()
	openLimitStream := func() (*http.Response, error) {
		req, err := http.NewRequest("GET", ts.URL+"/api/events", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+limitSecret)
		return http.DefaultClient.Do(req)
	}
	opened := make([]*http.Response, 0, maxSSEStreamsPerCredential)
	for i := 0; i < maxSSEStreamsPerCredential; i++ {
		r, err := openLimitStream()
		if err != nil || r.StatusCode != 200 {
			for _, x := range opened {
				x.Body.Close()
			}
			t.Fatalf("stream %d failed: %v status=%d", i, err, r.StatusCode)
		}
		opened = append(opened, r)
	}
	ninth, err := openLimitStream()
	if err != nil {
		t.Fatal(err)
	}
	ninth.Body.Close()
	if ninth.StatusCode != 429 {
		for _, x := range opened {
			x.Body.Close()
		}
		t.Fatalf("9th stream status %d, want 429", ninth.StatusCode)
	}
	opened[0].Body.Close()
	deadline = time.Now().Add(time.Second)
	var recovered bool
	for time.Now().Before(deadline) {
		r, err := openLimitStream()
		if err == nil && r.StatusCode == 200 {
			r.Body.Close()
			recovered = true
			break
		}
		if r != nil {
			r.Body.Close()
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !recovered {
		t.Fatal("stream slot was not released after disconnect")
	}
	for _, x := range opened[1:] {
		x.Body.Close()
	}

	// Idle stream closes promptly when its bearer token is rotated/revoked.
	tokSecret, tokMeta, err := srv.tokens.Create("sse-idle-test", "read")
	if err != nil {
		t.Fatal(err)
	}
	reqIdle, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	reqIdle.Header.Set("Authorization", "Bearer "+tokSecret)
	respIdle, err := http.DefaultClient.Do(reqIdle)
	if err != nil || respIdle.StatusCode != 200 {
		t.Fatalf("idle stream failed: %v", err)
	}
	defer respIdle.Body.Close()
	idleFrames := make(chan sseFrame, 8)
	idleErr := make(chan error, 1)
	go readSSEFrames(t, respIdle, idleFrames, idleErr)
	_ = nextSSEFrame(t, idleFrames, time.Second, true)

	if _, err := srv.tokens.Revoke(tokMeta.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-idleErr:
	case <-time.After(time.Second):
		t.Fatal("revoking bearer token did not close idle SSE stream promptly")
	}

	// Token rotation via HTTP also closes an idle stream promptly.
	rotSecret, rotMeta, err := srv.tokens.Create("sse-rotate-test", "read")
	if err != nil {
		t.Fatal(err)
	}
	reqRot, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	reqRot.Header.Set("Authorization", "Bearer "+rotSecret)
	respRot, err := http.DefaultClient.Do(reqRot)
	if err != nil || respRot.StatusCode != 200 {
		t.Fatalf("rotate stream failed: %v", err)
	}
	defer respRot.Body.Close()
	rotFrames := make(chan sseFrame, 8)
	rotErr := make(chan error, 1)
	go readSSEFrames(t, respRot, rotFrames, rotErr)
	_ = nextSSEFrame(t, rotFrames, time.Second, true)

	cookie := bootstrapUI(t, srv, ts.URL)
	rotPost, _ := http.NewRequest("POST", ts.URL+"/api/connection/tokens/"+rotMeta.ID+"/rotate", nil)
	rotPost.AddCookie(cookie)
	rotResp, err := http.DefaultClient.Do(rotPost)
	if err != nil {
		t.Fatal(err)
	}
	rotResp.Body.Close()
	if rotResp.StatusCode != 200 {
		t.Fatalf("rotate endpoint status %d, want 200", rotResp.StatusCode)
	}
	select {
	case <-rotErr:
	case <-time.After(time.Second):
		t.Fatal("rotating bearer token did not close idle SSE stream promptly")
	}

	// srv.Close shuts down an idle SSE connection immediately.
	reqClose, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	reqClose.Header.Set("Authorization", "Bearer "+token)
	respClose, err := http.DefaultClient.Do(reqClose)
	if err != nil || respClose.StatusCode != 200 {
		t.Fatalf("close stream failed: %v", err)
	}
	closeDone := make(chan error, 1)
	go readSSEFrames(t, respClose, make(chan sseFrame, 8), closeDone)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = srv.Close()
	}()
	select {
	case <-closeDone:
	case <-time.After(time.Second):
		t.Fatal("srv.Close did not close idle SSE stream promptly")
	}
	respClose.Body.Close()
	wg.Wait()
}
