package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/coder/websocket"
)

const (
	screencastReadLimit    = 64 << 10
	screencastInputQueue   = 32
	screencastWriteTimeout = 5 * time.Second
)

type screencastWorkspace interface {
	OpenScreencast(ctx context.Context, sessionID string, p domain.Principal) (*workspace.ScreencastSession, error)
}

func (s *Server) screencastRoute(w http.ResponseWriter, r *http.Request, principal domain.Principal, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	if principal.Kind != "human" {
		writeError(w, 403, "HUMAN_REQUIRED", "Interactive screencast requires local human control.", "")
		return
	}
	if !localPeer(r.RemoteAddr) || !localOrigin(r.Header.Get("Origin")) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		writeError(w, 403, "ORIGIN_FORBIDDEN", "Interactive screencast requires a local origin and loopback connection.", "")
		return
	}
	if !validCDPHandshake(r) {
		writeError(w, 400, "websocket_required", "Connect using a WebSocket client.", "")
		return
	}
	provider, ok := s.workspace.(screencastWorkspace)
	if !ok {
		writeError(w, 501, "not_implemented", "Screencast streaming is unavailable.", "")
		return
	}
	viewer, err := provider.OpenScreencast(r.Context(), sessionID, principal)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	defer viewer.Close()

	rawConn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn := &syncedWS{Conn: rawConn}
	conn.SetReadLimit(screencastReadLimit)
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-viewer.Done():
		case <-s.sseDone:
		case <-ctx.Done():
			return
		}
		cancel()
		_ = conn.Close(websocket.StatusNormalClosure, "screencast ended")
	}()

	writeErrJSON := func(code, message string) {
		payload, _ := json.Marshal(map[string]string{
			"type":    "error",
			"code":    code,
			"message": message,
		})
		writeCtx, wCancel := context.WithTimeout(ctx, screencastWriteTimeout)
		_ = conn.Write(writeCtx, websocket.MessageText, payload)
		wCancel()
	}

	// Outbound frame writer
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case frame, open := <-viewer.Frames():
				if !open {
					cancel()
					return
				}
				payload, err := json.Marshal(frame)
				if err != nil {
					continue
				}
				writeCtx, wCancel := context.WithTimeout(ctx, screencastWriteTimeout)
				err = conn.Write(writeCtx, websocket.MessageText, payload)
				wCancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Bounded serialized input worker with a dedicated release queue so keyUp/mouseUp/IME cancel never drop.
	inputs := make(chan domain.ScreencastInput, screencastInputQueue)
	releases := make(chan domain.ScreencastInput, screencastInputQueue)
	inputDone := make(chan struct{})
	dispatch := func(in domain.ScreencastInput) {
		if err := viewer.DispatchInput(ctx, in); err != nil {
			code := "internal_error"
			var withCode interface{ CodeValue() string }
			if errors.As(err, &withCode) {
				code = withCode.CodeValue()
			}
			writeErrJSON(code, err.Error())
		}
	}
	go func() {
		defer close(inputDone)
		for {
			select {
			case in := <-releases:
				dispatch(in)
				continue
			default:
			}
			select {
			case <-ctx.Done():
				return
			case in := <-releases:
				dispatch(in)
			case in, open := <-inputs:
				if !open {
					return
				}
				dispatch(in)
			}
		}
	}()

	for {
		kind, data, err := conn.Read(ctx)
		if err != nil || ctx.Err() != nil {
			break
		}
		if kind != websocket.MessageText {
			writeErrJSON("invalid_action", "Send JSON screencast input messages.")
			continue
		}
		var in domain.ScreencastInput
		if err := domain.DecodeStrict(bytes.NewReader(data), &in); err != nil {
			writeErrJSON("invalid_action", "Screencast input payload is invalid.")
			continue
		}
		switch in.Type {
		case "mouseUp", "keyUp", "imeCancel", "imeCommit":
			select {
			case releases <- in:
			case <-ctx.Done():
			}
		case "mouseMove":
			select {
			case inputs <- in:
			default:
				// Coalesce rapid pointer moves quietly when busy.
			}
		default:
			select {
			case inputs <- in:
			default:
				writeErrJSON("input_queue_full", "Input queue overflow; slow down interaction.")
			}
		}
	}
	close(inputs)
	cancel()
	<-inputDone
	<-writerDone
}
