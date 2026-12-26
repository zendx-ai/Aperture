import { useEffect, useRef, useState } from "react";
import { ImageOff, LoaderCircle, Pause, RefreshCw } from "lucide-react";

// Share the frame budget across all tiles. Waiting entries are removed on
// scroll/unmount, and slow browsers cannot build a backlog of interval ticks.
const waiting = new Set<() => void>();
let pending = 0;
function pump() {
  while (pending < 2 && waiting.size) {
    const start = waiting.values().next().value!;
    waiting.delete(start);
    start();
  }
}

type Props = {
  id: string;
  number: number;
  pageId: string;
  revision: number;
  onStale: () => void;
  active: boolean;
  paused: boolean;
  economy: boolean;
  message: string;
  update: number;
  onSelect: () => void;
};
export function WindowPreview({
  id,
  number,
  pageId,
  revision,
  onStale,
  active,
  paused,
  economy,
  message,
  update,
  onSelect,
}: Props) {
  const host = useRef<HTMLDivElement>(null);
  const [image, setImage] = useState("");
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);
  const currentURL = useRef("");
  const cadence = useRef(0);
  cadence.current = economy ? 5000 : active ? 950 : 2400;
  useEffect(
    () => () => {
      if (currentURL.current) URL.revokeObjectURL(currentURL.current);
      currentURL.current = "";
    },
    [],
  );
  useEffect(() => {
    const tile = host.current;
    if (!tile || !pageId || paused || message) return;
    let disposed = false,
      visible = false;
    let controller: AbortController | undefined;
    let timer: number | undefined;
    let delay = 0;
    const awake = () => !disposed && visible && !document.hidden;
    async function capture() {
      if (!awake() || controller) return;
      pending++;
      const request = new AbortController();
      controller = request;
      const timeout = window.setTimeout(
        () => request.abort(new DOMException("Time limit", "TimeoutError")),
        9000,
      );
      try {
        const response = await fetch(
          "/api/sessions/" + encodeURIComponent(id) + "/preview.jpg?overview=1",
          { signal: request.signal, cache: "no-store", credentials: "same-origin" },
        );
        const actual = response.headers.get("X-Aperture-Page-Id");
        if (!awake() || request.signal.aborted) return;
        const changed =
          actual !== pageId ||
          response.headers.get("X-Aperture-Page-Revision") !== String(revision);
        if (response.status === 409 || (response.ok && changed)) {
          onStale();
          throw new Error("Window document changed");
        }
        if (!response.ok || !response.headers.get("content-type")?.startsWith("image/"))
          throw new Error("No current frame");
        const blob = await response.blob();
        if (!awake() || request.signal.aborted) return;
        const url = URL.createObjectURL(blob);
        if (currentURL.current) URL.revokeObjectURL(currentURL.current);
        currentURL.current = url;
        setImage(url);
        setFailed(false);
        delay = 0;
      } catch {
        if (
          awake() &&
          (!request.signal.aborted || request.signal.reason?.name === "TimeoutError")
        ) {
          setFailed(true);
          delay = Math.min(15000, Math.max(3200, delay * 2));
        }
      } finally {
        pending--;
        clearTimeout(timeout);
        controller = undefined;
        if (awake()) timer = window.setTimeout(enqueue, delay || cadence.current);
        pump();
      }
    }
    function enqueue() {
      if (awake() && !controller) {
        waiting.add(capture);
        pump();
      }
    }
    function visibility() {
      clearTimeout(timer);
      waiting.delete(capture);
      if (!awake()) controller?.abort();
      else enqueue();
    }
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      visibility();
    });
    observer.observe(tile);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      disposed = true;
      visibility();
      observer.disconnect();
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [id, pageId, revision, onStale, paused, message, update, retry]);
  return (
    <div ref={host} className="window-preview">
      {message ? (
        <div className="window-preview-state">
          <ImageOff size={19} />
          {message}
        </div>
      ) : failed && !paused ? (
        <button
          type="button"
          className="window-preview-state"
          onClick={() => {
            setFailed(false);
            setRetry((n) => n + 1);
          }}
        >
          <RefreshCw size={18} />
          Preview unavailable · Retry
        </button>
      ) : (
        <button
          type="button"
          className="window-image"
          onClick={onSelect}
          aria-label={"Select window " + number}
        >
          {image ? (
            <img src={image} draggable={false} alt={"Live preview of window " + number} />
          ) : (
            !paused && (
              <span className="window-preview-state">
                <LoaderCircle className="window-spin" size={18} />
                Loading preview…
              </span>
            )
          )}
          {paused && (
            <span className="window-pause-label">
              <Pause size={12} /> Previews paused
            </span>
          )}
        </button>
      )}
    </div>
  );
}
