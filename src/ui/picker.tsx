import { Crosshair, RefreshCw, X } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type {
  PickCandidate,
  PickFieldSuggestion,
  PickResult,
  PickRowSuggestion,
  TaskLocator,
} from "../shared/wave4.types";
import { useClient } from "./client";

export type PickerMode = "rows" | "element" | "field";

interface PreviewMeta {
  pageId: string;
  docKey: string;
  previewFrameId: string;
  cssWidth: number;
  cssHeight: number;
}

export function ElementPickerModal({
  sessionId,
  mode = "element",
  allowedOrigins,
  initialRef,
  within,
  onSelect,
  onSelectRowWithFields,
  onClose,
}: {
  sessionId: string;
  mode?: PickerMode;
  allowedOrigins?: string[];
  initialRef?: { ref: string; revision?: number; pageId?: string };
  within?: TaskLocator;
  onSelect: (locator: TaskLocator, matchCount: number) => void;
  onSelectRowWithFields?: (row: PickRowSuggestion, chosenFields: PickFieldSuggestion[]) => void;
  onClose: () => void;
}) {
  const { execute, pendingTarget } = useClient();
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => node.close();
  }, []);
  const picking = pendingTarget({ sessionId });
  const [tick, setTick] = useState(0);
  const [cursor, setCursor] = useState({ x: 0.5, y: 0.5 });
  const [imageUrl, setImageUrl] = useState("");
  const [meta, setMeta] = useState<PreviewMeta | null>(null);
  const [loadingPreview, setLoadingPreview] = useState(true);
  const [error, setError] = useState("");
  const [result, setResult] = useState<PickResult | null>(null);
  const [confirmed, setConfirmed] = useState<Record<number, boolean>>({});
  const [selectedRowFields, setSelectedRowFields] = useState<Record<string, boolean>>({});

  useEffect(() => {
    let cancelled = false;
    let createdUrl = "";
    setLoadingPreview(true);
    setError("");
    void (async () => {
      try {
        const res = await fetch(
          `/api/sessions/${encodeURIComponent(sessionId)}/preview.jpg?pick=1&t=${tick}`,
          {
            credentials: "same-origin",
          },
        );
        if (!res.ok) {
          const payload = (await res.json().catch(() => null)) as {
            error?: { message?: string };
          } | null;
          throw new Error(payload?.error?.message || "Preview could not be captured.");
        }
        const blob = await res.blob();
        createdUrl = URL.createObjectURL(blob);
        if (cancelled) {
          URL.revokeObjectURL(createdUrl);
          return;
        }
        const pageId = res.headers.get("X-Aperture-Page-Id") ?? "";
        const docKey = res.headers.get("X-Aperture-Doc-Key") ?? "";
        const previewFrameId = res.headers.get("X-Aperture-Preview-Frame-Id") ?? "";
        const cssWidth = Number(res.headers.get("X-Aperture-Css-Width") ?? "0") || 0;
        const cssHeight = Number(res.headers.get("X-Aperture-Css-Height") ?? "0") || 0;
        setMeta({ pageId, docKey, previewFrameId, cssWidth, cssHeight });
        setImageUrl(createdUrl);
      } catch (err) {
        if (!cancelled)
          setError(err instanceof Error ? err.message : "Preview could not be loaded.");
      } finally {
        if (!cancelled) setLoadingPreview(false);
      }
    })();
    return () => {
      cancelled = true;
      if (createdUrl) URL.revokeObjectURL(createdUrl);
    };
  }, [sessionId, tick]);

  const runRefPick = useCallback(async () => {
    if (!initialRef?.ref) return;
    setError("");
    const res = await execute(
      {
        type: "session.pick",
        sessionId,
        pageId: initialRef.pageId,
        ref: initialRef.ref,
        revision: initialRef.revision,
        ...(within?.selector ? { within } : {}),
        ...(allowedOrigins?.length ? { allowedOrigins } : {}),
      },
      { onError: setError },
    );
    if (res?.data.pick) {
      setResult(res.data.pick);
      setConfirmed({});
    }
  }, [allowedOrigins, execute, initialRef, sessionId, within]);

  useEffect(() => {
    if (initialRef?.ref) void runRefPick();
  }, [initialRef?.ref, runRefPick]);

  function moveCursor(event: React.KeyboardEvent<HTMLButtonElement>) {
    if (!meta || !["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"].includes(event.key)) return;
    event.preventDefault();
    const horizontal = event.key === "ArrowLeft" || event.key === "ArrowRight";
    const axis = horizontal ? "x" : "y";
    const extent = (horizontal ? meta.cssWidth : meta.cssHeight) || 1000;
    const step = event.shiftKey ? 1 / extent : 0.05;
    const direction = event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 1;
    setCursor((point) => ({
      ...point,
      [axis]: Math.max(0, Math.min(1 - 1 / extent, point[axis] + step * direction)),
    }));
  }

  async function handlePreviewClick(event: React.MouseEvent<HTMLButtonElement>) {
    if (loadingPreview || picking || !meta?.pageId || !meta.docKey || !meta.previewFrameId) return;
    const image = event.currentTarget.querySelector("img")!;
    const rect = image.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const basisW = meta.cssWidth || image.naturalWidth || rect.width;
    const basisH = meta.cssHeight || image.naturalHeight || rect.height;
    const point =
      event.detail === 0
        ? cursor
        : {
            x: Math.max(0, Math.min(1 - 1 / basisW, (event.clientX - rect.left) / rect.width)),
            y: Math.max(0, Math.min(1 - 1 / basisH, (event.clientY - rect.top) / rect.height)),
          };
    setCursor(point);
    const x = point.x * basisW;
    const y = point.y * basisH;
    setError("");
    const res = await execute(
      {
        type: "session.pick",
        sessionId,
        pageId: meta.pageId,
        point: {
          x,
          y,
          pageId: meta.pageId,
          docKey: meta.docKey,
          previewFrameId: meta.previewFrameId,
        },
        ...(within?.selector ? { within } : {}),
        ...(allowedOrigins?.length ? { allowedOrigins } : {}),
      },
      { onError: setError },
    );
    if (res?.data.pick) {
      setResult(res.data.pick);
      setConfirmed({});
      const defaults: Record<string, boolean> = {};
      for (const row of res.data.pick.rowSuggestions) {
        for (const f of row.fields) {
          defaults[`${row.locator.selector}:${f.name}`] = true;
        }
      }
      setSelectedRowFields(defaults);
    }
  }

  function needsConfirm(candidate: PickCandidate): boolean {
    if (mode === "rows") return candidate.matchCount === 0;
    return candidate.matchCount !== 1;
  }

  return (
    <dialog ref={dialog} className="picker-dialog" aria-label="Element picker" onCancel={onClose}>
      <div className="dialog-heading">
        <div>
          <h2>
            <Crosshair size={16} /> Pick element on preview
          </h2>
          <p className="muted">
            Click inside the screenshot preview to inspect selectors without clicking the live page.
          </p>
        </div>
        <div className="button-row">
          <button
            type="button"
            className="button small secondary"
            disabled={loadingPreview || picking}
            onClick={() => setTick((t) => t + 1)}
          >
            <RefreshCw size={13} /> Refresh preview
          </button>
          <button
            type="button"
            className="icon-button"
            aria-label="Close element picker"
            onClick={onClose}
          >
            <X size={16} />
          </button>
        </div>
      </div>

      <div className="dialog-body picker-body">
        {error && (
          <div className="form-error picker-error" role="alert">
            <span>{error}</span>
            <button
              type="button"
              className="button small secondary"
              onClick={() => setTick((t) => t + 1)}
            >
              Refresh preview
            </button>
          </div>
        )}

        <div className="picker-layout">
          <div className="picker-preview-pane">
            {imageUrl ? (
              <button
                type="button"
                className="picker-surface"
                aria-label="Inspect a point in the preview"
                aria-describedby="picker-keys"
                aria-disabled={picking || loadingPreview}
                onKeyDown={moveCursor}
                onClick={(e) => void handlePreviewClick(e)}
              >
                <img
                  src={imageUrl}
                  alt="Element picker preview"
                  className="picker-preview-img"
                  draggable={false}
                />
                <Crosshair
                  size={20}
                  className="picker-pointer"
                  aria-hidden="true"
                  style={{ left: cursor.x * 100 + "%", top: cursor.y * 100 + "%" }}
                />
              </button>
            ) : (
              <div className="picker-placeholder">
                {loadingPreview ? "Capturing preview…" : "Preview unavailable."}
              </div>
            )}
            <p className="muted compact" id="picker-keys">
              Use the arrow keys to move. Hold Shift for finer steps. Press Enter to inspect.
            </p>
          </div>

          <div className="picker-results-pane">
            {!result ? (
              <p className="muted">
                Click any element in the preview image to view ranked selectors and repeating row
                containers.
              </p>
            ) : (
              <>
                <div className="picker-element-summary">
                  <strong>
                    &lt;{result.tag}&gt; {result.role ? `· ${result.role}` : ""}
                  </strong>
                  {result.accessibleName && <span>“{result.accessibleName}”</span>}
                  <div className="picker-badges">
                    <span className="badge">{result.origin}</span>
                    {result.frames && result.frames.length > 0 && (
                      <span className="badge">{result.frames.length} iframe step(s)</span>
                    )}
                    {result.inShadow && <span className="badge">Open shadow DOM</span>}
                    {result.sensitive && <span className="badge warn">Sensitive element</span>}
                  </div>
                </div>

                {mode === "rows" && result.rowSuggestions.length > 0 && (
                  <div className="picker-section">
                    <h3>Repeating row containers</h3>
                    {result.rowSuggestions.map((row, idx) => (
                      <div key={`${row.locator.selector}-${idx}`} className="picker-card">
                        <div className="picker-card-header">
                          <code>{row.locator.selector}</code>
                          <span className="badge">{row.count} rows</span>
                        </div>
                        {!row.frameUnique && (
                          <p className="form-error">
                            Frame chain is not unique and cannot be confirmed.
                          </p>
                        )}
                        {row.previews.length > 0 && (
                          <ul className="picker-preview-list">
                            {row.previews.map((p, pi) => (
                              <li key={pi}>{p || "(empty row)"}</li>
                            ))}
                          </ul>
                        )}
                        {row.fields.length > 0 && onSelectRowWithFields && (
                          <div className="picker-field-picks">
                            {row.fields.map((f) => {
                              const key = `${row.locator.selector}:${f.name}`;
                              return (
                                <label key={key} className="picker-field-check">
                                  <input
                                    type="checkbox"
                                    checked={!!selectedRowFields[key]}
                                    onChange={(e) =>
                                      setSelectedRowFields((cur) => ({
                                        ...cur,
                                        [key]: e.target.checked,
                                      }))
                                    }
                                  />
                                  <span>
                                    {f.name} (<code>{f.locator.selector}</code>)
                                  </span>
                                </label>
                              );
                            })}
                          </div>
                        )}
                        <div className="button-row">
                          <button
                            type="button"
                            className="button small primary"
                            disabled={!row.frameUnique}
                            onClick={() => {
                              if (onSelectRowWithFields) {
                                const chosen = row.fields.filter(
                                  (f) => selectedRowFields[`${row.locator.selector}:${f.name}`],
                                );
                                onSelectRowWithFields(row, chosen);
                              } else {
                                onSelect(row.locator, row.count);
                              }
                            }}
                          >
                            Use row container
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}

                <div className="picker-section">
                  <h3>
                    {mode === "field" ? "Row-relative field selectors" : "Selector candidates"}
                  </h3>
                  {result.candidates.length === 0 && (
                    <p className="form-error">
                      {mode === "field" && within?.selector
                        ? `Picked element is not inside any container matching row selector "${within.selector}".`
                        : "No valid selectors were found for this element."}
                    </p>
                  )}
                  {result.candidates.map((c, idx) => {
                    const confirmReq = needsConfirm(c);
                    const countText =
                      c.matchCount === 0
                        ? "matches nothing now"
                        : c.matchCount === 1
                          ? "1 match"
                          : `matches ${c.matchCount}`;
                    return (
                      <div key={`${c.locator.selector}-${idx}`} className="picker-card">
                        <div className="picker-card-header">
                          <strong>{c.label}</strong>
                          <span
                            className={`badge ${
                              c.matchCount === 1
                                ? "good"
                                : mode === "rows" && c.matchCount > 1
                                  ? ""
                                  : "warn"
                            }`}
                          >
                            {countText}
                          </span>
                        </div>
                        <code className="picker-selector">{c.locator.selector}</code>
                        {c.description && <small className="muted">{c.description}</small>}
                        {!c.framesUnique && (
                          <p className="form-error">
                            Invalid frame addressing — one or more iframe steps match multiple
                            elements and cannot be confirmed.
                          </p>
                        )}
                        {c.framesUnique && confirmReq && (
                          <label className="picker-confirm-check">
                            <input
                              type="checkbox"
                              checked={!!confirmed[idx]}
                              onChange={(e) =>
                                setConfirmed((cur) => ({ ...cur, [idx]: e.target.checked }))
                              }
                            />
                            <span>Confirm using selector with {countText}</span>
                          </label>
                        )}
                        <div className="button-row">
                          <button
                            type="button"
                            className="button small secondary"
                            disabled={!c.framesUnique || (confirmReq && !confirmed[idx])}
                            onClick={() => onSelect(c.locator, c.matchCount)}
                          >
                            Use selector
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </>
            )}
          </div>
        </div>
      </div>
    </dialog>
  );
}
