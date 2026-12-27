import {
  useEffect,
  useRef,
  useState,
  type CompositionEvent,
  type KeyboardEvent,
  type PointerEvent,
} from "react";
import type { Session } from "../shared/types";
import type { ScreencastFrame, ScreencastInput } from "../shared/wave4.types";
import type { Notify } from "./client";

function modifierBits(event: {
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}) {
  return (
    (event.altKey ? 1 : 0) |
    (event.ctrlKey ? 2 : 0) |
    (event.metaKey ? 4 : 0) |
    (event.shiftKey ? 8 : 0)
  );
}

function mouseButtonName(button: number): "left" | "middle" | "right" | "none" {
  switch (button) {
    case 0:
      return "left";
    case 1:
      return "middle";
    case 2:
      return "right";
    default:
      return "none";
  }
}

export function ScreencastViewer({ session, onNotify }: { session: Session; onNotify: Notify }) {
  const [frame, setFrame] = useState<ScreencastFrame | null>(null);
  const [statusError, setStatusError] = useState("");
  const wsRef = useRef<WebSocket | null>(null);
  const frameRef = useRef<ScreencastFrame | null>(null);
  const surfaceRef = useRef<HTMLImageElement | null>(null);
  const imeRef = useRef<HTMLTextAreaElement | null>(null);
  const composingRef = useRef(false);
  const moveRafRef = useRef<number | null>(null);
  const queuedMoveRef = useRef<Omit<
    ScreencastInput,
    "pageId" | "docKey" | "frameId" | "width" | "height"
  > | null>(null);

  useEffect(() => {
    let closed = false;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;

    const connect = () => {
      if (closed) return;
      const scheme = location.protocol === "https:" ? "wss:" : "ws:";
      const url = `${scheme}//${location.host}/api/sessions/${encodeURIComponent(session.id)}/screencast`;
      const ws = new WebSocket(url);
      wsRef.current = ws;

      ws.onopen = () => {
        if (closed || wsRef.current !== ws) return;
        attempt = 0;
        setStatusError("");
      };

      ws.onmessage = (event) => {
        if (closed || wsRef.current !== ws || typeof event.data !== "string") return;
        try {
          const parsed = JSON.parse(event.data) as
            | ScreencastFrame
            | { type: "error"; code?: string; message?: string };
          if (parsed.type === "frame") {
            setFrame(parsed);
            setStatusError("");
          } else if (parsed.type === "error" && parsed.message) {
            if (parsed.code !== "STALE_SCREENCAST_FRAME") onNotify(parsed.message, "error");
          }
        } catch {
          // Ignore malformed non-JSON messages cleanly.
        }
      };

      ws.onerror = () => {
        if (closed || wsRef.current !== ws) return;
        setStatusError("Reconnecting interactive screencast…");
      };

      ws.onclose = () => {
        if (wsRef.current === ws) wsRef.current = null;
        if (closed) return;
        const delay = Math.min(800 * 2 ** Math.min(attempt, 3), 5000);
        attempt += 1;
        setStatusError("Reconnecting interactive screencast…");
        retryTimer = setTimeout(connect, delay);
      };
    };

    connect();
    return () => {
      closed = true;
      clearTimeout(retryTimer);
      if (moveRafRef.current !== null) cancelAnimationFrame(moveRafRef.current);
      moveRafRef.current = null;
      queuedMoveRef.current = null;
      frameRef.current = null;
      const ws = wsRef.current;
      wsRef.current = null;
      ws?.close();
    };
  }, [onNotify, session.id, session.generation]);

  useEffect(() => {
    const img = surfaceRef.current;
    if (!img) return;
    const onWheel = (event: globalThis.WheelEvent) => {
      event.preventDefault();
      const pt = pointerCoords(event);
      if (!pt) return;
      sendInput({
        type: "wheel",
        x: pt.x,
        y: pt.y,
        deltaX: event.deltaX,
        deltaY: event.deltaY,
        modifiers: modifierBits(event),
      });
    };
    img.addEventListener("wheel", onWheel, { passive: false });
    return () => img.removeEventListener("wheel", onWheel);
  }, [frame !== null]);

  function sendInput(
    payload: Omit<ScreencastInput, "pageId" | "docKey" | "frameId" | "width" | "height">,
  ) {
    const ws = wsRef.current;
    const cur = frameRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN || !cur) return;
    const full: ScreencastInput = {
      ...payload,
      pageId: cur.pageId,
      docKey: cur.docKey,
      frameId: cur.frameId,
      width: cur.width,
      height: cur.height,
    };
    ws.send(JSON.stringify(full));
  }

  function pointerCoords(event: { clientX: number; clientY: number }) {
    const img = surfaceRef.current;
    const cur = frameRef.current;
    if (!img || !cur) return null;
    const rect = img.getBoundingClientRect();
    if (!rect.width || !rect.height) return null;
    const x = Math.max(
      0,
      Math.min(cur.width, ((event.clientX - rect.left) / rect.width) * cur.width),
    );
    const y = Math.max(
      0,
      Math.min(cur.height, ((event.clientY - rect.top) / rect.height) * cur.height),
    );
    return { x, y };
  }

  function handlePointerDown(event: PointerEvent<HTMLImageElement>) {
    imeRef.current?.focus({ preventScroll: true });
    const pt = pointerCoords(event);
    if (!pt) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    sendInput({
      type: "mouseDown",
      x: pt.x,
      y: pt.y,
      button: mouseButtonName(event.button),
      buttons: event.buttons || 1,
      clickCount: event.detail > 1 ? Math.min(event.detail, 3) : 1,
      modifiers: modifierBits(event),
    });
  }

  function handlePointerMove(event: PointerEvent<HTMLImageElement>) {
    if (!frameRef.current) return;
    const pt = pointerCoords(event);
    if (!pt) return;
    queuedMoveRef.current = {
      type: "mouseMove",
      x: pt.x,
      y: pt.y,
      buttons: event.buttons,
      modifiers: modifierBits(event),
    };
    if (moveRafRef.current === null) {
      moveRafRef.current = requestAnimationFrame(() => {
        moveRafRef.current = null;
        const next = queuedMoveRef.current;
        queuedMoveRef.current = null;
        if (next) sendInput(next);
      });
    }
  }

  function handlePointerUp(event: PointerEvent<HTMLImageElement>) {
    // A menu or another surface may have received this gesture's press.
    if (!event.currentTarget.hasPointerCapture(event.pointerId)) return;
    if (moveRafRef.current !== null) {
      cancelAnimationFrame(moveRafRef.current);
      moveRafRef.current = null;
    }
    if (queuedMoveRef.current) {
      sendInput(queuedMoveRef.current);
      queuedMoveRef.current = null;
    }
    event.currentTarget.releasePointerCapture(event.pointerId);
    const pt = pointerCoords(event);
    if (!pt) return;
    sendInput({
      type: "mouseUp",
      x: pt.x,
      y: pt.y,
      button: mouseButtonName(event.button),
      buttons: event.buttons,
      clickCount: 1,
      modifiers: modifierBits(event),
    });
  }

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (composingRef.current || event.nativeEvent.isComposing || event.key === "Process") return;
    event.preventDefault();
    sendInput({
      type: "keyDown",
      key: event.key,
      code: event.code,
      keyCode: event.keyCode,
      modifiers: modifierBits(event),
      text:
        event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey
          ? event.key
          : "",
    });
  }

  function handleKeyUp(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (composingRef.current || event.nativeEvent.isComposing || event.key === "Process") return;
    event.preventDefault();
    sendInput({
      type: "keyUp",
      key: event.key,
      code: event.code,
      keyCode: event.keyCode,
      modifiers: modifierBits(event),
    });
  }

  function handleCompositionStart() {
    composingRef.current = true;
  }

  function handleCompositionUpdate(event: CompositionEvent<HTMLTextAreaElement>) {
    const text = event.data ?? "";
    sendInput({
      type: "imeSetComposition",
      text,
      selectionStart: text.length,
      selectionEnd: text.length,
    });
  }

  function handleCompositionEnd(event: CompositionEvent<HTMLTextAreaElement>) {
    composingRef.current = false;
    const text = event.data ?? "";
    event.currentTarget.value = "";
    sendInput({ type: "imeCommit", text });
  }

  return (
    <div
      className="preview-frame screencast-stage"
      style={{
        aspectRatio: `${frame?.width || session.geometry?.observed.innerWidth || 1440} / ${frame?.height || session.geometry?.observed.innerHeight || 900}`,
      }}
    >
      <textarea
        ref={imeRef}
        className="screencast-ime"
        aria-label="Interactive screencast keyboard and IME input"
        value=""
        onChange={() => {}}
        onKeyDown={handleKeyDown}
        onKeyUp={handleKeyUp}
        onCompositionStart={handleCompositionStart}
        onCompositionUpdate={handleCompositionUpdate}
        onCompositionEnd={handleCompositionEnd}
        onBlur={() => {
          if (composingRef.current) {
            composingRef.current = false;
            sendInput({ type: "imeCancel" });
          }
        }}
      />
      {frame ? (
        <img
          ref={surfaceRef}
          className="preview-image screencast-image"
          src={`data:${frame.mimeType};base64,${frame.data}`}
          alt={`Interactive worker screencast (${frame.width}x${frame.height} @${frame.deviceScaleFactor}x)`}
          draggable={false}
          onLoad={() => {
            frameRef.current = frame;
          }}
          onContextMenu={(event) => event.preventDefault()}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
        />
      ) : (
        <div className="preview-message">
          <strong>{statusError || "Connecting interactive screencast…"}</strong>
          <span>
            Click anywhere on the viewport once frames appear to send mouse, wheel, keyboard, and
            IME input.
          </span>
        </div>
      )}
    </div>
  );
}
