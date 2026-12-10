import { PendingLabel } from "./pending-label";
import { sessionTime as time } from "./session-status";
import type { UploadResult } from "../shared/connection.types";
import { useClient } from "./client";
import { errorMessage } from "./common";
import { requestJson } from "./request";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { ArrowRight, Crosshair, RotateCw, X } from "lucide-react";
import type { ElementReference, Observation } from "../shared/types";
import type { Selection, Act } from "./workspace.types";
import { InspectorEmpty } from "./workspace.inspector.empty";
import { ElementPickerModal } from "./picker";

export function InspectPanel({
  selection,
  act,
  actCount,
}: {
  selection: Selection;
  act: Act;
  actCount: number;
}) {
  const { session, live, human, page } = selection;
  const { execute, notify, pendingTarget } = useClient();
  const busy = pendingTarget({ sessionId: session?.id });
  const [observation, setObservation] = useState<Observation | null>(null);
  const [observationStale, setObservationStale] = useState(false);
  const [target, setTarget] = useState<ElementReference | null>(null);
  const [actionKind, setActionKind] = useState<"click" | "fill" | "type" | "press" | "upload">(
    "click",
  );
  const [actionSelector, setActionSelector] = useState("");
  const [actionFrames, setActionFrames] = useState<string[] | undefined>(undefined);
  const [actionShadow, setActionShadow] = useState<"open" | undefined>(undefined);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [actionText, setActionText] = useState("");
  const [actionKey, setActionKey] = useState("Enter");
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const currentSessionId = useRef<string | undefined>(undefined);
  currentSessionId.current = session?.id;
  useEffect(() => {
    setObservation(null);
    setTarget(null);
    setObservationStale(false);
    setPickerOpen(false);
    setActionFrames(undefined);
    setActionShadow(undefined);
  }, [session?.id]);
  useEffect(() => {
    if (
      observation &&
      (observation.pageId !== session?.activePageId || observation.url !== page?.url)
    ) {
      setObservationStale(true);
      setTarget(null);
    }
  }, [session?.activePageId, page?.url, observation]);
  async function observe() {
    if (!session) return;
    const result = await execute({
      type: "session.observe",
      sessionId: session.id,
      interactiveOnly: false,
    });
    if (
      result?.data.observation &&
      currentSessionId.current === result.data.observation.sessionId
    ) {
      setObservation(result.data.observation);
      setObservationStale(false);
      setTarget(null);
    }
  }
  async function submitAction(event: FormEvent) {
    event.preventDefault();
    if (!session) return;
    const locator =
      target && observation
        ? { ref: target.ref, revision: observation.revision }
        : {
            selector: actionSelector,
            ...(actionFrames?.length ? { frames: actionFrames } : {}),
            ...(actionShadow ? { shadow: actionShadow } : {}),
          };
    if (actionKind === "click") await act({ type: "click", ...locator });
    else if (actionKind === "fill" || actionKind === "type")
      await act({ type: actionKind, ...locator, text: actionText });
    else if (actionKind === "press") await act({ type: "press", key: actionKey });
    else if (uploadFile) {
      if (uploadFile.size > 20 * 1024 * 1024) {
        notify("Choose a file smaller than 20 MB.", "error");
        return;
      }
      setUploading(true);
      try {
        const form = new FormData();
        form.set("file", uploadFile);
        const data = await requestJson<UploadResult>(
          "/api/uploads",
          {
            method: "POST",
            body: form,
          },
          {
            fallback: "The file could not be uploaded.",
          },
        );
        await act({ type: "upload", ...locator, fileId: data.fileId });
      } catch (error) {
        notify(errorMessage(error, "Upload failed."), "error");
      } finally {
        setUploading(false);
      }
    }
  }
  useEffect(() => {
    if (actCount) setObservationStale(true);
  }, [actCount]);
  if (!live || !session) return <InspectorEmpty tab="inspect" />;
  return (
    <>
      <div className="inspector-section">
        <div className="section-heading">
          <h3>Page observation</h3>
          <div className="button-row">
            {human && (
              <button
                type="button"
                className="button small secondary"
                disabled={busy}
                onClick={() => setPickerOpen(true)}
              >
                <Crosshair size={13} />
                Pick element
              </button>
            )}
            <button
              className="button small secondary"
              disabled={busy}
              onClick={() => void observe()}
            >
              <RotateCw size={13} />
              Observe
            </button>
          </div>
        </div>
        <p className="muted">Capture visible page text and elements across allowed frames.</p>
        {observation && (
          <>
            <div className="observation-meta">
              <span>Revision {observation.revision}</span>
              <time>{time(observation.capturedAt)}</time>
            </div>
            {observation.coverage && (
              <p className="muted compact">
                Entered {observation.coverage.frames} frames.
                {observation.coverage.excludedOrigins.length > 0 &&
                  ` Excluded origins: ${observation.coverage.excludedOrigins.join(", ")}.`}
                {observation.coverage.unavailableFrames?.length > 0 &&
                  ` Unavailable frames: ${observation.coverage.unavailableFrames.map((frame) => `${frame.path.join("/")} (${frame.origin || "unknown origin"}: ${frame.reason})`).join(", ")}.`}
                {observation.truncated &&
                  ` Bounded by ${observation.coverage.limitedBy.join(", ") || "capture limits"}.`}
              </p>
            )}
            {observationStale && (
              <div className="inline-notice">
                The page may have changed. Observe again before using a reference.
              </div>
            )}
            <div className="element-list">
              {observation.elements.map((element) => (
                <button
                  key={element.ref}
                  className={`element-row ${target?.ref === element.ref ? "selected" : ""}`}
                  disabled={observationStale}
                  onClick={() => {
                    setTarget(element);
                    setActionSelector("");
                    setActionKind(
                      ["input", "textarea", "select"].includes(element.tag) ? "fill" : "click",
                    );
                  }}
                >
                  <code>{element.ref}</code>
                  <span>
                    <strong>{element.name || element.value || element.tag}</strong>
                    <small>
                      {element.role || element.tag}
                      {element.type ? ` · ${element.type}` : ""}
                      {element.frame.path.length
                        ? ` · Frame ${element.frame.path.join(" / ")}`
                        : " · Top document"}
                    </small>
                  </span>
                </button>
              ))}
              {!observation.elements.length && (
                <p className="muted compact">No actionable elements in this observation.</p>
              )}
            </div>
            <details className="text-observation">
              <summary>Page text</summary>
              <pre>{observation.text || "No page text returned."}</pre>
            </details>
          </>
        )}
      </div>
      <form className="inspector-section tool-form" onSubmit={(event) => void submitAction(event)}>
        <h3>Browser action</h3>
        {!human && <p className="inline-notice">Take control to send input.</p>}
        <label className="field">
          Action
          <select
            value={actionKind}
            onChange={(event) => setActionKind(event.target.value as typeof actionKind)}
          >
            <option value="click">Click</option>
            <option value="fill">Fill field</option>
            <option value="type">Type text</option>
            <option value="press">Press key</option>
            <option value="upload">Upload file</option>
          </select>
        </label>
        {actionKind !== "press" &&
          (target ? (
            <div className="selected-reference">
              <span>
                Target <code>{target.ref}</code> · {target.name || target.tag}
              </span>
              <button
                type="button"
                className="icon-button"
                aria-label="Clear selected element"
                onClick={() => setTarget(null)}
              >
                <X size={13} />
              </button>
            </div>
          ) : (
            <label className="field">
              CSS selector
              <input
                required
                value={actionSelector}
                onChange={(event) => {
                  setActionSelector(event.target.value);
                  setActionFrames(undefined);
                  setActionShadow(undefined);
                }}
                placeholder={actionKind === "upload" ? 'input[type="file"]' : "button, #element"}
                spellCheck={false}
              />
              {(actionFrames?.length || actionShadow) && (
                <span className="field-help">
                  {actionFrames?.length ? `${actionFrames.length} iframe step(s)` : ""}
                  {actionFrames?.length && actionShadow ? " · " : ""}
                  {actionShadow ? "Open shadow DOM" : ""}
                </span>
              )}
            </label>
          ))}
        {(actionKind === "fill" || actionKind === "type") && (
          <label className="field">
            Text
            <textarea
              rows={3}
              value={actionText}
              onChange={(event) => setActionText(event.target.value)}
              placeholder="Text to enter, including 中文 or emoji"
            />
          </label>
        )}
        {actionKind === "press" && (
          <label className="field">
            Key
            <input
              required
              value={actionKey}
              onChange={(event) => setActionKey(event.target.value)}
              placeholder="Enter, Tab, Control+A"
            />
          </label>
        )}
        {actionKind === "upload" && (
          <label className="field">
            File
            <input
              type="file"
              required
              onChange={(event) => setUploadFile(event.target.files?.[0] ?? null)}
            />
            <span className="field-help">
              Up to 20 MB. Choose the page's file input as the target.
            </span>
          </label>
        )}
        <button
          className="button primary full-width"
          disabled={!human || busy || uploading || (!!target && observationStale)}
        >
          <PendingLabel type="session.act" target={{ sessionId: session?.id }}>
            {uploading ? "Uploading…" : "Run action"}
          </PendingLabel>
          <ArrowRight size={14} />
        </button>
      </form>
      {pickerOpen && session && (
        <ElementPickerModal
          sessionId={session.id}
          onSelect={(locator) => {
            setTarget(null);
            setActionSelector(locator.selector);
            setActionFrames(locator.frames);
            setActionShadow(locator.shadow);
            setPickerOpen(false);
          }}
          onClose={() => setPickerOpen(false)}
        />
      )}
    </>
  );
}
