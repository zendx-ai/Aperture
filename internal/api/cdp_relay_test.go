package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/coder/websocket"
)

type relayBrowser struct {
	matrixBrowser
	endpoint           string
	onObserve          func()
	authenticatedProxy bool
}

func (relayBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{{ID: "chromium", Available: true}}, nil
}
func (relayBrowser) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{Version: "Chrome/154.0", Pages: []domain.PageInfo{}}, nil
}
func (b relayBrowser) CDPEndpoint(context.Context, string) (string, error) { return b.endpoint, nil }

func (b relayBrowser) ExternalCDPPolicy(string) (string, bool, error) {
	return "profile-context", b.authenticatedProxy, nil
}

func (b relayBrowser) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	if b.onObserve != nil {
		b.onObserve()
	}
	return domain.Observation{}, nil
}

type externalFixtureOptions struct {
	query              string
	onObserve          func()
	authenticatedProxy bool
}

func externalFixture(t *testing.T, options ...externalFixtureOptions) (*Server, *workspace.Workspace, *httptest.Server, domain.ExternalAttachment, string) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(256 << 20)
		discovery := false
		detachParent := ""
		for {
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			var msg struct {
				ID        int             `json:"id"`
				Method    string          `json:"method"`
				Params    json.RawMessage `json:"params"`
				SessionID string          `json:"sessionId"`
			}
			if json.Unmarshal(data, &msg) != nil {
				return
			}
			if msg.Method == "Target.setDiscoverTargets" {
				discovery = true
				if msg.ID > 0 && r.URL.Query().Get("discoverBeforeReply") == "true" {
					event := []byte(`{"method":"Target.targetCreated","params":{"targetInfo":{"targetId":"initial","browserContextId":"profile-context","type":"page","url":"http://127.0.0.1/lab"}}}`)
					if ws.Write(r.Context(), websocket.MessageText, event) != nil {
						return
					}
				}
			}
			result := any(map[string]any{})
			if msg.Method == "Target.detachFromTarget" {
				detachParent = msg.SessionID
			}
			if msg.Method == "Fixture.detachState" {
				result = map[string]string{"parent": detachParent}
			}
			if msg.Method == "Fixture.child" {
				event := []byte(`{"method":"Target.attachedToTarget","sessionId":"ours-session","params":{"sessionId":"child-session","targetInfo":{"targetId":"child","browserContextId":"profile-context","type":"iframe","url":"http://127.0.0.1/lab"}}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.excludeChild" {
				event := []byte(`{"method":"Target.targetInfoChanged","params":{"targetInfo":{"targetId":"child","browserContextId":"profile-context","type":"iframe","url":"chrome://settings"}}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.destroyTarget" {
				event := []byte(`{"method":"Target.targetDestroyed","params":{"targetId":"ours"}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.tabLifecycle" && discovery {
				for _, event := range []string{
					`{"method":"Target.targetCreated","params":{"targetInfo":{"targetId":"tab-1","browserContextId":"profile-context","type":"tab","url":""}}}`,
					`{"method":"Target.targetDestroyed","params":{"targetId":"tab-1"}}`,
				} {
					if ws.Write(r.Context(), websocket.MessageText, []byte(event)) != nil {
						return
					}
				}
			}
			if msg.Method == "Fixture.largeReply" {
				result = map[string]string{"data": strings.Repeat("x", 17<<20)}
			}
			if msg.Method == "Fixture.echo" {
				result = msg.Params
			}
			if msg.Method == "Target.getTargets" {
				targetType := r.URL.Query().Get("targetType")
				if targetType == "" {
					targetType = "page"
				}
				result = map[string]any{"targetInfos": []any{map[string]any{"targetId": "ours", "browserContextId": "profile-context", "type": targetType, "url": "http://127.0.0.1/lab"}, map[string]any{"targetId": "foreign", "type": "page", "url": "https://elsewhere.test", "browserContextId": "other"}}}
			}
			if msg.Method == "Page.getNavigationHistory" {
				result = map[string]any{"entries": []any{map[string]any{"id": 7, "url": "chrome://settings"}, map[string]any{"id": 8, "url": "http://127.0.0.1/lab"}}}
			}
			if msg.Method == "Target.getBrowserContexts" {
				result = map[string]any{"browserContextIds": []string{"profile-context", "other"}}
			}
			if msg.Method == "Target.createTarget" {
				result = map[string]any{"targetId": "created"}
			}
			if msg.Method == "Target.getTargetInfo" {
				result = map[string]any{"targetInfo": map[string]any{"targetId": "browser-target", "type": "browser", "title": "", "url": "", "attached": true}}
			}
			if msg.Method == "Target.attachToBrowserTarget" {
				result = map[string]any{"sessionId": "browser-session"}
			}
			if msg.Method == "Target.attachToTarget" {
				if r.URL.Query().Get("excludeBeforeReply") == "true" {
					event := []byte(`{"method":"Target.targetInfoChanged","params":{"targetInfo":{"targetId":"ours","browserContextId":"profile-context","type":"page","url":"chrome://settings"}}}`)
					if ws.Write(r.Context(), websocket.MessageText, event) != nil {
						return
					}
				}
				result = map[string]any{"sessionId": "ours-session"}
			}
			if msg.Method == "Fixture.discovery" && discovery {
				event := []byte(`{"method":"Target.targetCreated","params":{"targetInfo":{"targetId":"popup","browserContextId":"profile-context","type":"page","url":"http://127.0.0.1/lab"}}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.proxyHeaders" {
				event := []byte(`{"method":"Network.requestWillBeSentExtraInfo","sessionId":"ours-session","params":{"headers":{"Proxy-Authorization":"secret","Cookie":"page-cookie","X-Lab":"kept"},"nested":{"request":{"headers":{"pRoXy-AuThOrIzAtIoN":"nested-secret","Accept":"text/html"}}}}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.allowedEvent" {
				event := []byte(`{"method":"Runtime.consoleAPICalled","sessionId":"ours-session","params":{"type":"log","args":[]}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Fixture.excludeTarget" {
				event := []byte(`{"method":"Target.targetInfoChanged","params":{"targetInfo":{"targetId":"ours","browserContextId":"profile-context","type":"page","url":"chrome://settings"}}}`)
				if ws.Write(r.Context(), websocket.MessageText, event) != nil {
					return
				}
			}
			if msg.Method == "Browser.getVersion" {
				result = map[string]any{"product": "Chrome/154.0", "protocolVersion": "1.3", "userAgent": "Chrome/154.0", "jsVersion": "1"}
			}
			reply, _ := json.Marshal(map[string]any{"id": msg.ID, "result": result})
			if ws.Write(r.Context(), websocket.MessageText, reply) != nil {
				return
			}
		}
	}))
	t.Cleanup(upstream.Close)
	dir := privateTempDir(t)
	upstreamURL := "ws" + strings.TrimPrefix(upstream.URL, "http")
	configuration := externalFixtureOptions{}
	if len(options) > 0 {
		configuration = options[0]
	}
	if configuration.query != "" {
		upstreamURL += "?" + configuration.query
	}
	w, err := workspace.New(dir, relayBrowser{endpoint: upstreamURL, onObserve: configuration.onObserve, authenticatedProxy: configuration.authenticatedProxy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	s, err := New(w, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	server := httptest.NewServer(s.Handler())
	t.Cleanup(server.Close)
	p := domain.Principal{Kind: "agent", ID: "test-client", CredentialID: "default"}
	startCommand := domain.Command{Type: "session.quick"}
	if configuration.authenticatedProxy {
		created, e := w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Authenticated proxy","proxyLine":"http://fixture-user:fixture-secret@127.0.0.1:8888"}`)}, p)
		if e != nil {
			t.Fatal(e)
		}
		startCommand = domain.Command{Type: "session.start", ProfileID: created.Data.Profile.ID}
	}
	started, err := w.Execute(context.Background(), startCommand, p)
	if err != nil {
		t.Fatal(err)
	}
	attached, err := w.Execute(context.Background(), domain.Command{Type: "session.attach", SessionID: started.Data.Session.ID, RequestID: "ticket"}, p)
	if err != nil {
		t.Fatal(err)
	}
	return s, w, server, *attached.Data.Attachment, started.Data.Session.ID
}

func TestCDPDiscoverySingleConnectionAndPolicy(t *testing.T) {
	var logs bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(original)
	_, _, server, a, _ := externalFixture(t)
	for _, path := range []string{"/json/version", "/json/version/", "/json/list", "/json/list/", "/json/version"} {
		response, err := http.Get(server.URL + a.HTTPURL + path)
		if err != nil {
			t.Fatal(err)
		}
		var body any
		json.NewDecoder(response.Body).Decode(&body)
		response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("discovery %s: %d %+v", path, response.StatusCode, body)
		}
		encoded, _ := json.Marshal(body)
		if strings.Contains(string(encoded), "foreign") {
			t.Fatal("foreign target exposed")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	second, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if second != nil {
		second.CloseNow()
	}
	if err == nil || response == nil || response.StatusCode != 403 {
		t.Fatalf("second connection accepted: %v", err)
	}
	for id, method := range []string{"Browser.close", "Emulation.setTimezoneOverride", "Browser.setDownloadBehavior", "Target.sendMessageToTarget"} {
		data, _ := json.Marshal(map[string]any{"id": id + 1, "method": method})
		if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
		_, reply, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(reply), "Aperture policy") {
			t.Fatalf("method %s bypassed policy: %s", method, reply)
		}
	}
	if strings.Contains(logs.String(), a.Ticket) {
		t.Fatal("ticket leaked to logger")
	}
}

func TestCDPShutdownEndsUnusedReservation(t *testing.T) {
	s, w, _, _, id := externalFixture(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range state.Sessions {
		if session.ID == id && (session.Control != "attention" || session.External != nil) {
			t.Fatalf("unused reservation survived server shutdown: %+v", session)
		}
	}
}

func TestCDPExpiredTicketMovesSessionToAttention(t *testing.T) {
	s, w, server, a, id := externalFixture(t)
	expired, _ := time.Parse(time.RFC3339Nano, a.ExpiresAt)
	s.cdpNow = func() time.Time { return expired.Add(time.Second) }
	response, err := http.Get(server.URL + a.HTTPURL + "/json/version")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("expired ticket: %d", response.StatusCode)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range state.Sessions {
		if session.ID == id && (session.Control != "attention" || session.AttentionReason == nil || *session.AttentionReason != "external_control_expired") {
			t.Fatalf("expired attachment retained control: %+v", session)
		}
	}
}

func TestCDPOriginPeerAndCredentialFences(t *testing.T) {
	s, w, server, a, id := externalFixture(t)
	for _, origin := range []string{"https://untrusted.test", "null", "http://localhost.attacker.test"} {
		req, _ := http.NewRequest("GET", server.URL+a.HTTPURL+"/json/version", nil)
		req.Header.Set("Origin", origin)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 403 {
			t.Fatalf("origin %s admitted", origin)
		}
	}
	request := httptest.NewRequest("GET", server.URL+a.HTTPURL+"/json/version", nil)
	request.RemoteAddr = "192.0.2.1:5432"
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatal("remote peer admitted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if _, err = s.tokens.Revoke("default"); err != nil {
		t.Fatal(err)
	}
	if err = w.RevokeCredential(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = conn.Read(ctx); err == nil {
		t.Fatal("revoked socket stayed open")
	}
	state, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range state.Sessions {
		if session.ID == id && (session.External != nil || session.Control != "attention") {
			t.Fatal("revocation retained external control")
		}
	}
}

func TestCDPExclusionRevokesFlattenedTargetSession(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	commands := []string{`{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`, `{"id":2,"method":"Fixture.excludeTarget"}`, `{"id":3,"method":"Runtime.evaluate","sessionId":"ours-session","params":{"expression":"1"}}`}
	for i, command := range commands {
		if err := conn.Write(ctx, websocket.MessageText, []byte(command)); err != nil {
			t.Fatal(err)
		}
		var reply []byte
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var message cdpMessage
			if err := json.Unmarshal(data, &message); err != nil {
				t.Fatal(err)
			}
			if message.ID == i+1 {
				reply = data
				break
			}
			if message.Method != "Target.detachedFromTarget" {
				t.Fatalf("unexpected event: %s", data)
			}
		}
		if i == 2 && !strings.Contains(string(reply), "Aperture policy") {
			t.Fatalf("excluded target retained its session: %s", reply)
		}
	}
}

func TestCDPPolicyUsesExactProtocolKeys(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for _, payload := range []string{`{"id":1,"method":"Browser.close","Method":"Target.getTargets"}`, `{"id":2,"method":"Target.closeTarget","params":{"targetId":"foreign","TargetID":"ours"}}`, `{"id":3,"method":"Target.createTarget","params":{"url":"CHROME://settings"}}`} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(payload)); err != nil {
			t.Fatal(err)
		}
		_, reply, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(reply), "Aperture policy") {
			t.Fatalf("case alias bypassed policy: %s", reply)
		}
	}
}

func TestCDPAllowedCommandsEventsAndConnectedShutdown(t *testing.T) {
	s, w, server, a, id := externalFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for _, command := range []string{`{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`, `{"id":2,"method":"Runtime.evaluate","sessionId":"ours-session","params":{"expression":"1"}}`, `{"id":3,"method":"Target.setAutoAttach","params":{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}}`, `{"id":4,"method":"Target.setDiscoverTargets","params":{"discover":true}}`} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(command)); err != nil {
			t.Fatal(err)
		}
		_, reply, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(reply), "error") {
			t.Fatalf("permitted command rejected: %s", reply)
		}
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":5,"method":"Fixture.allowedEvent"}`)); err != nil {
		t.Fatal(err)
	}
	_, event, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(event), "Runtime.consoleAPICalled") {
		t.Fatalf("allowed event lost: %s %v", event, err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("shutdown retained the hijacked socket")
	}
	state, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range state.Sessions {
		if session.ID == id && (session.Control != "attention" || session.External != nil) {
			t.Fatal("shutdown retained external control")
		}
	}
}

func TestCDPShutdownRefusesNewAttachmentReservation(t *testing.T) {
	s, _, server, _, id := externalFixture(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	secret, ok := s.tokens.DefaultSecret()
	if !ok {
		t.Fatal("test credential missing")
	}
	body, _ := json.Marshal(domain.Command{Type: "session.attach", SessionID: id, RequestID: "after-shutdown"})
	req, _ := http.NewRequest("POST", server.URL+"/api/command", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+secret)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 503 {
		t.Fatalf("shutdown admitted attach: %d", response.StatusCode)
	}
}

func TestCDPExclusionFencesInflightAttachmentResponse(t *testing.T) {
	_, _, server, a, _ := externalFixture(t, externalFixtureOptions{query: "excludeBeforeReply=true"})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)); err != nil {
		t.Fatal(err)
	}
	_, reply, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reply), "Aperture policy") {
		t.Fatalf("excluded attachment response restored control: %s", reply)
	}
}

func TestCDPCancelledDetachStillCompletesPostCloseInspection(t *testing.T) {
	inspected := make(chan struct{}, 1)
	_, w, _, a, id := externalFixture(t, externalFixtureOptions{onObserve: func() {
		select {
		case inspected <- struct{}{}:
		default:
		}
	}})
	// Simulate the relay transport boundary retaining its sockets while a caller cancels.
	access, err := w.ExternalTicket(context.Background(), a.Ticket, true, time.Now(), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := w.Execute(ctx, domain.Command{Type: "session.detach", SessionID: id}, domain.Principal{Kind: "human", ID: "person"})
		result <- err
	}()
	select {
	case <-access.Context.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("detach did not revoke the relay")
	}
	cancel()
	if err := <-result; err == nil {
		t.Fatal("cancelled detach unexpectedly returned a state reply")
	}
	select {
	case <-inspected:
		t.Fatal("inspection preceded socket closure")
	default:
	}
	close(access.Closed)
	select {
	case <-inspected:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled detach lost post-close inspection")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, err = w.Execute(context.Background(), domain.Command{Type: "session.resume", SessionID: id}, domain.Principal{Kind: "human", ID: "person"})
		if err == nil {
			return
		}
		if problem, ok := err.(*workspace.Error); !ok || problem.Code != "control_busy" {
			t.Fatalf("cleanup failed: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cancelled detach never finished inspection")
}

// A client that sees attention after a disconnect can attach again: attach waits
// for the ended attachment's bounded inspection instead of refusing it.
func TestCDPAttachAfterDisconnectWaitsForInspection(t *testing.T) {
	release := make(chan struct{})
	var released atomic.Bool
	_, w, _, a, id := externalFixture(t, externalFixtureOptions{onObserve: func() { <-release }})
	access, err := w.ExternalTicket(context.Background(), a.Ticket, true, time.Now(), func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	close(access.Closed)
	go func() { _ = w.EndExternal(context.Background(), id, access.Generation, "external_control_ended") }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		state, err := w.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if state.Sessions[0].Control == "attention" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not reach attention")
		}
	}
	time.AfterFunc(200*time.Millisecond, func() { released.Store(true); close(release) })
	attached, err := w.Execute(context.Background(), domain.Command{Type: "session.attach", SessionID: id, RequestID: "after-disconnect"}, domain.Principal{Kind: "agent", ID: "test-client", CredentialID: "default"})
	if err != nil || attached.Data.Attachment == nil {
		t.Fatalf("attach after disconnect: %+v %v", attached.Data, err)
	}
	if !released.Load() {
		t.Fatal("attach admitted before the ended attachment's inspection finished")
	}
}

func TestCDPAuthenticatedProxyRefusesExternalInterception(t *testing.T) {
	_, _, server, a, _ := externalFixture(t, externalFixtureOptions{authenticatedProxy: true})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"id":1,"method":"Fetch.enable"}`)); err != nil {
		t.Fatal(err)
	}
	_, reply, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(reply), "unsupported") {
		t.Fatalf("external interception bypassed proxy policy: %s %v", reply, err)
	}
}

func relayConnect(t *testing.T, server *httptest.Server, a domain.ExternalAttachment) (*websocket.Conn, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+a.WSURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn, ctx
}
func relayCommand(t *testing.T, conn *websocket.Conn, ctx context.Context, command string) []byte {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageText, []byte(command)); err != nil {
		t.Fatal(err)
	}
	_, reply, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}
func TestCDPDefaultContextPageCreation(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.createTarget","params":{"url":"about:blank"}}`)
	if !strings.Contains(string(reply), `"targetId":"created"`) {
		t.Fatalf("default page creation refused: %s", reply)
	}
}

func TestCDPTabTargetsCanAttach(t *testing.T) {
	_, _, server, a, _ := externalFixture(t, externalFixtureOptions{query: "targetType=tab"})
	conn, ctx := relayConnect(t, server, a)
	reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)
	if !strings.Contains(string(reply), `"sessionId":"ours-session"`) {
		t.Fatalf("tab excluded: %s", reply)
	}
}

// Playwright's CDP sessions run through Target.attachToBrowserTarget, and
// Puppeteer's browser.target() needs the browser target from discovery.
func TestCDPBrowserTargetSessionsUseTheRootFilter(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	discovery := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.setDiscoverTargets","params":{"discover":true,"filter":[{}]}}`)
	if !strings.Contains(string(discovery), `"method":"Target.targetCreated"`) || !strings.Contains(string(discovery), `"type":"browser"`) || !strings.Contains(string(discovery), `"attached":true`) {
		t.Fatalf("browser target not reported before the acknowledgement: %s", discovery)
	}
	if _, ack, err := conn.Read(ctx); err != nil || !strings.Contains(string(ack), `"id":1`) {
		t.Fatalf("discovery acknowledgement missing: %s %v", ack, err)
	}
	if reply := relayCommand(t, conn, ctx, `{"id":3,"method":"Target.setDiscoverTargets","params":{"discover":true}}`); strings.Contains(string(reply), "browser-target") {
		t.Fatalf("default filter reported the browser target: %s", reply)
	}
	if reply := relayCommand(t, conn, ctx, `{"id":4,"method":"Target.attachToTarget","params":{"targetId":"browser-target","flatten":true}}`); !strings.Contains(string(reply), `"sessionId":"ours-session"`) {
		t.Fatalf("browser target attachment refused: %s", reply)
	}
	if reply := relayCommand(t, conn, ctx, `{"id":5,"method":"Target.closeTarget","params":{"targetId":"browser-target"}}`); !strings.Contains(string(reply), "Aperture policy") {
		t.Fatalf("browser target closed: %s", reply)
	}
	if reply := relayCommand(t, conn, ctx, `{"id":6,"method":"Target.attachToBrowserTarget"}`); !strings.Contains(string(reply), `"sessionId":"browser-session"`) {
		t.Fatalf("browser session refused: %s", reply)
	}
	if reply := relayCommand(t, conn, ctx, `{"id":7,"sessionId":"browser-session","method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`); !strings.Contains(string(reply), `"sessionId":"ours-session"`) {
		t.Fatalf("page attachment through the browser session refused: %s", reply)
	}
	for _, command := range []string{
		`{"id":8,"sessionId":"browser-session","method":"Browser.setDownloadBehavior","params":{"behavior":"allow"}}`,
		`{"id":9,"sessionId":"browser-session","method":"Target.attachToTarget","params":{"targetId":"foreign","flatten":true}}`,
	} {
		if reply := relayCommand(t, conn, ctx, command); !strings.Contains(string(reply), "Aperture policy") {
			t.Fatalf("browser session escaped the filter: %s", reply)
		}
	}
}

func TestCDPProtectedOverrideAliases(t *testing.T) {
	for _, method := range []string{"Page.setDeviceMetricsOverride", "Page.clearDeviceMetricsOverride", "Emulation.setVisibleSize", "Emulation.addScreen", "Emulation.updateScreen", "Emulation.setPrimaryScreen", "Browser.setContentsSize", "Emulation.setNavigatorOverrides"} {
		t.Run(method, func(t *testing.T) {
			_, _, server, a, _ := externalFixture(t)
			conn, ctx := relayConnect(t, server, a)
			data, _ := json.Marshal(map[string]any{"id": 1, "method": method})
			reply := relayCommand(t, conn, ctx, string(data))
			if !strings.Contains(string(reply), "Aperture policy") {
				t.Fatalf("protected alias passed: %s", reply)
			}
		})
	}
	for _, header := range []string{"User-Agent", "uSeR-aGeNt", "Accept-Language", "accept-language"} {
		t.Run(header, func(t *testing.T) {
			_, _, server, a, _ := externalFixture(t)
			conn, ctx := relayConnect(t, server, a)
			data, _ := json.Marshal(map[string]any{"id": 1, "method": "Network.setExtraHTTPHeaders", "params": map[string]any{"headers": map[string]string{header: "override"}}})
			reply := relayCommand(t, conn, ctx, string(data))
			if !strings.Contains(string(reply), "Aperture policy") {
				t.Fatalf("identity header passed: %s", reply)
			}
			reply = relayCommand(t, conn, ctx, `{"id":2,"method":"Network.setExtraHTTPHeaders","params":{"headers":{"X-Lab":"allowed"}}}`)
			if strings.Contains(string(reply), "error") {
				t.Fatalf("ordinary header refused: %s", reply)
			}
		})
	}
}

func TestCDPAutoAttachRequiresFlatten(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	for _, params := range []string{`{"autoAttach":true,"flatten":false,"waitForDebuggerOnStart":true}`, `{"autoAttach":true}`} {
		reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.setAutoAttach","params":`+params+`}`)
		if !strings.Contains(string(reply), "flatten: true") {
			t.Fatalf("unflattened auto attach passed: %s", reply)
		}
	}
}

func TestCDPDiscoveryDescribesDefaultContext(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	response, err := http.Get(server.URL + a.HTTPURL + "/json/list")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var pages []map[string]any
	if err = json.NewDecoder(response.Body).Decode(&pages); err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 {
		t.Fatalf("pages: %+v", pages)
	}
	if _, exists := pages[0]["webSocketDebuggerUrl"]; exists {
		t.Errorf("page discovery advertised a browser socket: %+v", pages[0])
	}
	conn, ctx := relayConnect(t, server, a)
	reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.getBrowserContexts"}`)
	if !strings.Contains(string(reply), `"browserContextIds":[]`) {
		t.Fatalf("phantom context exposed: %s", reply)
	}
}

func TestCDPInvalidHandshakeDoesNotConsumeTicket(t *testing.T) {
	for _, malformed := range []string{"connection", "version", "key", "key-length"} {
		t.Run(malformed, func(t *testing.T) {
			_, w, server, a, id := externalFixture(t)
			req, _ := http.NewRequest("GET", server.URL+a.WSURL, nil)
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			switch malformed {
			case "connection":
				req.Header.Del("Connection")
			case "version":
				req.Header.Set("Sec-WebSocket-Version", "12")
			case "key":
				req.Header.Set("Sec-WebSocket-Key", "not-base64")
			case "key-length":
				req.Header.Set("Sec-WebSocket-Key", "eA==")
			}
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 400 && response.StatusCode != 426 {
				t.Fatalf("malformed handshake admitted: %d", response.StatusCode)
			}
			state, err := w.State(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, session := range state.Sessions {
				if session.ID == id && (session.Control != "external" || session.External == nil || session.External.Connected) {
					t.Fatalf("malformed handshake consumed ticket: %+v", session)
				}
			}
			conn, ctx := relayConnect(t, server, a)
			reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Browser.getVersion"}`)
			if strings.Contains(string(reply), "error") {
				t.Fatalf("valid retry failed: %s", reply)
			}
		})
	}
}

func TestCDPLargeFramesKeepAttachmentOpen(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, _ := relayConnect(t, server, a)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn.SetReadLimit(256 << 20)
	reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Fixture.largeReply"}`)
	if len(reply) < 17<<20 {
		t.Fatalf("large upstream reply lost: %d bytes", len(reply))
	}
	request := `{"id":2,"method":"Fixture.echo","params":{"data":"` + strings.Repeat("x", 17<<20) + `"}}`
	reply = relayCommand(t, conn, ctx, request)
	if len(reply) < 17<<20 {
		t.Fatalf("large client command lost: %d bytes", len(reply))
	}
	reply = relayCommand(t, conn, ctx, `{"id":3,"method":"Browser.getVersion"}`)
	if strings.Contains(string(reply), "error") {
		t.Fatalf("attachment failed after large frames: %s", reply)
	}
}

func TestCDPEventsStripProxyAuthorization(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	relayCommand(t, conn, ctx, `{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)
	event := relayCommand(t, conn, ctx, `{"id":2,"method":"Fixture.proxyHeaders"}`)
	if strings.Contains(strings.ToLower(string(event)), "proxy-authorization") || strings.Contains(string(event), "secret") {
		t.Fatalf("proxy credential forwarded: %s", event)
	}
	if !strings.Contains(string(event), `"Cookie":"page-cookie"`) || !strings.Contains(string(event), `"Accept":"text/html"`) {
		t.Fatalf("unrelated headers removed: %s", event)
	}
}

func TestCDPBrowserUINavigationIsRefused(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	relayCommand(t, conn, ctx, `{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)
	id := 2
	for _, method := range []string{"Target.createTarget", "Page.navigate"} {
		for _, address := range []string{" chrome://settings", "\x00\x1fCHRO\tME://flags\n ", "devtools://devtools", "chrome-extension://fixture/page", "chrome-untrusted://new-tab-page"} {
			data, _ := json.Marshal(map[string]any{"id": id, "method": method, "sessionId": "ours-session", "params": map[string]string{"url": address}})
			id++
			reply := relayCommand(t, conn, ctx, string(data))
			if !strings.Contains(string(reply), "Aperture policy") {
				t.Errorf("%s reached %q: %s", method, address, reply)
			}
		}
	}
	reply := relayCommand(t, conn, ctx, `{"id":50,"method":"Page.navigateToHistoryEntry","sessionId":"ours-session","params":{"entryId":7}}`)
	if !strings.Contains(string(reply), "Aperture policy") {
		t.Errorf("browser UI history navigation passed: %s", reply)
	}
	reply = relayCommand(t, conn, ctx, `{"id":51,"method":"Page.navigateToHistoryEntry","sessionId":"ours-session","params":{"entryId":8}}`)
	if strings.Contains(string(reply), "error") {
		t.Errorf("website history refused: %s", reply)
	}
}
func TestCDPPrivateDiscoveryIsNotForwarded(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	reply := relayCommand(t, conn, ctx, `{"id":1,"method":"Fixture.discovery"}`)
	if strings.Contains(string(reply), "targetCreated") {
		t.Fatalf("private discovery leaked: %s", reply)
	}
	reply = relayCommand(t, conn, ctx, `{"id":2,"method":"Target.attachToTarget","params":{"targetId":"popup","flatten":true}}`)
	if strings.Contains(string(reply), "error") {
		t.Fatalf("private discovery failed to learn target: %s", reply)
	}
	relayCommand(t, conn, ctx, `{"id":3,"method":"Target.setDiscoverTargets","params":{"discover":true}}`)
	event := relayCommand(t, conn, ctx, `{"id":4,"method":"Fixture.discovery"}`)
	if !strings.Contains(string(event), "targetCreated") {
		t.Fatalf("requested discovery lost: %s", event)
	}
}

func TestCDPChildExclusionNotifiesAndDetachesOnParent(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	relayCommand(t, conn, ctx, `{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)
	event := relayCommand(t, conn, ctx, `{"id":2,"method":"Fixture.child"}`)
	if !strings.Contains(string(event), "attachedToTarget") {
		t.Fatalf("child attachment lost: %s", event)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	event = relayCommand(t, conn, ctx, `{"id":3,"method":"Fixture.excludeChild"}`)
	if !strings.Contains(string(event), `"method":"Target.detachedFromTarget"`) || !strings.Contains(string(event), `"sessionId":"child-session"`) || !strings.Contains(string(event), `"sessionId":"ours-session"`) {
		t.Fatalf("child exclusion hid detach: %s", event)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	reply := relayCommand(t, conn, ctx, `{"id":4,"method":"Fixture.detachState"}`)
	if !strings.Contains(string(reply), `"parent":"ours-session"`) {
		t.Fatalf("child detached on wrong session: %s", reply)
	}
	reply = relayCommand(t, conn, ctx, `{"id":5,"method":"Runtime.evaluate","sessionId":"child-session","params":{"expression":"1"}}`)
	if !strings.Contains(string(reply), "Aperture policy") {
		t.Fatalf("excluded child retained control: %s", reply)
	}
}
func TestCDPDestroyedTargetNotifiesDetach(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)
	conn, ctx := relayConnect(t, server, a)
	relayCommand(t, conn, ctx, `{"id":1,"method":"Target.attachToTarget","params":{"targetId":"ours","flatten":true}}`)
	event := relayCommand(t, conn, ctx, `{"id":2,"method":"Fixture.destroyTarget"}`)
	if !strings.Contains(string(event), "Target.detachedFromTarget") {
		t.Fatalf("destroy hid detach: %s", event)
	}
}

func TestCDPRequestedDiscoveryForwardsInitialEvents(t *testing.T) {
	_, _, server, a, _ := externalFixture(t, externalFixtureOptions{query: "discoverBeforeReply=true"})
	conn, ctx := relayConnect(t, server, a)
	event := relayCommand(t, conn, ctx, `{"id":1,"method":"Target.setDiscoverTargets","params":{"discover":true}}`)
	if !strings.Contains(string(event), "Target.targetCreated") {
		t.Fatalf("initial requested discovery event lost: %s", event)
	}
}

func TestCDPTabDiscoveryFollowsClientFilter(t *testing.T) {
	_, _, server, a, _ := externalFixture(t)

	// Puppeteer-style filter:[{}] receives tab lifecycle events including targetDestroyed.
	connFiltered, ctxFiltered := relayConnect(t, server, a)
	_ = relayCommand(t, connFiltered, ctxFiltered, `{"id":1,"method":"Target.setDiscoverTargets","params":{"discover":true,"filter":[{}]}}`)
	if _, ack, err := connFiltered.Read(ctxFiltered); err != nil || !strings.Contains(string(ack), `"id":1`) {
		t.Fatalf("discovery ack missing: %s %v", ack, err)
	}
	created := relayCommand(t, connFiltered, ctxFiltered, `{"id":2,"method":"Fixture.tabLifecycle"}`)
	if !strings.Contains(string(created), `"method":"Target.targetCreated"`) || !strings.Contains(string(created), `"targetId":"tab-1"`) {
		t.Fatalf("expected tab targetCreated for filter:[{}], got %s", created)
	}
	_, destroyed, err := connFiltered.Read(ctxFiltered)
	if err != nil || !strings.Contains(string(destroyed), `"method":"Target.targetDestroyed"`) || !strings.Contains(string(destroyed), `"targetId":"tab-1"`) {
		t.Fatalf("expected tab targetDestroyed for filter:[{}], got %s %v", destroyed, err)
	}
	if _, ack, err := connFiltered.Read(ctxFiltered); err != nil || !strings.Contains(string(ack), `"id":2`) {
		t.Fatalf("fixture ack missing: %s %v", ack, err)
	}
	_ = connFiltered.CloseNow()

	// Default filter (no filter array) keeps tab events hidden while forwarding command replies.
	_, _, server2, a2, _ := externalFixture(t)
	connDefault, ctxDefault := relayConnect(t, server2, a2)
	_ = relayCommand(t, connDefault, ctxDefault, `{"id":1,"method":"Target.setDiscoverTargets","params":{"discover":true}}`)
	reply := relayCommand(t, connDefault, ctxDefault, `{"id":2,"method":"Fixture.tabLifecycle"}`)
	if !strings.Contains(string(reply), `"id":2`) || strings.Contains(string(reply), "tab-1") {
		t.Fatalf("expected default discovery filter to hide tab events, got %s", reply)
	}
}

func TestCDPRespectsManagedPageLoading(t *testing.T) {
	for _, method := range []string{"Fetch.enable", "Network.setRequestInterception", "Network.setBlockedURLs"} {
		b, _ := json.Marshal(map[string]any{"id": 1, "method": method})
		controlled := newCDPPolicy(workspace.ExternalCDPAccess{ManagedLoading: true})
		if _, reason := controlled.command(b); !strings.Contains(reason, "page loading") {
			t.Fatalf("competing command accepted: %s", method)
		}
		ordinary := newCDPPolicy(workspace.ExternalCDPAccess{})
		if _, reason := ordinary.command(b); reason != "" {
			t.Fatalf("ordinary client rejected: %s", method)
		}
	}
}
