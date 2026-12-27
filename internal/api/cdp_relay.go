package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/coder/websocket"
)

type syncedWS struct {
	*websocket.Conn
	writeMu sync.Mutex
}

func (w *syncedWS) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.Conn.Write(ctx, kind, data)
}

type cdpConnection struct {
	client, upstream *syncedWS
	cancel           context.CancelFunc
	ended            chan struct{}
}

func (s *Server) externalCredentialLive(id string) bool {
	if strings.HasPrefix(id, "human:") {
		return true
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	for _, r := range s.tokens.registry.Tokens {
		if r.ID == id {
			return r.RevokedAt == "" && r.Scope == "admin"
		}
	}
	return false
}

func (s *Server) watchExternalCredential(ctx context.Context, id string) (context.Context, func(), bool) {
	if strings.HasPrefix(id, "human:") {
		return ctx, func() {}, true
	}
	m := s.tokens
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.registry.Tokens {
		if r.ID != id || r.RevokedAt != "" || r.Scope != "admin" {
			continue
		}
		ctx, cancel := context.WithCancel(ctx)
		m.serial++
		serial := m.serial
		if m.active[id] == nil {
			m.active[id] = map[uint64]context.CancelFunc{}
		}
		m.active[id][serial] = cancel
		return ctx, func() { cancel(); m.mu.Lock(); delete(m.active[id], serial); m.mu.Unlock() }, true
	}
	return ctx, func() {}, false
}

func localPeer(raw string) bool {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func localOrigin(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/") && allowedHost(u.Host, false)
}

func (s *Server) cdpRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localPeer(r.RemoteAddr) || !localOrigin(r.Header.Get("Origin")) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		writeError(w, 403, "origin_forbidden", "External control requires a loopback peer and origin.", "")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/cdp/"), "/")
	if len(parts) == 4 && parts[1] == "json" && parts[3] == "" {
		parts = parts[:3]
	}
	if len(parts) != 3 || len(parts[0]) != 43 || r.Method != "GET" || r.URL.RawQuery != "" {
		writeError(w, 404, "not_found", "No such external control route.", "")
		return
	}
	ticket := parts[0]
	route := strings.Join(parts[1:], "/")
	if route != "json/version" && route != "json/list" && route != "devtools/browser" {
		writeError(w, 404, "not_found", "No such external control route.", "")
		return
	}
	if route == "devtools/browser" && !validCDPHandshake(r) {
		writeError(w, 400, "websocket_required", "Connect using a WebSocket client.", "")
		return
	}
	access, err := s.workspace.ExternalTicket(r.Context(), ticket, false, s.cdpTime(), s.externalCredentialLive)
	if errors.Is(err, domain.ErrNotImplemented) {
		writeError(w, 503, "unavailable", "External control is unavailable.", "")
		return
	}
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	dialCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	rawUpstream, _, err := websocket.Dial(dialCtx, access.Endpoint, nil)
	cancel()
	if err != nil {
		writeError(w, 502, "cdp_unavailable", "The browser debugging connection is unavailable.", "")
		return
	}
	upstream := &syncedWS{Conn: rawUpstream}
	defer upstream.CloseNow()
	upstream.SetReadLimit(256 << 20)
	policy := newCDPPolicy(access)
	preflight, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	targets, err := cdpRequest(preflight, upstream, -1, "Target.getTargets")
	if err == nil {
		policy.learnTargets(targets)
	}
	if err == nil && route == "devtools/browser" {
		if info, e := cdpRequest(preflight, upstream, -6, "Target.getTargetInfo"); e == nil {
			policy.learnBrowser(info)
		}
	}
	if route != "devtools/browser" {
		defer cancel()
		if err != nil {
			writeError(w, 502, "cdp_unavailable", "Browser discovery failed.", "")
			return
		}
		base := "http://" + r.Host + "/cdp/" + ticket
		wsURL := "ws://" + r.Host + "/cdp/" + ticket + "/devtools/browser"
		if r.TLS != nil {
			base = "https://" + r.Host + "/cdp/" + ticket
			wsURL = "wss://" + r.Host + "/cdp/" + ticket + "/devtools/browser"
		}
		if route == "json/list" {
			list := []any{}
			for _, target := range policy.targetList() {
				list = append(list, map[string]any{"id": target.TargetID, "type": target.Type, "title": target.Title, "url": target.URL})
			}
			writeJSON(w, 200, list)
			return
		}
		version, e := cdpRequest(preflight, upstream, -2, "Browser.getVersion")
		if e != nil {
			writeError(w, 502, "cdp_unavailable", "Browser version discovery failed.", "")
			return
		}
		var info struct{ Product, ProtocolVersion, UserAgent, JSVersion string }
		_ = json.Unmarshal(version, &info)
		writeJSON(w, 200, map[string]any{"Browser": info.Product, "Protocol-Version": info.ProtocolVersion, "User-Agent": info.UserAgent, "V8-Version": info.JSVersion, "webSocketDebuggerUrl": wsURL, "url": base})
		return
	}
	cancel()
	if err != nil {
		writeError(w, 502, "cdp_unavailable", "Browser discovery failed.", "")
		return
	}
	access, err = s.workspace.ExternalTicket(r.Context(), ticket, true, s.cdpTime(), s.externalCredentialLive)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	defer s.workspace.EndExternal(context.Background(), access.SessionID, access.Generation, "external_control_ended")
	defer func() { upstream.CloseNow(); close(access.Closed) }()
	ctx, done, live := s.watchExternalCredential(access.Context, access.CredentialID)
	defer done()
	if !live {
		writeError(w, 403, "invalid_ticket", "The attachment credential was revoked.", "")
		return
	}
	rawClient, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	client := &syncedWS{Conn: rawClient}
	defer client.CloseNow()
	client.SetReadLimit(256 << 20)
	ctx, cancel = context.WithCancel(ctx)
	connection := &cdpConnection{client: client, upstream: upstream, cancel: cancel, ended: make(chan struct{})}
	defer close(connection.ended)
	s.cdpMu.Lock()
	if s.cdpClosing {
		s.cdpMu.Unlock()
		cancel()
		return
	}
	if s.cdpConnections == nil {
		s.cdpConnections = map[*cdpConnection]bool{}
	}
	s.cdpConnections[connection] = true
	s.cdpMu.Unlock()
	defer func() { s.cdpMu.Lock(); delete(s.cdpConnections, connection); s.cdpMu.Unlock() }()
	stop := context.AfterFunc(ctx, func() { client.CloseNow(); upstream.CloseNow() })
	defer stop()
	defer cancel()
	discovery := []byte(`{"id":-5,"method":"Target.setDiscoverTargets","params":{"discover":true,"filter":[{"type":"browser","exclude":true},{}]}}`)
	if upstream.Write(ctx, websocket.MessageText, discovery) != nil {
		return
	}
	downstreamDone := make(chan struct{})
	go func() {
		defer close(downstreamDone)
		defer cancel()
		for {
			kind, data, e := upstream.Read(ctx)
			if e != nil {
				return
			}
			for _, filtered := range policy.reply(data, upstream, ctx) {
				if client.Write(ctx, kind, filtered) != nil {
					return
				}
			}
		}
	}()
	for {
		kind, data, e := client.Read(ctx)
		if e != nil {
			break
		}
		forwarded, reason := policy.command(data)
		if reason != "" {
			var msg cdpMessage
			_ = json.Unmarshal(data, &msg)
			reply, _ := json.Marshal(map[string]any{"id": msg.ID, "sessionId": msg.SessionID, "error": map[string]any{"code": -32000, "message": "Aperture policy: " + reason}})
			if client.Write(ctx, websocket.MessageText, reply) != nil {
				break
			}
			continue
		}
		if upstream.Write(ctx, kind, forwarded) != nil {
			break
		}
	}
	cancel()
	client.CloseNow()
	upstream.CloseNow()
	<-downstreamDone
}

func validCDPHandshake(r *http.Request) bool {
	contains := func(name, token string) bool {
		for _, value := range r.Header.Values(name) {
			for _, part := range strings.Split(value, ",") {
				if strings.EqualFold(strings.TrimSpace(part), token) {
					return true
				}
			}
		}
		return false
	}
	keys := r.Header.Values("Sec-WebSocket-Key")
	if r.ProtoMajor != 1 || r.ProtoMinor < 1 || !contains("Connection", "Upgrade") || !contains("Upgrade", "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || len(keys) != 1 {
		return false
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(keys[0]))
	return err == nil && len(key) == 16
}

func cdpRequest(ctx context.Context, ws *syncedWS, id int, method string) (json.RawMessage, error) {
	data, _ := json.Marshal(map[string]any{"id": id, "method": method})
	if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
		return nil, err
	}
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return nil, err
		}
		var msg cdpMessage
		if json.Unmarshal(data, &msg) != nil {
			return nil, errors.New("invalid CDP reply")
		}
		if msg.ID == id {
			if msg.Error != nil {
				return nil, errors.New("CDP discovery rejected")
			}
			return msg.Result, nil
		}
	}
}

func (s *Server) closeCDPConnections() {
	s.cdpMu.Lock()
	s.cdpClosing = true
	connections := make([]*cdpConnection, 0, len(s.cdpConnections))
	for c := range s.cdpConnections {
		connections = append(connections, c)
	}
	s.cdpMu.Unlock()
	s.cdpCommands.Wait()
	for _, c := range connections {
		c.cancel()
		c.client.CloseNow()
		c.upstream.CloseNow()
	}
	for _, c := range connections {
		<-c.ended
	}
	_ = s.workspace.EndExternalAttachments(context.Background())
}

type cdpMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
}

// CDP keys are case-sensitive. Go's struct decoder accepts case aliases,
// which would otherwise let policy inspect a different command than Chrome.
// The relay calls these custom decoders directly. Their map decode already
// validates the entire frame, including any nested evaluation result.
func (m *cdpMessage) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*m = cdpMessage{Params: fields["params"], Result: fields["result"], Error: fields["error"]}
	for key, destination := range map[string]any{"id": &m.ID, "method": &m.Method, "sessionId": &m.SessionID} {
		if raw, ok := fields[key]; ok {
			if err := json.Unmarshal(raw, destination); err != nil {
				return err
			}
		}
	}
	return nil
}

type cdpParameters struct {
	TargetID, SessionID, BrowserContextID, URL string
	Flatten, Discover                          bool
	EntryID                                    int
	Headers                                    map[string]string
	Filter                                     json.RawMessage
}

func (p *cdpParameters) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*p = cdpParameters{}
	for key, destination := range map[string]any{"targetId": &p.TargetID, "sessionId": &p.SessionID, "browserContextId": &p.BrowserContextID, "url": &p.URL, "flatten": &p.Flatten, "headers": &p.Headers, "discover": &p.Discover, "entryId": &p.EntryID, "filter": &p.Filter} {
		if raw, ok := fields[key]; ok {
			if err := json.Unmarshal(raw, destination); err != nil {
				return err
			}
		}
	}
	return nil
}

type cdpTarget struct {
	TargetID         string `json:"targetId"`
	BrowserContextID string `json:"browserContextId,omitempty"`
	Type             string `json:"type"`
	URL              string `json:"url"`
	Title            string `json:"title"`
}
type cdpPending struct {
	method, target, session, url, parent string
	historyCommand                       json.RawMessage
	entryID                              int
	discoverBrowser                      bool
}
type cdpSession struct{ target, parent string }

type cdpPolicy struct {
	mu                 sync.Mutex
	contextID          string
	authenticatedProxy bool
	managedLoading     bool
	discover           bool
	discoverFilter     json.RawMessage
	browserID          string
	browserInfo        json.RawMessage
	targets            map[string]cdpTarget
	excluded           map[string]bool
	sessions           map[string]cdpSession
	pending            map[int]cdpPending
}

func newCDPPolicy(access workspace.ExternalCDPAccess) *cdpPolicy {
	return &cdpPolicy{contextID: access.BrowserContextID, authenticatedProxy: access.AuthenticatedProxy, managedLoading: access.ManagedLoading, targets: map[string]cdpTarget{}, excluded: map[string]bool{}, sessions: map[string]cdpSession{}, pending: map[int]cdpPending{}}
}
func (p *cdpPolicy) includes(t cdpTarget) bool {
	if t.Type == "browser" {
		return t.BrowserContextID == ""
	}
	if t.BrowserContextID != p.contextID {
		return false
	}
	switch t.Type {
	case "page", "tab", "iframe", "worker", "shared_worker", "service_worker":
	default:
		return false
	}
	if browserUIURL(t.URL) {
		return false
	}
	return true
}
func browserUIURL(raw string) bool {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= 0x20 })
	raw = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(raw)
	address, err := url.Parse(raw)
	if err != nil {
		return true
	}
	switch strings.ToLower(address.Scheme) {
	case "", "about", "http", "https", "data", "blob", "ws", "wss":
		return false
	default:
		return true
	}
}
func (p *cdpPolicy) learnTargets(raw json.RawMessage) {
	var result struct {
		Targets []cdpTarget `json:"targetInfos"`
	}
	_ = json.Unmarshal(raw, &result)
	for _, t := range result.Targets {
		if p.includes(t) {
			p.targets[t.TargetID] = t
		}
	}
}

// learnBrowser records the browser target. A session attached to it is the same
// browser-level endpoint as this relay connection, so its commands pass the same
// filter. Puppeteer's browser.target() and Playwright's CDP sessions need one.
func (p *cdpPolicy) learnBrowser(raw json.RawMessage) {
	var result struct {
		TargetInfo json.RawMessage `json:"targetInfo"`
	}
	var t cdpTarget
	if json.Unmarshal(raw, &result) == nil && json.Unmarshal(result.TargetInfo, &t) == nil && t.Type == "browser" && t.TargetID != "" && t.BrowserContextID == "" {
		p.browserID, p.browserInfo = t.TargetID, result.TargetInfo
		p.targets[t.TargetID] = t
	}
}

// targetFilterIncludes applies Chrome's TargetFilter: the first entry whose type
// matches decides, no match excludes, and an absent filter excludes browser and tab.
func targetFilterIncludes(raw json.RawMessage, kind string) bool {
	type entry struct {
		Type    string `json:"type"`
		Exclude bool   `json:"exclude"`
	}
	entries := []entry{{Type: "browser", Exclude: true}, {Type: "tab", Exclude: true}, {}}
	if len(raw) > 0 && string(raw) != "null" {
		entries = nil
		if json.Unmarshal(raw, &entries) != nil {
			return false
		}
	}
	for _, e := range entries {
		if e.Type == "" || e.Type == kind {
			return !e.Exclude
		}
	}
	return false
}

func (p *cdpPolicy) targetList() []cdpTarget {
	list := []cdpTarget{}
	for _, t := range p.targets {
		list = append(list, t)
	}
	return list
}

func (p *cdpPolicy) command(data []byte) ([]byte, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var m cdpMessage
	if m.UnmarshalJSON(data) != nil || m.ID <= 0 || m.Method == "" {
		return nil, "send a valid CDP command with a positive ID"
	}
	if _, duplicate := p.pending[m.ID]; duplicate {
		return nil, "command ID is already in flight"
	}
	if len(p.pending) >= 4096 {
		return nil, "too many commands are in flight"
	}
	if m.SessionID != "" {
		if _, ok := p.sessions[m.SessionID]; !ok {
			return nil, "session is outside this profile's browser context"
		}
	}
	var params cdpParameters
	if len(m.Params) > 0 && params.UnmarshalJSON(m.Params) != nil {
		return nil, "invalid command parameters"
	}

	switch m.Method {
	case "Browser.close", "Browser.crash", "Browser.crashGpuProcess", "Page.crash", "Browser.setDownloadBehavior", "Page.setDownloadBehavior", "Target.exposeDevToolsProtocol", "Target.setRemoteLocations", "Target.createBrowserContext", "Target.disposeBrowserContext", "Target.sendMessageToTarget", "Emulation.setUserAgentOverride", "Network.setUserAgentOverride", "Emulation.setLocaleOverride", "Emulation.setTimezoneOverride", "Emulation.setDeviceMetricsOverride", "Emulation.clearDeviceMetricsOverride", "Browser.setWindowBounds", "Page.setDeviceMetricsOverride", "Page.clearDeviceMetricsOverride", "Emulation.setVisibleSize", "Emulation.addScreen", "Emulation.updateScreen", "Emulation.setPrimaryScreen", "Browser.setContentsSize", "Emulation.setNavigatorOverrides":
		return nil, "this command changes Aperture-owned browser configuration"
	case "Network.setExtraHTTPHeaders":
		for header := range params.Headers {
			if strings.EqualFold(header, "User-Agent") || strings.EqualFold(header, "Accept-Language") {
				return nil, "this header changes Aperture-owned identity"
			}
		}
	case "Network.setRequestInterception", "Network.setBlockedURLs":
		if p.managedLoading {
			return nil, "page loading is managed by this profile"
		}
	case "Fetch.enable":
		if p.managedLoading {
			return nil, "page loading is managed by this profile"
		}
		if p.authenticatedProxy {
			return nil, "request interception on an authenticated proxy is unsupported"
		}
	case "Target.attachToTarget", "Target.setAutoAttach":
		if !params.Flatten {
			return nil, "target attachment requires flatten: true"
		}
	}
	if params.TargetID != "" {
		// The browser target is only attachable and describable; closing or
		// activating it is not a profile-context operation.
		t, ok := p.targets[params.TargetID]
		if !ok || t.Type == "browser" && m.Method != "Target.attachToTarget" && m.Method != "Target.getTargetInfo" {
			return nil, "target is outside this profile's browser context"
		}
	}
	if params.SessionID != "" {
		if _, ok := p.sessions[params.SessionID]; !ok {
			return nil, "target session is outside this profile's browser context"
		}
	}
	if params.BrowserContextID != "" && params.BrowserContextID != p.contextID {
		return nil, "browser context is outside this profile"
	}
	if (m.Method == "Target.createTarget" || m.Method == "Page.navigate") && browserUIURL(params.URL) {
		return nil, "browser UI targets are outside this profile"
	}
	pending := cdpPending{method: m.Method, target: params.TargetID, session: params.SessionID, url: params.URL, parent: m.SessionID}
	if m.Method == "Page.navigateToHistoryEntry" {
		pending.historyCommand, pending.entryID = append(json.RawMessage(nil), data...), params.EntryID
		m.Method, m.Params = "Page.getNavigationHistory", nil
		data, _ = json.Marshal(m)
	}
	if m.Method == "Target.setDiscoverTargets" {
		p.discover = params.Discover
		if params.Discover {
			p.discoverFilter = append(json.RawMessage(nil), params.Filter...)
		} else {
			p.discoverFilter = nil
		}
		pending.discoverBrowser = params.Discover && targetFilterIncludes(params.Filter, "browser")
		// Discovery stays enabled upstream (including tab targets) even when the client stops receiving it.
		m.Params = json.RawMessage(`{"discover":true,"filter":[{"type":"browser","exclude":true},{}]}`)
		data, _ = json.Marshal(m)
	}
	p.pending[m.ID] = pending
	return data, ""
}

func (p *cdpPolicy) reply(data []byte, upstream *syncedWS, ctx context.Context) [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	messages := [][]byte{}
	var eventTargetType string
	var m cdpMessage
	if m.UnmarshalJSON(data) != nil {
		return nil
	}
	if m.ID < 0 {
		return nil
	}
	if m.ID > 0 {
		pending, ok := p.pending[m.ID]
		if !ok {
			return nil
		}
		delete(p.pending, m.ID)
		if m.Error == nil && pending.historyCommand != nil {
			var history struct {
				Entries []struct {
					ID  int    `json:"id"`
					URL string `json:"url"`
				} `json:"entries"`
			}
			_ = json.Unmarshal(m.Result, &history)
			allowed := false
			for _, entry := range history.Entries {
				if entry.ID == pending.entryID {
					allowed = !browserUIURL(entry.URL)
					break
				}
			}
			if m.SessionID != "" {
				_, stillAttached := p.sessions[m.SessionID]
				allowed = allowed && stillAttached
			}
			if allowed {
				command := pending.historyCommand
				pending.historyCommand = nil
				p.pending[m.ID] = pending
				if upstream.Write(ctx, websocket.MessageText, command) == nil {
					return nil
				}
				delete(p.pending, m.ID)
			}
			m.Result = nil
			m.Error, _ = json.Marshal(map[string]any{"code": -32000, "message": "Aperture policy: history target is unavailable or outside this profile"})
		}
		if m.Error == nil {
			switch pending.method {
			case "Target.getTargets":
				var r struct {
					Targets []cdpTarget `json:"targetInfos"`
				}
				_ = json.Unmarshal(m.Result, &r)
				filtered := []cdpTarget{}
				for _, t := range r.Targets {
					if p.includes(t) {
						p.targets[t.TargetID] = t
						filtered = append(filtered, t)
					}
				}
				m.Result, _ = json.Marshal(map[string]any{"targetInfos": filtered})
			case "Target.getBrowserContexts":
				m.Result, _ = json.Marshal(map[string]any{"browserContextIds": []string{}})
			case "Target.attachToBrowserTarget":
				var r struct {
					SessionID string `json:"sessionId"`
				}
				_ = json.Unmarshal(m.Result, &r)
				p.sessions[r.SessionID] = cdpSession{target: p.browserID, parent: pending.parent}
			case "Target.setDiscoverTargets":
				// Upstream discovery never reports the browser target (the relay keeps
				// Chrome's default filter), so report it when the client's filter asks.
				if pending.discoverBrowser && p.browserInfo != nil {
					event, _ := json.Marshal(cdpMessage{Method: "Target.targetCreated", SessionID: pending.parent, Params: json.RawMessage(`{"targetInfo":` + string(p.browserInfo) + `}`)})
					messages = append(messages, event)
				}
			case "Target.attachToTarget":
				var r struct {
					SessionID string `json:"sessionId"`
				}
				_ = json.Unmarshal(m.Result, &r)
				if _, allowed := p.targets[pending.target]; allowed {
					p.sessions[r.SessionID] = cdpSession{target: pending.target, parent: pending.parent}
				} else {
					detach, _ := json.Marshal(map[string]any{"id": -4, "method": "Target.detachFromTarget", "sessionId": pending.parent, "params": map[string]any{"sessionId": r.SessionID}})
					_ = upstream.Write(ctx, websocket.MessageText, detach)
					m.Result = nil
					m.Error, _ = json.Marshal(map[string]any{"code": -32000, "message": "Aperture policy: target left the profile while attaching"})
				}
			case "Target.createTarget":
				var r struct {
					TargetID string `json:"targetId"`
				}
				_ = json.Unmarshal(m.Result, &r)
				if p.excluded[r.TargetID] {
					m.Result = nil
					m.Error, _ = json.Marshal(map[string]any{"code": -32000, "message": "Aperture policy: created target is outside this profile"})
				} else if _, known := p.targets[r.TargetID]; !known {
					p.targets[r.TargetID] = cdpTarget{TargetID: r.TargetID, BrowserContextID: p.contextID, Type: "page", URL: pending.url}
				}
			}
		}
	} else {
		m.Params = redactCDPEventHeaders(m.Params)
		var params struct {
			TargetInfo cdpTarget `json:"targetInfo"`
			TargetID   string    `json:"targetId"`
			SessionID  string    `json:"sessionId"`
		}
		_ = json.Unmarshal(m.Params, &params)

		if m.Method == "Target.detachedFromTarget" {
			return p.detachSession(params.SessionID, upstream, ctx, false)
		}
		if params.TargetInfo.TargetID != "" {
			eventTargetType = params.TargetInfo.Type
			target := params.TargetInfo
			if !p.includes(target) {
				p.excluded[target.TargetID] = true
				delete(p.targets, target.TargetID)
				messages = append(messages, p.detachTarget(target.TargetID, upstream, ctx, true)...)
				if m.Method == "Target.attachedToTarget" && params.SessionID != "" {
					resume, _ := json.Marshal(map[string]any{"id": -3, "sessionId": params.SessionID, "method": "Runtime.runIfWaitingForDebugger"})
					_ = upstream.Write(ctx, websocket.MessageText, resume)
					detach, _ := json.Marshal(map[string]any{"id": -4, "sessionId": m.SessionID, "method": "Target.detachFromTarget", "params": map[string]any{"sessionId": params.SessionID}})
					_ = upstream.Write(ctx, websocket.MessageText, detach)
				}
				return messages
			}
			delete(p.excluded, target.TargetID)
			p.targets[target.TargetID] = target
			if m.Method == "Target.attachedToTarget" {
				p.sessions[params.SessionID] = cdpSession{target: target.TargetID, parent: m.SessionID}
			}
		}
		if params.TargetID != "" {
			prev, known := p.targets[params.TargetID]
			if eventTargetType == "" {
				eventTargetType = prev.Type
			}
			if m.Method == "Target.targetDestroyed" {
				delete(p.excluded, params.TargetID)
				delete(p.targets, params.TargetID)
				messages = append(messages, p.detachTarget(params.TargetID, upstream, ctx, false)...)
			}
			if !known {
				return messages
			}
		}
	}
	if m.ID == 0 && (m.Method == "Target.targetCreated" || m.Method == "Target.targetInfoChanged" || m.Method == "Target.targetDestroyed") {
		if !p.discover || (eventTargetType != "" && !targetFilterIncludes(p.discoverFilter, eventTargetType)) {
			return messages
		}
	}
	if m.SessionID != "" {
		if _, ok := p.sessions[m.SessionID]; !ok {
			return nil
		}
	}
	encoded, err := m.encodeReply()
	if err == nil {
		messages = append(messages, encoded)
	}
	return messages
}

// Only the checked envelope is published. A result is already a complete
// JSON value from UnmarshalJSON or a policy rewrite via json.Marshal. Append
// large values once instead of rescanning and escaping every returned row.
func (m cdpMessage) encodeReply() ([]byte, error) {
	if m.ID <= 0 || len(m.Result) < 4096 || m.Error != nil || m.Method != "" || m.Params != nil {
		return json.Marshal(m)
	}
	result := m.Result
	m.Result = nil
	header, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	// The positive ID guarantees a nonempty object.
	const key = `,"result":`
	out := make([]byte, 0, len(header)+len(key)+len(result))
	out = append(out, header[:len(header)-1]...)
	out = append(out, key...)
	out = append(out, result...)
	return append(out, '}'), nil
}

func (p *cdpPolicy) detachTarget(target string, upstream *syncedWS, ctx context.Context, detach bool) [][]byte {
	messages := [][]byte{}
	for id, session := range p.sessions {
		if session.target == target {
			messages = append(messages, p.detachSession(id, upstream, ctx, detach)...)
		}
	}
	return messages
}

func (p *cdpPolicy) detachSession(id string, upstream *syncedWS, ctx context.Context, detach bool) [][]byte {
	session, known := p.sessions[id]
	if !known {
		return nil
	}
	messages := [][]byte{}
	for child, s := range p.sessions {
		if s.parent == id {
			messages = append(messages, p.detachSession(child, upstream, ctx, detach)...)
		}
	}
	delete(p.sessions, id)
	if detach {
		command, _ := json.Marshal(map[string]any{"id": -4, "sessionId": session.parent, "method": "Target.detachFromTarget", "params": map[string]any{"sessionId": id}})
		_ = upstream.Write(ctx, websocket.MessageText, command)
	}
	event, _ := json.Marshal(map[string]any{"method": "Target.detachedFromTarget", "sessionId": session.parent, "params": map[string]any{"sessionId": id, "targetId": session.target}})
	return append(messages, event)
}

func redactCDPEventHeaders(raw json.RawMessage) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return raw
	}
	var strip func(any)
	strip = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if strings.HasSuffix(strings.ToLower(key), "headers") {
					if headers, ok := child.(map[string]any); ok {
						for header := range headers {
							if strings.EqualFold(header, "Proxy-Authorization") {
								delete(headers, header)
							}
						}
					}
				}
				strip(child)
			}
		case []any:
			for _, child := range value {
				strip(child)
			}
		}
	}
	strip(value)
	encoded, err := json.Marshal(value)
	if err != nil {
		return raw
	}
	return encoded
}

func (s *Server) cdpTime() time.Time {
	if s.cdpNow != nil {
		return s.cdpNow()
	}
	return time.Now()
}
