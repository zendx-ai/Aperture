import { PendingLabel } from "./pending-label";
import { controlLabel } from "./session-status";
import { useClient, controlPendingFor } from "./client";
import { occupied, pageLabel } from "./common";
import { engineSupportsDisplay } from "./engine-capabilities";
import { profileMenuTarget } from "./context-menu";
import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent } from "react";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpRight,
  Camera,
  Circle,
  Globe2,
  Hand,
  Monitor,
  MousePointer2,
  Pause,
  Play,
  Plus,
  RotateCw,
  Settings2,
  Square,
  X,
} from "lucide-react";
import type { Profile, WorkspaceState } from "../shared/types";
import { QuickSave } from "./quick-save";
import { ScreencastViewer } from "./screencast";
import { SessionAttention } from "./session-attention";
import { SessionDialog } from "./session-dialog";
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
  onSelectSession,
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
  onSelectSession: (id: string, profileId: string) => void;
}) {
  const { profile, session, live, reserved, human, page, engine } = selection;
  const challengeLabel = session?.challenge?.label || "Verification";
  const { execute, notify, pendingTarget, pendingFor, connectionError, refresh, profileLabels } =
    useClient();
  const profileLabel = profile ? (profileLabels.get(profile.id)?.title ?? profile.name) : undefined;
  const atCapacity =
    !!state.capacity?.unavailable ||
    (state.settings.maxSessions > 0 &&
      state.sessions.filter(occupied).length >= state.settings.maxSessions);
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  const stopping = (sessionId: string) =>
    pendingFor((command) => command.type === "session.stop" && command.sessionId === sessionId);
  const controlPending = (sessionId: string) =>
    pendingFor((command) => controlPendingFor(command, sessionId));
  const [address, setAddress] = useState("");
  const [previewTick, setPreviewTick] = useState(0);
  const [previewPaused, setPreviewPaused] = useState(false);
  const [imageRevision, setImageRevision] = useState<number | null>(null);
  const previewReady = imageRevision !== null && imageRevision === (page?.revision ?? 0);
  const [previewError, setPreviewError] = useState(false);
  const [manualText, setManualText] = useState("");
  const documentKey = JSON.stringify([
    session?.id,
    session?.generation,
    page?.id,
    page?.documentRevision,
  ]);
  const [reopening, setReopening] = useState(false);
  const [reopenDisplay, setReopenDisplay] = useState<"window" | "background">("window");
  const runControlsSession = state.runs.some(
    (run) =>
      run.sessionId === session?.id &&
      !["completed", "failed", "cancelled", "uncertain"].includes(run.status),
  );
  const preview = useRef<HTMLDivElement>(null);
  const addressDraft = useRef(false);
  useLayoutEffect(() => {
    addressDraft.current = false;
    setManualText("");
    setImageRevision(null);
    setPreviewError(false);
  }, [documentKey, profile?.id]);
  useLayoutEffect(() => {
    if (!addressDraft.current) setAddress(page?.url ?? profile?.startUrl ?? "");
  }, [documentKey, page?.url, profile?.startUrl, profile?.id]);
  const useScreencast = live && session?.engine === "fingerprint" && human;
  useEffect(() => {
    if (!live || previewPaused || session?.control === "external" || useScreencast) return;
    const interval = setInterval(() => {
      if (!document.hidden) setPreviewTick((value) => value + 1);
    }, 1400);
    return () => clearInterval(interval);
  }, [live, previewPaused, session?.id, session?.control, useScreencast]);
  const busyRef = useRef(busy);
  busyRef.current = busy;
  const executeRef = useRef(execute);
  executeRef.current = execute;
  const onActionRef = useRef(onAction);
  onActionRef.current = onAction;
  useEffect(() => {
    const node = preview.current;
    if (
      !node ||
      !session ||
      !page ||
      !human ||
      !previewReady ||
      previewPaused ||
      previewError ||
      useScreencast
    )
      return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let x = 0;
    let y = 0;
    const sessionId = session.id;
    const expectedTarget = {
      generation: session.generation,
      pageId: page.id,
      revision: page.revision ?? 0,
    };
    function flush() {
      timer = undefined;
      if (busyRef.current || (Math.round(x) === 0 && Math.round(y) === 0)) {
        if (busyRef.current && (x !== 0 || y !== 0)) {
          timer = setTimeout(flush, 120);
        }
        return;
      }
      const dx = Math.round(x);
      const dy = Math.round(y);
      x = 0;
      y = 0;
      void executeRef
        .current({
          type: "session.act",
          sessionId,
          expectedTarget,
          action: { type: "scroll", x: dx, y: dy },
        })
        .then((result) => {
          if (result) {
            onActionRef.current();
          }
        });
    }
    function wheel(event: WheelEvent) {
      event.preventDefault();
      const multiplier = event.deltaMode === 1 ? 24 : event.deltaMode === 2 ? 700 : 1;
      x += event.deltaX * multiplier;
      y += event.deltaY * multiplier;
      if (timer) clearTimeout(timer);
      timer = setTimeout(flush, 120);
    }
    node.addEventListener("wheel", wheel, { passive: false });
    return () => {
      node.removeEventListener("wheel", wheel);
      if (timer) clearTimeout(timer);
    };
  }, [
    documentKey,
    page?.revision,
    previewReady,
    human,
    previewPaused,
    previewError,
    useScreencast,
  ]);
  function clickPreview(event: MouseEvent<HTMLImageElement>, button: "left" | "right" = "left") {
    if (!human || busy || !previewReady || previewError || !page) return;
    event.preventDefault();
    const image = event.currentTarget;
    const bounds = image.getBoundingClientRect();
    const x = Math.round(
      ((event.clientX - bounds.left) / bounds.width) *
        (session?.geometry?.observed.innerWidth || image.naturalWidth),
    );
    const y = Math.round(
      ((event.clientY - bounds.top) / bounds.height) *
        (session?.geometry?.observed.innerHeight || image.naturalHeight),
    );
    void act({ type: "pointer", x, y, button });
  }
  useEffect(() => {
    setPreviewPaused(false);
    setReopening(false);
  }, [session?.id, session?.generation]);
  function togglePreview() {
    setImageRevision(null);
    setPreviewError(false);
    setPreviewPaused(!previewPaused);
    if (previewPaused) setPreviewTick((tick) => tick + 1);
  }
  const previewAction = previewPaused ? "Resume preview" : "Pause preview";
  useEffect(() => {
    setPreviewTick((value) => value + 1);
  }, [previewRevision]);
  return (
    <section
      className="browser-desk"
      aria-label="Browser viewer"
      data-menu-scope={live ? "Browser viewer" : undefined}
      data-menu-owner={
        session && [session.id, session.generation, page?.id, page?.revision].join("/")
      }
    >
      {(profile || session) && (
        <div className="desk-heading">
          <div className="desk-identity" {...profileMenuTarget(state, profile?.id).attributes}>
            <span className="identity-icon">
              <Globe2 size={19} />
            </span>
            <div>
              <h2 title={profileLabel}>
                {profileLabel ?? (session ? "Quick session" : "Browser workspace")}
              </h2>
              <span>
                {engine?.name ?? "Choose an identity to begin"}
                {profile && (
                  <>
                    {" "}
                    <span className="subtle-divider">/</span>{" "}
                    {profile.disposable ? "Quick session" : "Saved profile"}
                  </>
                )}
              </span>
            </div>
          </div>
          <div className="button-row">
            {live &&
              session &&
              engineSupportsDisplay(state.engines, session.engine, "headless") && (
                <button
                  className="button small secondary"
                  data-menu-action={
                    session.display === "headless" ? "Reopen in a window" : "Show window"
                  }
                  disabled={busy || (session.display === "headless" && runControlsSession)}
                  title={
                    session.display === "headless" && runControlsSession
                      ? "Finish the Run before reopening its browser"
                      : undefined
                  }
                  onClick={() =>
                    session.display === "headless"
                      ? setReopening(true)
                      : void execute({ type: "session.show", sessionId: session.id })
                  }
                >
                  <Monitor size={14} />
                  {session.display === "headless" ? "Reopen in a window" : "Show window"}
                </button>
              )}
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
                aria-description={profileLabel}
                title={
                  profile?.disposable
                    ? "Stopping deletes this Quick session’s browser data."
                    : "Stop session"
                }
                disabled={
                  controlPending(session.id) ||
                  pendingFor(
                    (command) =>
                      command.type === "profile.keep" && command.profileId === session.profileId,
                  )
                }
                aria-label={stopping(session.id) ? "Stopping browser…" : undefined}
              >
                <Square size={12} />
                <PendingLabel
                  type="session.stop"
                  target={{ sessionId: session?.id, profileId: profile?.id }}
                >
                  {stopping(session.id)
                    ? "Stopping…"
                    : session.cleanupPending
                      ? "Retry stop"
                      : "Stop"}
                </PendingLabel>
              </button>
            ) : (
              profile && (
                <button
                  className="button small primary"
                  onClick={() => void onStart(profile)}
                  aria-description={profileLabel}
                  disabled={
                    busy || reserved || !engine?.available || atCapacity || !!connectionError
                  }
                  aria-label={starting(profile.id) ? "Starting browser…" : undefined}
                >
                  <Play size={13} />
                  <PendingLabel
                    type="session.start"
                    target={{ sessionId: session?.id, profileId: profile?.id }}
                  >
                    {starting(profile.id) ? "Starting…" : "Start session"}
                  </PendingLabel>
                </button>
              )
            )}
          </div>
        </div>
      )}
      {live && session ? (
        <>
          {reopening && (
            <div className="attention-banner" role="group" aria-label="Confirm browser reopen">
              <p>
                Reopen this session? Open pages and unsaved form input may be lost. The same profile
                and website data will be kept, and you will have control.
              </p>
              <label className="field">
                Display after reopen
                <select
                  value={reopenDisplay}
                  disabled={busy}
                  onChange={(event) => {
                    const value = event.target.value;
                    if (value === "window" || value === "background") setReopenDisplay(value);
                  }}
                >
                  <option value="window">Window</option>
                  <option value="background">Background window</option>
                </select>
              </label>
              {reopenDisplay === "background" && (
                <p className="field-help">Page-created popups may bring Chrome forward.</p>
              )}
              <div className="button-row">
                <button
                  className="button small secondary"
                  disabled={busy}
                  onClick={() => setReopening(false)}
                >
                  Cancel
                </button>
                <button
                  className="button small primary"
                  disabled={busy || runControlsSession}
                  onClick={async () => {
                    const result = await execute({
                      type: "session.reopen",
                      sessionId: session.id,
                      display: reopenDisplay,
                    });
                    if (result?.data.session) {
                      setReopening(false);
                      onSelectSession(result.data.session.id, result.data.session.profileId);
                    }
                  }}
                >
                  <PendingLabel type="session.reopen" target={{ sessionId: session.id }}>
                    Reopen browser
                  </PendingLabel>
                </button>
              </div>
            </div>
          )}
          {session.display === "background" && (
            <p className="field-help">
              Background windows stay behind your work. Page-created popups may bring Chrome
              forward.
            </p>
          )}
          <div className="controller-bar">
            <div className="controller-summary">
              <span
                className={`controller-state ${human ? "human" : session.control === "attention" ? "attention" : ""}`}
              >
                {human ? <Hand size={14} /> : <MousePointer2 size={14} />}
                <strong>{controlLabel(session, "desk")}</strong>
              </span>
              {session.challenge && (
                <span
                  className={`challenge-state ${session.challenge.phase}`}
                  role="status"
                  title={session.challenge.detail || "Built-in challenge solver"}
                >
                  {session.challenge.phase === "solved"
                    ? `${challengeLabel} solved`
                    : session.challenge.phase === "unresolved"
                      ? `${challengeLabel} unresolved`
                      : session.challenge.phase === "solving"
                        ? `Solving ${challengeLabel}`
                        : `${challengeLabel} detected`}
                </span>
              )}
            </div>
            {(human ||
              !state.runs.some(
                (run) => run.sessionId === session.id && run.status === "waiting-human",
              )) && (
              <button
                className={`button small ${human ? "quiet" : "takeover"}`}
                title={
                  human
                    ? "Make this session available to agents"
                    : "Return control to you and stop agent input"
                }
                onClick={() => {
                  void execute({
                    type: human ? "session.release" : "session.takeover",
                    sessionId: session.id,
                  }).then((result) => {
                    if (!result) return;
                    const control = result.data.session?.control;
                    notify(
                      control === "attention"
                        ? "External control ended. Inspect the session before resuming."
                        : control === "human"
                          ? "You now control this session."
                          : "Control released to agents.",
                    );
                  });
                }}
                disabled={controlPending(session.id)}
              >
                <PendingLabel
                  type={human ? "session.release" : "session.takeover"}
                  target={{ sessionId: session.id }}
                >
                  {human ? "Release to agents" : "Take control"}
                </PendingLabel>
                {!human && <ArrowUpRight size={13} />}
              </button>
            )}
          </div>
          {session.control === "external" && (
            <div className="attention-banner" role="group" aria-label="External control">
              <strong>External control</strong>
              <p>
                {session.external?.owner ?? session.owner ?? "External client"} ·{" "}
                {session.external?.connected ? "Connected" : "Waiting for connection"}
              </p>
              <p className="field-help">
                Mediated browser commands are paused. Detaching requires inspection before work
                resumes.
              </p>
              {session.external?.attentionReason && (
                <p>Previous attention: {session.external.attentionReason}</p>
              )}
              <button
                className="button small secondary"
                disabled={busy}
                onClick={() => void execute({ type: "session.detach", sessionId: session.id })}
              >
                <PendingLabel type="session.detach" target={{ sessionId: session.id }}>
                  Detach
                </PendingLabel>
              </button>
            </div>
          )}
          {session.dialog && session.control !== "external" && (
            <SessionDialog
              key={session.dialog.dialogId}
              sessionId={session.id}
              dialog={session.dialog}
            />
          )}
          {!session.dialog &&
            (session.attentionReason ||
              session.agentResumeAvailable ||
              state.runs.some(
                (run) => run.sessionId === session.id && run.status === "waiting-human",
              )) && (
              <SessionAttention key={`attention-${session.id}`} session={session} state={state} />
            )}
          {profile?.disposable && <QuickSave key={profile.id} profile={profile} />}
          {session.control !== "external" && (
            <>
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
                className={`preview-container ${human && !previewPaused ? "has-control" : ""}`}
                aria-busy={!previewPaused && !useScreencast && !previewReady}
              >
                {previewPaused ? (
                  <div className="preview-paused">
                    <Pause size={22} />
                    <strong>Preview paused</strong>
                    <span>The browser is still running.</span>
                    <button
                      type="button"
                      className="button secondary small"
                      onClick={togglePreview}
                    >
                      <Play size={14} /> Resume preview
                    </button>
                  </div>
                ) : useScreencast && session ? (
                  <ScreencastViewer key={documentKey} session={session} onNotify={notify} />
                ) : (
                  <div
                    className="preview-frame"
                    style={{
                      aspectRatio: `${session.geometry?.observed.innerWidth || profile?.viewport.width || 1440} / ${session.geometry?.observed.innerHeight || profile?.viewport.height || 900}`,
                    }}
                  >
                    <img
                      key={documentKey}
                      className={
                        !previewReady || previewError
                          ? "preview-image is-unavailable"
                          : "preview-image"
                      }
                      src={
                        page
                          ? `/api/sessions/${encodeURIComponent(session.id)}/preview.jpg?overview=1&t=${previewTick}&page=${encodeURIComponent(page.id)}&rev=${page.revision ?? 0}&generation=${session.generation}`
                          : undefined
                      }
                      alt={
                        human
                          ? `Interactive preview of ${page?.title || "browser page"}. Click to interact; use the keyboard controls below to enter text.`
                          : `Live preview of ${page?.title || "browser page"}`
                      }
                      draggable={false}
                      onLoad={() => {
                        setImageRevision(page?.revision ?? 0);
                        setPreviewError(false);
                      }}
                      onError={() => {
                        setPreviewError(true);
                        void refresh();
                      }}
                      onClick={(event) => clickPreview(event)}
                      onContextMenu={(event) => clickPreview(event, "right")}
                    />
                    {(!previewReady || previewError) && (
                      <div className="preview-message">
                        <Monitor size={27} />
                        <strong>
                          {previewError
                            ? "Preview is temporarily unavailable"
                            : imageRevision === null
                              ? "Opening live preview…"
                              : "Updating preview…"}
                        </strong>
                        <span>
                          {previewError
                            ? "The browser session remains listed. We’ll retry shortly."
                            : "The page will appear here when the browser is ready."}
                        </span>
                      </div>
                    )}
                  </div>
                )}
              </div>
              {human && !previewPaused && (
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
                      <PendingLabel type="session.act" target={{ sessionId: session.id }}>
                        Send text
                      </PendingLabel>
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
                  {session.geometry?.observed.innerWidth ?? profile?.viewport.width ?? "—"} ×{" "}
                  {session.geometry?.observed.innerHeight ?? profile?.viewport.height ?? "—"}
                  {session.geometry && !session.geometry.verified && " · Viewport unverified"}
                </span>
                <div className="button-row">
                  <button
                    type="button"
                    className="icon-button"
                    data-menu-action={previewAction}
                    title={previewAction}
                    aria-label={previewAction}
                    onClick={togglePreview}
                  >
                    {previewPaused ? <Play size={14} /> : <Pause size={14} />}
                  </button>
                  <button
                    className="button small quiet"
                    data-menu-action="Capture screenshot"
                    disabled={busy}
                    onClick={() =>
                      void execute(
                        { type: "session.screenshot", sessionId: session.id },
                        { success: "Screenshot saved to Artifacts." },
                      )
                    }
                  >
                    <Camera size={14} />
                    <PendingLabel type="session.screenshot" target={{ sessionId: session.id }}>
                      Capture
                    </PendingLabel>
                  </button>
                  <button
                    className={`button small quiet ${session.recording ? "is-recording" : ""}`}
                    data-menu-action={session.recording ? "Stop recording" : "Start recording"}
                    title={
                      engine?.capabilities.some((item) => /record/i.test(item))
                        ? "Record this browser session"
                        : "This engine does not advertise recording support"
                    }
                    disabled={
                      busy ||
                      !human ||
                      (!session.recording &&
                        !engine?.capabilities.some((item) => /record/i.test(item)))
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
          )}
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
  const { execute, pendingTarget, pendingFor, connectionError, profileLabels } = useClient();
  const profileLabel = profile ? (profileLabels.get(profile.id)?.title ?? profile.name) : undefined;
  const atCapacity =
    !!state.capacity?.unavailable ||
    (state.settings.maxSessions > 0 &&
      state.sessions.filter(occupied).length >= state.settings.maxSessions);
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  const stopping = (sessionId: string) =>
    pendingFor((command) => command.type === "session.stop" && command.sessionId === sessionId);
  const controlPending = (sessionId: string) =>
    pendingFor((command) => controlPendingFor(command, sessionId));
  // Session events can report cleanup before the Stop response arrives.
  // Keep progress on the original button until we know a retry is needed.
  if (session?.cleanupPending && stopping(session.id)) {
    return (
      <div className="desk-empty" role="status">
        <Monitor size={40} strokeWidth={1.3} />
        <h2>Closing the browser</h2>
        <p>Waiting for the session to finish cleanup.</p>
      </div>
    );
  }
  return (
    <div className="desk-empty">
      {session?.cleanupPending || session?.status === "crashed" ? (
        <Monitor size={40} strokeWidth={1.3} />
      ) : (
        <BrowserIllustration />
      )}
      <h2>
        {session?.cleanupPending
          ? "Browser cleanup needs another attempt"
          : session?.status === "crashed"
            ? "This browser stopped unexpectedly"
            : profile
              ? "Ready to browse"
              : "Set up your browser"}
      </h2>
      <p>
        {session?.cleanupPending
          ? "This profile still reserves a session slot. Retry stopping it before reopening or changing the profile."
          : session?.status === "crashed"
            ? "Review Activity for details, then start a new session with this profile."
            : profile
              ? `Start ${profileLabel} to open its browser and resume work.`
              : "A profile keeps sign-ins and settings on this device. Try collecting five sample articles in the local practice workspace."}
      </p>
      {session?.failureReason && <p className="empty-error">{session.failureReason}</p>}
      <div className="button-row centered">
        {session?.cleanupPending ? (
          <button
            className="button primary"
            disabled={controlPending(session.id)}
            onClick={() => void execute({ type: "session.stop", sessionId: session.id })}
          >
            <Square size={14} />
            Retry stop
          </button>
        ) : profile ? (
          <button
            className="button primary"
            disabled={busy || reserved || !engine?.available || atCapacity || !!connectionError}
            onClick={() => void onStart(profile)}
            aria-label={starting(profile.id) ? "Starting browser…" : undefined}
          >
            <Play size={15} />
            <PendingLabel
              type="session.start"
              target={{ sessionId: session?.id, profileId: profile?.id }}
            >
              {starting(profile.id) ? "Starting…" : "Start session"}
            </PendingLabel>
            <span className="profile-action-target" aria-hidden="true" title={profileLabel}>
              · {profileLabel}
            </span>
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
            practiceStarting ||
            atCapacity ||
            !!connectionError ||
            !state.engines.some((item) => item.id === "chromium" && item.available)
          }
        >
          {practiceStarting ? "Starting practice…" : "Try the practice workspace"}
        </button>
      </div>
      {profile && !engine?.available && (
        <p className="empty-error">
          {engine?.reason ?? "This engine is unavailable. Check Settings for its current status."}
        </p>
      )}
    </div>
  );
}

function BrowserIllustration() {
  return (
    <svg
      className="browser-illustration"
      viewBox="0 0 448 208"
      aria-hidden="true"
      fill="none"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <defs>
        <pattern id="grid" width="12" height="12" patternUnits="userSpaceOnUse">
          <circle cx="2" cy="2" r="0.95" fill="var(--blueprint-grid)" />
        </pattern>
        <radialGradient id="drawing-field">
          <stop offset="0.5" stopColor="var(--surface)" />
          <stop offset="1" stopColor="var(--surface)" stopOpacity="0" />
        </radialGradient>
        <mask id="drawing-mask">
          <rect width="448" height="208" fill="url(#drawing-field)" />
        </mask>
        <linearGradient id="pane" x2="0.85" y2="1">
          <stop stopColor="var(--surface)" />
          <stop offset="1" stopColor="var(--illustration-sky)" />
        </linearGradient>
        <linearGradient id="trace" x2="0.8" y2="1">
          <stop stopColor="var(--illustration-far)" />
          <stop offset="0.46" stopColor="var(--illustration-mid)" />
          <stop offset="1" stopColor="var(--illustration-near)" />
        </linearGradient>
      </defs>
      <rect width="448" height="208" fill="url(#grid)" mask="url(#drawing-mask)" />
      <g stroke="var(--illustration-line)">
        <path d="M75 41h299M76 177h297M127 12v181M321 12v181" strokeDasharray="3 5" />
        <path
          d="M122 41h10m-5-5v10m189 131h10m-5-5v10M53 119h8m-4-4v8m314-67h8m-4-4v8"
          stroke="var(--illustration-outline)"
        />
        <path d="M148 95H103L84 76H40m91 54h-20l-16 16H76M302 85h38l17-17h11m-79 51h55l16 16h52" />
        <circle cx="41" cy="76" r="3" fill="var(--surface)" />
        <circle cx="76" cy="146" r="3" fill="var(--surface)" />
        <circle cx="368" cy="68" r="3" fill="var(--surface)" />
        <circle cx="412" cy="135" r="3" fill="var(--surface)" />
      </g>
      <rect
        x="161"
        y="23"
        width="155"
        height="116"
        rx="10"
        stroke="var(--illustration-far)"
        fill="var(--accent-hover)"
        fillOpacity=".56"
      />
      <rect
        x="147"
        y="36"
        width="155"
        height="116"
        rx="10"
        stroke="var(--illustration-outline)"
        fill="var(--accent-soft)"
      />
      <rect x="133" y="58" width="156" height="117" rx="11" fill="var(--blueprint-glow)" />
      <rect
        x="133"
        y="49"
        width="155"
        height="117"
        rx="10"
        stroke="url(#trace)"
        fill="url(#pane)"
        strokeWidth="1.6"
      />
      <path d="M133 69h155" stroke="var(--illustration-line)" />
      <path d="M145 59h.1m7 0h.1m7 0h.1" stroke="var(--illustration-outline)" strokeWidth="3.3" />
      <path d="M244 59h30" stroke="var(--illustration-line)" strokeWidth="3" />
      <path
        d="M176 94v-9h9m51 0h9v9m0 46v9h-9m-51 0h-9v-9"
        stroke="var(--illustration-outline)"
        strokeWidth="1.7"
      />
      <g stroke="url(#trace)" strokeWidth="2.45">
        <path d="M188 111a23 23 0 0 1 43-6" />
        <path d="M194 96c9-8 22-9 31-2" />
        <path d="M188 118c0 3-.8 5-1.6 7" />
        <path d="M192 132c3-5 2-13 3-18 2-14 21-18 29-5 3 6 .5 11 3 18" />
        <path d="M230 111c2 4 0 9 2 12" />
        <path d="M200 119c0 5-1 13-4 17" />
        <path d="M201 113c3-10 18-8 18 4 0 8 2 15 4 18" />
        <path d="M202 140c5-9 4-16 5-23 0-5 6-5 6 0 0 7 0 14 4 22" />
        <path d="M210 130c0 4 0 8 2 12" />
      </g>
      <path d="M171 120h79" stroke="var(--illustration-mid)" strokeOpacity=".4" />
      <g stroke="var(--illustration-outline)" fill="var(--surface)">
        <rect x="65" y="60" width="37" height="32" rx="6" />
        <rect x="345" y="110" width="40" height="40" rx="8" />
      </g>
      <path
        d="m75 71 5 5-5 5m9 0h8m263 44 10-5 10 5-10 5-10-5m0 5 10 5 10-5m-20 5 10 5 10-5"
        stroke="var(--accent)"
        strokeWidth="1.9"
      />
      <path
        d="m267 140 8 33 7-10 10 13 7-5-10-13 12-3Z"
        stroke="var(--surface)"
        strokeWidth="2.5"
        fill="var(--primary)"
      />
    </svg>
  );
}
