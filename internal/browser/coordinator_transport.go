package browser

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/go-rod/rod/lib/proto"
)

// Rod needs a full Page handle for input and observation. Reuse the already
// coordinated CDP session so obtaining that handle cannot attach a second
// client or bypass configuration. Its event lifetime stays session-wide.
type coordinatorTransport struct {
	rod.CDPClient
	endpoint string
	socket   *orderedSocket
	mu       sync.Mutex
	owner    *running
}

func checkFieldOwnership(engine domain.EngineKind, method string) error {
	var field domain.IdentityField
	switch method {
	case "Emulation.setUserAgentOverride", "Network.setUserAgentOverride":
		field = domain.FieldUA
	case "Emulation.setDeviceMetricsOverride":
		field = domain.FieldScreenMetrics
	case "Emulation.setTimezoneOverride":
		field = domain.FieldTimezone
	case "Emulation.setLocaleOverride":
		field = domain.FieldLocale
	case "Emulation.setGeolocationOverride":
		field = domain.FieldGeolocation
	case "Emulation.setHardwareConcurrencyOverride":
		field = domain.FieldHardwareConcurrency
	default:
		return nil
	}
	if domain.EngineOwnsField(engine, field) {
		return failure("ENGINE_FIELD_OWNERSHIP_CONFLICT", "Refused CDP "+method+" because engine "+string(engine)+" owns "+string(field)+".")
	}
	return nil
}

func (c *coordinatorTransport) Call(ctx context.Context, session, method string, params any) ([]byte, error) {
	if err := checkIdentityRead(ctx, method, params); err != nil {
		return nil, err
	}
	c.mu.Lock()
	s := c.owner
	c.mu.Unlock()
	if s != nil {
		if err := checkFieldOwnership(s.input.Profile.Engine, method); err != nil {
			return nil, err
		}
	}
	if method == "Target.attachToTarget" {
		encoded, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		var attach proto.TargetAttachToTarget
		if err = json.Unmarshal(encoded, &attach); err != nil {
			return nil, err
		}
		if s != nil {
			s.mu.Lock()
			t := s.targets[attach.TargetID]
			var id proto.TargetSessionID
			if t != nil && (t.included || t.bootstrap) {
				id = t.session
			}
			s.mu.Unlock()
			if id != "" {
				return json.Marshal(proto.TargetAttachToTargetResult{SessionID: id})
			}
		}
	}
	if s != nil {
		s.mu.Lock()
		target := s.targetSessions[proto.TargetSessionID(session)]
		paused := target != nil && !target.resumed
		s.mu.Unlock()
		if paused {
			timeout := targetSetupTimeout
			// A cold renderer can need more than two seconds to resume when
			// browsers start together. Keep the normal five-second target
			// budget for that acknowledgement only. Never retry the command.
			if method == (proto.RuntimeRunIfWaitingForDebugger{}).ProtoReq() {
				timeout = targetCallTimeout
			}
			calling, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return c.CDPClient.Call(calling, session, method, params)
		}
	}
	return c.CDPClient.Call(ctx, session, method, params)
}
func connectCoordinatedBrowser(endpoint string) (*rod.Browser, *coordinatorTransport, error) {
	ws := &cdp.WebSocket{}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return nil, nil, err
	}
	headers := http.Header{"Sec-WebSocket-Key": {base64.StdEncoding.EncodeToString(key)}}
	if err := ws.Connect(context.Background(), endpoint, headers); err != nil {
		return nil, nil, err
	}
	socket := &orderedSocket{WebSocketable: ws}
	client := cdp.New().Start(socket)
	transport := &coordinatorTransport{CDPClient: client, socket: socket, endpoint: endpoint}
	b := rod.New().NoDefaultDevice().Client(transport)
	if err := b.Connect(); err != nil {
		_ = ws.Close()
		return nil, nil, err
	}
	return b, transport, nil
}

// Replies to orderedSocket requests use IDs above Rod's own counter, so they
// are routed here and never reach Rod's client.
const orderedIDBase = 1 << 30

type orderedReply struct {
	data []byte
	err  error
}

// orderedSocket writes a request now and lets the caller await its reply
// later. A paused service worker answers configuration only after every
// session holding it has resumed it, yet its configuration must reach the
// wire before that resume.
type orderedSocket struct {
	cdp.WebSocketable
	writeMu        sync.Mutex
	next           atomic.Int64
	waiting        atomic.Int64
	pending        sync.Map // int -> chan orderedReply
	droppedConsole atomic.Int64
}

func (w *orderedSocket) Send(data []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.WebSocketable.Send(data)
}

func (w *orderedSocket) send(session, method string, params any) func(context.Context) ([]byte, error) {
	id := orderedIDBase + int(w.next.Add(1))
	reply := make(chan orderedReply, 1)
	w.waiting.Add(1)
	w.pending.Store(id, reply)
	data, err := json.Marshal(cdp.Request{ID: id, SessionID: session, Method: method, Params: params})
	if err == nil {
		err = w.Send(data)
	}
	if err != nil {
		w.forget(id)
		return func(context.Context) ([]byte, error) { return nil, err }
	}
	return func(ctx context.Context) ([]byte, error) {
		defer w.forget(id)
		if err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-reply:
			return r.data, r.err
		}
	}
}

func (w *orderedSocket) forget(id int) {
	if _, ok := w.pending.LoadAndDelete(id); ok {
		w.waiting.Add(-1)
	}
}

// Chrome sends the method before event parameters. Inspect only the
// envelope, never a string inside a page-provided payload. Unknown field
// order is passed through so a response cannot be mistaken for a log.
func oversizedConsoleEvent(data []byte) bool {
	if len(data) <= diagnosticPageBytes {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data[:512]))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	for range 2 {
		key, err := dec.Token()
		if err != nil || (key != "method" && key != "sessionId") {
			return false
		}
		value, err := dec.Token()
		if err != nil {
			return false
		}
		if key == "method" {
			return value == "Runtime.consoleAPICalled" || value == "Runtime.exceptionThrown"
		}
		if _, ok := value.(string); !ok {
			return false
		}
	}
	return false
}

func (w *orderedSocket) Read() ([]byte, error) {
	for {
		data, err := w.WebSocketable.Read()
		if err != nil {
			w.pending.Range(func(_, reply any) bool {
				select {
				case reply.(chan orderedReply) <- orderedReply{err: err}:
				default:
				}
				return true
			})
			return nil, err
		}
		// Avoid parsing and copying multi-megabyte logs on the single
		// reader that also delivers every navigation and input response.
		if oversizedConsoleEvent(data) {
			w.droppedConsole.Add(1)
			continue
		}
		if w.waiting.Load() == 0 {
			return data, nil
		}
		// Skip full JSON unmarshaling of huge event frames (e.g. multi-MB console payloads).
		if !bytes.Contains(data, []byte(`"id"`)) {
			return data, nil
		}
		var res cdp.Response
		if json.Unmarshal(data, &res) != nil || res.ID <= orderedIDBase {
			return data, nil
		}
		if reply, ok := w.pending.LoadAndDelete(res.ID); ok {
			w.waiting.Add(-1)
			r := orderedReply{data: res.Result}
			if res.Error != nil {
				r = orderedReply{err: res.Error}
			}
			reply.(chan orderedReply) <- r
		}
	}
}
