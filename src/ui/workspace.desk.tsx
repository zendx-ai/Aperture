import { controlLabel } from "./session-status";
import { useClient, controlPendingFor } from "./client";
import { pageLabel } from "./common";
import { useEffect, useRef, useState, type MouseEvent } from "react";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpRight,
  Camera,
  ChevronRight,
  Circle,
  Globe2,
  Hand,
  Layers3,
  Monitor,
  MousePointer2,
  Play,
  Plus,
  RotateCw,
  Settings2,
  Square,
  X,
} from "lucide-react";
import type { Profile, WorkspaceState } from "../shared/types";
import { InputPacing } from "./input-pacing";
import type { Selection, Act } from "./workspace.types";

export function BrowserDesk({
  state,
  selection,
  onEdit,
  onStart,
  onCreate,
  onPractice,
  practiceStarting,
  onManageRules,
  act,
  previewRevision,
  onAction,
}: {
  state: WorkspaceState;
  selection: Selection;
  onEdit: (profile: Profile) => void;
  onStart: (profile: Profile) => Promise<void>;
  onCreate: () => void;
  onPractice: () => Promise<void>;
  practiceStarting: boolean;
  onManageRules: () => void;
  act: Act;
  previewRevision: number;
  onAction: () => void;
}) {
  const { profile, session, live, reserved, human, page, engine } = selection;
  const { execute, busy, pendingFor } = useClient();
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  const stopping = (sessionId: string) =>
    pendingFor((command) => command.type === "session.stop" && command.sessionId === sessionId);
  const controlPending = (sessionId: string) =>
    pendingFor((command) => controlPendingFor(command, sessionId));
  const [address, setAddress] = useState("");
  const [previewTick, setPreviewTick] = useState(0);
  const [previewReady, setPreviewReady] = useState(false);
  const [previewError, setPreviewError] = useState(false);
  const [manualText, setManualText] = useState("");
  const preview = useRef<HTMLDivElement>(null);
  const addressDraft = useRef(false);
  useEffect(() => {
    addressDraft.current = false;
  }, [page?.id, profile?.id]);
  useEffect(() => {
    if (!addressDraft.current) setAddress(page?.url ?? profile?.startUrl ?? "");
  }, [page?.url, page?.id, profile?.startUrl, profile?.id]);
  useEffect(() => {
    if (!live) return;
    const interval = setInterval(() => {
      if (!document.hidden) setPreviewTick((value) => value + 1);
    }, 1400);
    return () => clearInterval(interval);
  }, [live, session?.id]);
  useEffect(() => {
    const node = preview.current;
    if (!node || !session || !human) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let x = 0;
    let y = 0;
    function wheel(event: WheelEvent) {
      event.preventDefault();
      if (busy) return;
      const multiplier = event.deltaMode === 1 ? 24 : event.deltaMode === 2 ? 700 : 1;
      x += event.deltaX * multiplier;
      y += event.deltaY * multiplier;
      if (timer) return;
      timer = setTimeout(() => {
        void execute({
          type: "session.act",
          sessionId: session!.id,
          action: { type: "scroll", x: Math.round(x), y: Math.round(y) },
        }).then((result) => {
          if (result) {
            onAction();
          }
        });
        x = 0;
        y = 0;
        timer = undefined;
      }, 120);
    }
    node.addEventListener("wheel", wheel, { passive: false });
    return () => {
      node.removeEventListener("wheel", wheel);
      if (timer) clearTimeout(timer);
    };
  }, [session?.id, human, busy, execute]);
  function clickPreview(event: MouseEvent<HTMLImageElement>, button: "left" | "right" = "left") {
    if (!human || busy) return;
    event.preventDefault();
    const image = event.currentTarget;
    const bounds = image.getBoundingClientRect();
    const x = Math.round(
      ((event.clientX - bounds.left) / bounds.width) *
        (profile?.viewport.width ?? image.naturalWidth),
    );
    const y = Math.round(
      ((event.clientY - bounds.top) / bounds.height) *
        (profile?.viewport.height ?? image.naturalHeight),
    );
    void act({ type: "pointer", x, y, button });
  }
  useEffect(() => {
    setPreviewReady(false);
    setPreviewError(false);
  }, [session?.id]);
  useEffect(() => {
    setPreviewTick((value) => value + 1);
  }, [previewRevision]);
  return (
    <section className="browser-desk" aria-label="Browser viewer">
      <div className="desk-heading">
        <div className="desk-identity">
          <span className="identity-icon">
            <Globe2 size={19} />
          </span>
          <div>
            <h2>{profile?.name ?? (session ? "Quick session" : "Browser workspace")}</h2>
            <span>
              {engine?.name ?? "Choose an identity to begin"}
              {profile && (
                <>
                  {" "}
                  <span className="subtle-divider">/</span> {profile.mode}
                </>
              )}
            </span>
          </div>
        </div>
        <div className="button-row">
          {profile && (
            <button
              className="icon-button"
              aria-label="Edit selected profile"
              title={
                reserved ? "Stop the session before editing identity settings" : "Edit profile"
              }
              disabled={reserved || busy}
              onClick={() => onEdit(profile)}
            >
              <Settings2 size={17} />
            </button>
          )}
          {session && (live || session.cleanupPending) ? (
            <button
              className="button small secondary"
              onClick={() => void execute({ type: "session.stop", sessionId: session.id })}
              disabled={controlPending(session.id)}
              aria-label={stopping(session.id) ? "Stopping browser…" : undefined}
            >
              <Square size={12} />
              {stopping(session.id) ? "Stopping…" : session.cleanupPending ? "Retry stop" : "Stop"}
            </button>
          ) : (
            profile && (
              <button
                className="button small primary"
                onClick={() => void onStart(profile)}
                disabled={busy || reserved || !engine?.available}
                aria-label={starting(profile.id) ? "Starting browser…" : undefined}
              >
                <Play size={13} />
                {starting(profile.id) ? "Starting…" : "Start session"}
              </button>
            )
          )}
        </div>
      </div>
      {live && session ? (
        <>
          <div className="controller-bar">
            <span
              className={`controller-state ${human ? "human" : session.control === "attention" ? "attention" : ""}`}
            >
              {human ? <Hand size={14} /> : <MousePointer2 size={14} />}
              <strong>{controlLabel(session, "desk")}</strong>
            </span>
            <button
              className={`button small ${human ? "quiet" : "takeover"}`}
              onClick={() =>
                void execute(
                  { type: human ? "session.release" : "session.takeover", sessionId: session.id },
                  {
                    success: human
                      ? "Control released to agents."
                      : "You now control this session.",
                  },
                )
              }
              disabled={controlPending(session.id)}
            >
              {human ? "Release control" : "Take control"}
              {!human && <ArrowUpRight size={13} />}
            </button>
          </div>
          {session.attentionReason && (
            <div className="attention-banner">
              <span>{session.attentionReason}</span>
              <button
                className="text-button"
                disabled={controlPending(session.id)}
                onClick={() => void execute({ type: "session.resume", sessionId: session.id })}
              >
                Resume
              </button>
            </div>
          )}
          <div className="browser-tabs" aria-label="Browser tabs">
            {session.pages.map((item) => (
              <div
                key={item.id}
                className={`browser-tab ${item.id === session.activePageId ? "active" : ""}`}
              >
                <button
                  disabled={!human || busy}
                  onClick={() => void act({ type: "switchPage", pageId: item.id })}
                  title={item.url}
                  aria-pressed={item.id === session.activePageId}
                >
                  <Globe2 size={12} />
                  <span>{item.title || pageLabel(item.url) || "New tab"}</span>
                </button>
                <button
                  className="tab-close"
                  disabled={!human || busy}
                  aria-label={`Close ${item.title || "tab"}`}
                  onClick={() => void act({ type: "closePage", pageId: item.id })}
                >
                  <X size={12} />
                </button>
              </div>
            ))}
            <button
              className="icon-button new-tab"
              aria-label="Open new browser tab"
              disabled={!human || busy}
              onClick={() => void act({ type: "newPage", url: "about:blank" })}
            >
              <Plus size={15} />
            </button>
          </div>
          <form
            className="address-bar"
            onSubmit={(event) => {
              event.preventDefault();
              addressDraft.current = false;
              void act({ type: "navigate", url: address.trim() });
            }}
          >
            {(
              [
                { type: "back", label: "Go back", icon: ArrowLeft, size: 16 },
                { type: "forward", label: "Go forward", icon: ArrowRight, size: 16 },
                { type: "reload", label: "Reload page", icon: RotateCw, size: 14 },
              ] as const
            ).map(({ type, label, icon: Icon, size }) => (
              <button
                key={type}
                type="button"
                className="icon-button"
                aria-label={label}
                disabled={!human || busy}
                onClick={() => void act({ type })}
              >
                <Icon size={size} />
              </button>
            ))}
            <div className="address-input">
              <Globe2 size={13} />
              <input
                aria-label="Browser address"
                value={address}
                onChange={(event) => {
                  addressDraft.current = true;
                  setAddress(event.target.value);
                }}
                disabled={!human || busy}
                placeholder="Enter a URL"
                spellCheck={false}
                autoComplete="off"
              />
              <button
                type="submit"
                className="icon-button"
                aria-label="Navigate to address"
                disabled={!human || busy || !address.trim()}
              >
                <ArrowRight size={14} />
              </button>
            </div>
          </form>
          <InputPacing
            key={session.id}
            session={session}
            rules={state.settings.inputRules}
            execute={execute}
            busy={busy}
            onManageRules={onManageRules}
          />
          <div
            ref={preview}
            className={`preview-container ${human ? "has-control" : ""}`}
            aria-busy={!previewReady}
          >
            <div
              className="preview-frame"
              style={{
                aspectRatio: `${profile?.viewport.width ?? 1440} / ${profile?.viewport.height ?? 900}`,
              }}
            >
              <img
                className={previewError ? "preview-image is-unavailable" : "preview-image"}
                src={`/api/sessions/${encodeURIComponent(session.id)}/preview.jpg?t=${previewTick}`}
                alt={
                  human
                    ? `Interactive preview of ${page?.title || "browser page"}. Click to interact; use the keyboard controls below to enter text.`
                    : `Live preview of ${page?.title || "browser page"}`
                }
                draggable={false}
                onLoad={() => {
                  setPreviewReady(true);
                  setPreviewError(false);
                }}
                onError={() => setPreviewError(true)}
                onClick={(event) => clickPreview(event)}
                onContextMenu={(event) => clickPreview(event, "right")}
              />
              {(!previewReady || previewError) && (
                <div className="preview-message">
                  <Monitor size={27} />
                  <strong>
                    {previewError ? "Preview is temporarily unavailable" : "Opening live preview…"}
                  </strong>
                  <span>
                    {previewError
                      ? "The browser session remains listed. We’ll retry shortly."
                      : "The page will appear here when the browser is ready."}
                  </span>
                </div>
              )}
            </div>
          </div>
          {human && (
            <div className="manual-controls">
              <form
                className="manual-text"
                onSubmit={async (event) => {
                  event.preventDefault();
                  if (
                    manualText &&
                    (await act({ type: "type", selector: ":focus", text: manualText }))
                  )
                    setManualText("");
                }}
              >
                <input
                  aria-label="Text for focused browser element"
                  value={manualText}
                  onChange={(event) => setManualText(event.target.value)}
                  placeholder="Click a field in the page, then type here"
                  disabled={busy}
                />
                <button
                  type="submit"
                  className="button small secondary"
                  disabled={busy || !manualText}
                >
                  Send text
                </button>
              </form>
              <div className="manual-keys">
                <span>Keys</span>
                {["Tab", "Enter", "Escape", "Backspace"].map((key) => (
                  <button
                    key={key}
                    className="key-button"
                    disabled={busy}
                    onClick={() => void act({ type: "press", key })}
                  >
                    {key === "Escape" ? "Esc" : key === "Backspace" ? "Delete" : key}
                  </button>
                ))}
                <span className="manual-spacer" />
                <button
                  className="icon-button"
                  aria-label="Scroll page up"
                  disabled={busy}
                  onClick={() => void act({ type: "scroll", y: -500 })}
                >
                  <ArrowUp size={14} />
                </button>
                <button
                  className="icon-button"
                  aria-label="Scroll page down"
                  disabled={busy}
                  onClick={() => void act({ type: "scroll", y: 500 })}
                >
                  <ArrowDown size={14} />
                </button>
              </div>
            </div>
          )}
          <footer className="viewer-footer">
            <span>
              <span className="status-dot live" />
              Live browser <span className="subtle-divider">·</span>{" "}
              {profile?.viewport.width ?? "—"} × {profile?.viewport.height ?? "—"}
            </span>
            <div className="button-row">
              <button
                className="button small quiet"
                disabled={busy}
                onClick={() =>
                  void execute(
                    { type: "session.screenshot", sessionId: session.id },
                    { success: "Screenshot saved to Artifacts." },
                  )
                }
              >
                <Camera size={14} />
                Capture
              </button>
              <button
                className={`button small quiet ${session.recording ? "is-recording" : ""}`}
                title={
                  engine?.capabilities.some((item) => /record/i.test(item))
                    ? "Record this browser session"
                    : "This engine does not advertise recording support"
                }
                disabled={
                  busy ||
                  !human ||
                  (!session.recording && !engine?.capabilities.some((item) => /record/i.test(item)))
                }
                onClick={() =>
                  void execute(
                    {
                      type: "session.record",
                      sessionId: session.id,
                      enabled: !session.recording,
                    },
                    {
                      success: session.recording
                        ? "Recording saved to Artifacts."
                        : "Recording started.",
                    },
                  )
                }
              >
                <Circle size={11} fill={session.recording ? "currentColor" : "none"} />
                {session.recording ? "Stop recording" : "Record"}
              </button>
            </div>
          </footer>
        </>
      ) : (
        <DeskEmpty
          state={state}
          selection={selection}
          onStart={onStart}
          onCreate={onCreate}
          onPractice={onPractice}
          practiceStarting={practiceStarting}
        />
      )}
    </section>
  );
}

function DeskEmpty({
  state,
  selection,
  onStart,
  onCreate,
  onPractice,
  practiceStarting,
}: Pick<
  Parameters<typeof BrowserDesk>[0],
  "state" | "selection" | "onStart" | "onCreate" | "onPractice" | "practiceStarting"
>) {
  const { profile, session, reserved, engine } = selection;
  const { execute, busy, pendingFor } = useClient();
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  const stopping = (sessionId: string) =>
    pendingFor((command) => command.type === "session.stop" && command.sessionId === sessionId);
  const controlPending = (sessionId: string) =>
    pendingFor((command) => controlPendingFor(command, sessionId));
  return (
    <div className="desk-empty">
      <div className="empty-browser-mark">
        <Monitor size={40} strokeWidth={1.3} />
        <span className="empty-browser-line" />
      </div>
      <h2>
        {session?.cleanupPending
          ? "Browser cleanup needs another attempt"
          : session?.status === "crashed"
            ? "This browser stopped unexpectedly"
            : profile
              ? "Ready when you are"
              : "Start with a real browser"}
      </h2>
      <p>
        {session?.cleanupPending
          ? "This profile still reserves a session slot. Retry stopping it before reopening or changing the profile."
          : session?.status === "crashed"
            ? "Review Activity for details, then start a new session with this profile."
            : profile
              ? `Start ${profile.name} to see its page and coordinate work with your agents.`
              : "Keep identities organized, collect useful research and stay in control of what your agents do."}
      </p>
      <div className="button-row centered">
        {session?.cleanupPending ? (
          <button
            className="button primary"
            disabled={controlPending(session.id)}
            onClick={() => void execute({ type: "session.stop", sessionId: session.id })}
            aria-label={stopping(session.id) ? "Stopping browser…" : undefined}
          >
            <Square size={14} />
            {stopping(session.id) ? "Stopping…" : "Retry stop"}
          </button>
        ) : profile ? (
          <button
            className="button primary"
            disabled={busy || reserved || !engine?.available}
            onClick={() => void onStart(profile)}
            aria-label={starting(profile.id) ? "Starting browser…" : undefined}
          >
            <Play size={15} />
            {starting(profile.id) ? "Starting…" : "Start session"}
          </button>
        ) : (
          <button className="button primary" onClick={onCreate}>
            <Plus size={16} />
            Create your first profile
          </button>
        )}
        <button
          className="button secondary"
          onClick={() => void onPractice()}
          aria-label={practiceStarting ? "Starting practice browser…" : undefined}
          disabled={
            busy ||
            practiceStarting ||
            !state.engines.some((item) => item.id === "chromium" && item.available)
          }
        >
          {practiceStarting ? "Starting practice…" : "Try the practice workspace"}{" "}
          <ArrowUpRight size={14} />
        </button>
      </div>
      {profile && !engine?.available && (
        <p className="empty-error">
          {engine?.reason ?? "This engine is unavailable. Check Settings for its current status."}
        </p>
      )}
      <div className="empty-flow">
        <span>
          <Globe2 size={14} />
          Choose an identity
        </span>
        <ChevronRight size={12} />
        <span>
          <MousePointer2 size={14} />
          Work in the browser
        </span>
        <ChevronRight size={12} />
        <span>
          <Layers3 size={14} />
          Keep the evidence
        </span>
      </div>
    </div>
  );
}
