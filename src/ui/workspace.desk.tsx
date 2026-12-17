import { PendingLabel } from "./pending-label";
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
  Circle,
  Globe2,
  Hand,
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
  const { execute, notify, pendingTarget, pendingFor } = useClient();
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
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
  const [reopening, setReopening] = useState(false);
  const [reopenDisplay, setReopenDisplay] = useState<"window" | "background">("window");
  const runControlsSession = state.runs.some(
    (run) =>
      run.sessionId === session?.id &&
      !["completed", "failed", "cancelled", "uncertain"].includes(run.status),
  );
  const preview = useRef<HTMLDivElement>(null);
  const addressDraft = useRef(false);
  useEffect(() => {
    addressDraft.current = false;
  }, [page?.id, profile?.id]);
  useEffect(() => {
    if (!addressDraft.current) setAddress(page?.url ?? profile?.startUrl ?? "");
  }, [page?.url, page?.id, profile?.startUrl, profile?.id]);
  const useScreencast = live && session?.engine === "fingerprint" && human;
  useEffect(() => {
    if (!live || session?.control === "external" || useScreencast) return;
    const interval = setInterval(() => {
      if (!document.hidden) setPreviewTick((value) => value + 1);
    }, 1400);
    return () => clearInterval(interval);
  }, [live, session?.id, session?.control, useScreencast]);
  const busyRef = useRef(busy);
  busyRef.current = busy;
  const executeRef = useRef(execute);
  executeRef.current = execute;
  const onActionRef = useRef(onAction);
  onActionRef.current = onAction;
  useEffect(() => {
    const node = preview.current;
    if (!node || !session || !human) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let x = 0;
    let y = 0;
    const sessionId = session.id;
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
  }, [session?.id, human]);
  function clickPreview(event: MouseEvent<HTMLImageElement>, button: "left" | "right" = "left") {
    if (!human || busy) return;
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
    setPreviewReady(false);
    setPreviewError(false);
    setReopening(false);
  }, [session?.id]);
  useEffect(() => {
    setPreviewTick((value) => value + 1);
  }, [previewRevision]);
  return (
    <section className="browser-desk" aria-label="Browser viewer">
      {(profile || session) && (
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
                    <span className="subtle-divider">/</span>{" "}
                    {profile.disposable ? "Quick session" : "Saved profile"}
                  </>
                )}
              </span>
            </div>
          </div>
          <div className="button-row">
            {live && session && session.engine !== "fingerprint" && (
              <button
                className="button small secondary"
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
                  disabled={busy || reserved || !engine?.available}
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
            <span
              className={`controller-state ${human ? "human" : session.control === "attention" ? "attention" : ""}`}
            >
              {human ? <Hand size={14} /> : <MousePointer2 size={14} />}
              <strong>{controlLabel(session, "desk")}</strong>
            </span>
            {(human ||
              !state.runs.some(
                (run) => run.sessionId === session.id && run.status === "waiting-human",
              )) && (
              <button
                className={`button small ${human ? "quiet" : "takeover"}`}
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
                  {human ? "Release control" : "Take control"}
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
                className={`preview-container ${human ? "has-control" : ""}`}
                aria-busy={!useScreencast && !previewReady}
              >
                {useScreencast && session ? (
                  <ScreencastViewer session={session} onNotify={notify} />
                ) : (
                  <div
                    className="preview-frame"
                    style={{
                      aspectRatio: `${session.geometry?.observed.innerWidth || profile?.viewport.width || 1440} / ${session.geometry?.observed.innerHeight || profile?.viewport.height || 900}`,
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
                          {previewError
                            ? "Preview is temporarily unavailable"
                            : "Opening live preview…"}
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
                    <PendingLabel type="session.screenshot" target={{ sessionId: session.id }}>
                      Capture
                    </PendingLabel>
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
  const { execute, pendingTarget, pendingFor } = useClient();
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  const stopping = (sessionId: string) =>
    pendingFor((command) => command.type === "session.stop" && command.sessionId === sessionId);
  const controlPending = (sessionId: string) =>
    pendingFor((command) => controlPendingFor(command, sessionId));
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
              ? `Start ${profile.name} to open its browser and resume work.`
              : "A profile keeps your sign-ins and browser settings on this device. For a temporary browser, use Quick session."}
      </p>
      {session?.failureReason && <p className="empty-error">{session.failureReason}</p>}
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
            <PendingLabel
              type="session.start"
              target={{ sessionId: session?.id, profileId: profile?.id }}
            >
              {starting(profile.id) ? "Starting…" : "Start session"}
            </PendingLabel>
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
    </div>
  );
}

function BrowserIllustration() {
  return (
    <svg className="browser-illustration" viewBox="0 0 300 178" aria-hidden="true" fill="none">
      <path
        d="M12 149h276M32 157h47m140 0h46"
        stroke="var(--illustration-line)"
        strokeLinecap="round"
      />
      <rect
        x="64"
        y="12"
        width="188"
        height="123"
        rx="12"
        fill="var(--accent-hover)"
        stroke="var(--illustration-line)"
        transform="rotate(6 158 74)"
      />
      <rect
        x="48"
        y="28"
        width="198"
        height="122"
        rx="11"
        fill="var(--surface)"
        stroke="var(--illustration-outline)"
      />
      <path d="M49 51h196" stroke="var(--illustration-line)" />
      <path
        d="M62 40h1m8 0h1m8 0h1"
        stroke="var(--illustration-mid)"
        strokeLinecap="round"
        style={{ strokeWidth: 4 }}
      />
      <rect x="98" y="37" width="114" height="6" rx="3" fill="var(--surface-inset)" />
      <rect x="57" y="60" width="180" height="81" rx="5" fill="var(--illustration-sky)" />
      <circle cx="185" cy="85" r="15" fill="var(--illustration-sun)" />
      <path
        d="M57 124 102 83q5-5 10 0l38 32 19-16q5-5 10 0l50 42H62q-5 0-5-5Z"
        fill="var(--illustration-far)"
      />
      <path d="M57 111q28-16 70 7t110-15v33q0 5-5 5H62q-5 0-5-5Z" fill="var(--illustration-mid)" />
      <path d="M75 141q54-2 86-19t76-4v18q0 5-5 5Z" fill="var(--illustration-near)" />
      <circle cx="54" cy="103" r="25" fill="var(--surface)" stroke="var(--illustration-outline)" />
      <circle cx="54" cy="97" r="7" fill="var(--illustration-mid)" />
      <path d="M40 116c0-14 28-14 28 0a19 19 0 0 1-28 0Z" fill="var(--illustration-mid)" />
      <path
        d="m209 116 10 43 9-12 12 16 8-6-12-16 15-3Z"
        stroke="var(--surface)"
        strokeLinejoin="round"
        style={{ strokeWidth: 3 }}
        fill="var(--illustration-outline)"
      />
      <path
        d="M22 51h12m-6-6v12m238 24h14m-7-7v14"
        stroke="var(--illustration-mid)"
        strokeLinecap="round"
      />
    </svg>
  );
}
