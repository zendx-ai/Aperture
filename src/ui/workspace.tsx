import { useEffect, useRef, useState, type FormEvent, type MouseEvent } from "react";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpRight,
  Camera,
  Check,
  ChevronRight,
  Circle,
  Copy,
  Globe2,
  Hand,
  Layers3,
  LockKeyhole,
  Monitor,
  MousePointer2,
  Play,
  Plus,
  RotateCw,
  Search,
  Settings2,
  ShieldCheck,
  Square,
  Trash2,
  X,
} from "lucide-react";
import type {
  BrowserAction,
  Collection,
  ElementReference,
  Observation,
  Profile,
  Verification,
  WorkspaceState,
} from "../shared/types";
import type { Execute, Notify } from "./app";

interface Props {
  state: WorkspaceState;
  selectedProfileId: string | null;
  selectedSessionId: string | null;
  onSelectProfile: (id: string) => void;
  onSelectSession: (id: string, profileId: string) => void;
  onEdit: (profile: Profile) => void;
  onDelete: (profile: Profile) => void;
  onCreate: () => void;
  onStart: (profile: Profile) => Promise<void>;
  onPractice: () => Promise<void>;
  execute: Execute;
  notify: Notify;
  busy: boolean;
}

function bytes(value: number) {
  return value < 1024
    ? `${value} B`
    : value < 1024 * 1024
      ? `${(value / 1024).toFixed(1)} KB`
      : `${(value / (1024 * 1024)).toFixed(1)} MB`;
}
function time(value: string) {
  return new Date(value).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}
function pageLabel(url: string) {
  try {
    return new URL(url).hostname || url;
  } catch {
    return url;
  }
}

export function Workspace({
  state,
  selectedProfileId,
  selectedSessionId,
  onSelectProfile,
  onSelectSession,
  onEdit,
  onDelete,
  onCreate,
  onStart,
  onPractice,
  execute,
  notify,
  busy,
}: Props) {
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("all");
  const [inspector, setInspector] = useState<"details" | "inspect" | "collect" | "write">(
    "details",
  );
  const [address, setAddress] = useState("");
  const [previewTick, setPreviewTick] = useState(0);
  const [previewReady, setPreviewReady] = useState(false);
  const [previewError, setPreviewError] = useState(false);
  const [observation, setObservation] = useState<Observation | null>(null);
  const [observationStale, setObservationStale] = useState(false);
  const [target, setTarget] = useState<ElementReference | null>(null);
  const [actionKind, setActionKind] = useState<"click" | "fill" | "type" | "press" | "upload">(
    "click",
  );
  const [actionSelector, setActionSelector] = useState("");
  const [actionText, setActionText] = useState("");
  const [actionKey, setActionKey] = useState("Enter");
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [manualText, setManualText] = useState("");
  const [collectSelector, setCollectSelector] = useState("article");
  const [collectName, setCollectName] = useState("");
  const [collectQuery, setCollectQuery] = useState("");
  const [collectLimit, setCollectLimit] = useState(50);
  const [appendId, setAppendId] = useState("");
  const [expectedCount, setExpectedCount] = useState("");
  const [lastCollection, setLastCollection] = useState<Collection | null>(null);
  const [proposalTitle, setProposalTitle] = useState("");
  const [proposalSelector, setProposalSelector] = useState("");
  const [verifySelector, setVerifySelector] = useState("");
  const [verifyText, setVerifyText] = useState("");
  const [verifyUrl, setVerifyUrl] = useState("");
  const [proposalError, setProposalError] = useState("");
  const proposalRequest = useRef<{ command: string; id: string } | null>(null);
  const preview = useRef<HTMLDivElement>(null);
  const currentSessionId = useRef<string | undefined>(undefined);

  const profile = state.profiles.find((item) => item.id === selectedProfileId);
  const matchingSessions = state.sessions
    .filter((item) => item.profileId === selectedProfileId)
    .sort((a, b) => b.startedAt.localeCompare(a.startedAt));
  const session =
    state.sessions.find((item) => item.id === selectedSessionId) ??
    matchingSessions.find(
      (item) => item.status === "running" || item.status === "starting" || item.cleanupPending,
    ) ??
    matchingSessions[0];
  currentSessionId.current = session?.id;
  const live = session?.status === "running" && !session.cleanupPending;
  const reserved =
    !!session &&
    (session.status === "running" ||
      session.status === "starting" ||
      session.cleanupPending === true);
  const human = live && session.control === "human";
  const page = session?.pages.find((item) => item.id === session.activePageId);
  const engine = state.engines.find((item) => item.id === (session?.engine ?? profile?.engine));
  const filteredProfiles = state.profiles.filter((item) => {
    const matches = [item.name, item.notes, ...item.tags]
      .join(" ")
      .toLowerCase()
      .includes(search.toLowerCase());
    const running = state.sessions.some(
      (current) =>
        current.profileId === item.id &&
        (current.status === "running" || current.status === "starting" || current.cleanupPending),
    );
    return (
      matches && (filter === "all" || (filter === "running" ? running : item.engine === filter))
    );
  });
  const orphanSessions = state.sessions.filter(
    (item) =>
      (item.status === "running" || item.status === "starting" || item.cleanupPending) &&
      !state.profiles.some((candidate) => candidate.id === item.profileId),
  );
  const proposals = state.proposals
    .filter(
      (item) =>
        session &&
        (item.sessionId === session.id ||
          (item.profileId === session.profileId && item.status === "uncertain")),
    )
    .slice()
    .sort((a, b) => b.createdAt.localeCompare(a.createdAt));

  useEffect(() => {
    setAddress(page?.url ?? profile?.startUrl ?? "");
  }, [page?.url, page?.id, profile?.startUrl, profile?.id]);
  useEffect(() => {
    setObservation(null);
    setTarget(null);
    setPreviewReady(false);
    setPreviewError(false);
    setLastCollection(null);
    setObservationStale(false);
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
  useEffect(() => {
    if (!live) return;
    const interval = setInterval(() => {
      if (!document.hidden) setPreviewTick((value) => value + 1);
    }, 1400);
    return () => clearInterval(interval);
  }, [live, session?.id]);

  async function act(action: BrowserAction) {
    if (!session || !human || busy) return;
    const result = await execute({ type: "session.act", sessionId: session.id, action });
    if (result) {
      setPreviewTick((value) => value + 1);
      setObservationStale(true);
    }
    return result;
  }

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
            setPreviewTick((value) => value + 1);
            setObservationStale(true);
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

  async function observe() {
    if (!session) return;
    const result = await execute({ type: "session.observe", sessionId: session.id });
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
        : { selector: actionSelector };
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
        const response = await fetch("/api/uploads", {
          method: "POST",
          credentials: "include",
          body: form,
        });
        const data = await response.json();
        if (!response.ok) throw new Error(data.error?.message ?? "The file could not be uploaded.");
        await act({ type: "upload", ...locator, fileId: data.fileId });
      } catch (error) {
        notify(error instanceof Error ? error.message : "Upload failed.", "error");
      } finally {
        setUploading(false);
      }
    }
  }

  async function collect(event: FormEvent) {
    event.preventDefault();
    if (!session) return;
    const result = await execute({
      type: "session.extract",
      sessionId: session.id,
      input: {
        selector: collectSelector,
        name: collectName.trim() || page?.title || "Page collection",
        query: collectQuery,
        limit: collectLimit,
        ...(appendId ? { collectionId: appendId } : {}),
        ...(expectedCount ? { expectedCount: Number(expectedCount) } : {}),
      },
    });
    if (result?.data.collection) {
      setLastCollection(result.data.collection);
      notify(
        `${result.data.collection.records.length} records in “${result.data.collection.name}”.`,
      );
    }
  }

  async function prepareProposal(event: FormEvent) {
    event.preventDefault();
    if (!session) return;
    if (!verifySelector.trim() && !verifyText.trim() && !verifyUrl.trim()) {
      setProposalError("Add a selector, text or address fragment that will confirm the outcome.");
      return;
    }
    setProposalError("");
    const verification: Verification = {
      ...(verifySelector.trim() ? { selector: verifySelector.trim() } : {}),
      ...(verifyText.trim() ? { text: verifyText.trim() } : {}),
      ...(verifyUrl.trim() ? { urlIncludes: verifyUrl.trim() } : {}),
      timeoutMs: 5000,
    };
    const body = {
      type: "proposal.create" as const,
      sessionId: session.id,
      title: proposalTitle.trim(),
      action: { type: "click" as const, selector: proposalSelector.trim() },
      verification,
    };
    const serialized = JSON.stringify(body);
    if (proposalRequest.current?.command !== serialized)
      proposalRequest.current = { command: serialized, id: crypto.randomUUID() };
    const result = await execute({ ...body, requestId: proposalRequest.current.id });
    if (result) {
      proposalRequest.current = null;
      setProposalTitle("");
      setPreviewTick((value) => value + 1);
      notify(
        result.data.proposal?.status === "pending"
          ? "Operation prepared for review."
          : "Operation recorded. Review its outcome below.",
      );
    }
  }

  return (
    <div className="browser-workspace">
      <section className="profile-pane" aria-label="Profiles">
        <div className="pane-heading">
          <h2>
            Profiles <span className="count">{state.profiles.length}</span>
          </h2>
          <button className="icon-button" aria-label="Create profile" onClick={onCreate}>
            <Plus size={17} />
          </button>
        </div>
        <label className="search-field">
          <Search size={15} />
          <input
            aria-label="Search profiles"
            placeholder="Search profiles or tags"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
        </label>
        <div className="profile-filter">
          <select
            aria-label="Filter profiles"
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          >
            <option value="all">All profiles</option>
            <option value="running">In use</option>
            <option value="chromium">Native Chromium</option>
            <option value="fingerprint">Fingerprint engine</option>
          </select>
          <span>{filteredProfiles.length} shown</span>
        </div>
        <div className="profile-list">
          {filteredProfiles.map((item) => {
            const runningSession = state.sessions.find(
              (current) =>
                current.profileId === item.id &&
                (current.status === "running" ||
                  current.status === "starting" ||
                  current.cleanupPending),
            );
            return (
              <div
                key={item.id}
                className={`profile-row ${selectedProfileId === item.id ? "selected" : ""}`}
              >
                <button
                  className="profile-select"
                  onClick={() => onSelectProfile(item.id)}
                  aria-pressed={selectedProfileId === item.id}
                >
                  <span className="profile-glyph">
                    <Globe2 size={18} />
                  </span>
                  <span className="profile-copy">
                    <strong>{item.name}</strong>
                    <span>
                      {runningSession ? (
                        <>
                          <span
                            className={`status-dot ${runningSession.cleanupPending ? "error" : "live"}`}
                          />
                          {runningSession.cleanupPending
                            ? "Cleanup pending"
                            : runningSession.status === "starting"
                              ? "Starting"
                              : runningSession.control === "human"
                                ? "Your control"
                                : runningSession.control === "attention"
                                  ? "Needs attention"
                                  : runningSession.owner || "Agent ready"}
                        </>
                      ) : (
                        `${item.engine === "fingerprint" ? "Fingerprint" : "Chromium"} · ${item.mode}`
                      )}
                    </span>
                    {item.tags.length > 0 && (
                      <span className="profile-tags">
                        {item.tags.slice(0, 2).join(" · ")}
                        {item.tags.length > 2 ? ` +${item.tags.length - 2}` : ""}
                      </span>
                    )}
                  </span>
                </button>
                <button
                  className="icon-button profile-launch"
                  aria-label={runningSession ? `View ${item.name}` : `Start ${item.name}`}
                  title={runningSession ? "View session" : "Start session"}
                  disabled={busy && !runningSession}
                  onClick={() =>
                    runningSession
                      ? onSelectSession(runningSession.id, item.id)
                      : void onStart(item)
                  }
                >
                  {runningSession ? <ChevronRight size={16} /> : <Play size={14} />}
                </button>
              </div>
            );
          })}
          {!filteredProfiles.length && (
            <div className="list-empty">
              <Globe2 size={24} />
              <p>{state.profiles.length ? "No matching profiles" : "Your identities start here"}</p>
              <span>
                {state.profiles.length
                  ? "Try another name or filter."
                  : "Save a profile to keep its configuration and website state together."}
              </span>
              {!state.profiles.length && (
                <button className="text-button" onClick={onCreate}>
                  Create a profile <Plus size={13} />
                </button>
              )}
            </div>
          )}
          {orphanSessions.length > 0 && (
            <>
              <h3 className="list-subheading">Quick sessions</h3>
              {orphanSessions.map((item) => (
                <button
                  key={item.id}
                  className={`quick-session-row ${session?.id === item.id ? "selected" : ""}`}
                  onClick={() => onSelectSession(item.id, item.profileId)}
                >
                  <span className="status-dot live" />
                  <span>
                    {item.pages[0]?.title || "Quick session"}
                    <small>{time(item.startedAt)}</small>
                  </span>
                  <ChevronRight size={14} />
                </button>
              ))}
            </>
          )}
        </div>
        <div className="profile-pane-footer">
          <LockKeyhole size={13} />
          <span>Saved locally on this device</span>
        </div>
      </section>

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
                disabled={busy}
              >
                <Square size={12} />
                {session.cleanupPending ? "Retry stop" : "Stop"}
              </button>
            ) : (
              profile && (
                <button
                  className="button small primary"
                  onClick={() => void onStart(profile)}
                  disabled={busy || reserved || !engine?.available}
                >
                  <Play size={13} />
                  Start session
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
                <strong>
                  {human
                    ? "You have control"
                    : session.control === "attention"
                      ? "Needs attention"
                      : session.owner
                        ? `${session.owner} has control`
                        : "Available to agents"}
                </strong>
              </span>
              <button
                className={`button small ${human ? "quiet" : "takeover"}`}
                onClick={() =>
                  void execute(
                    { type: human ? "session.release" : "session.takeover", sessionId: session.id },
                    human ? "Control released to agents." : "You now control this session.",
                  )
                }
                disabled={busy}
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
                  disabled={busy}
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
                void act({ type: "navigate", url: address.trim() });
              }}
            >
              <button
                type="button"
                className="icon-button"
                aria-label="Go back"
                disabled={!human || busy}
                onClick={() => void act({ type: "back" })}
              >
                <ArrowLeft size={16} />
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="Go forward"
                disabled={!human || busy}
                onClick={() => void act({ type: "forward" })}
              >
                <ArrowRight size={16} />
              </button>
              <button
                type="button"
                className="icon-button"
                aria-label="Reload page"
                disabled={!human || busy}
                onClick={() => void act({ type: "reload" })}
              >
                <RotateCw size={14} />
              </button>
              <div className="address-input">
                <Globe2 size={13} />
                <input
                  aria-label="Browser address"
                  value={address}
                  onChange={(event) => setAddress(event.target.value)}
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
                      "Screenshot saved to Artifacts.",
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
                      session.recording ? "Recording saved to Artifacts." : "Recording started.",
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
                  disabled={busy}
                  onClick={() => void execute({ type: "session.stop", sessionId: session.id })}
                >
                  <Square size={14} />
                  Retry stop
                </button>
              ) : profile ? (
                <button
                  className="button primary"
                  disabled={busy || reserved || !engine?.available}
                  onClick={() => void onStart(profile)}
                >
                  <Play size={15} />
                  Start session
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
                disabled={
                  busy || !state.engines.some((item) => item.id === "chromium" && item.available)
                }
              >
                Try the practice workspace <ArrowUpRight size={14} />
              </button>
            </div>
            {profile && !engine?.available && (
              <p className="empty-error">
                {engine?.reason ??
                  "This engine is unavailable. Check Settings for its current status."}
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
        )}
      </section>

      <aside className="inspector-pane" aria-label="Session inspector">
        <div className="inspector-tabs" role="tablist" aria-label="Inspector views">
          {(["details", "inspect", "collect", "write"] as const).map((tab) => (
            <button
              key={tab}
              id={`inspector-tab-${tab}`}
              role="tab"
              aria-selected={inspector === tab}
              aria-controls={`inspector-panel-${tab}`}
              tabIndex={inspector === tab ? 0 : -1}
              onKeyDown={(event) => {
                if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
                  event.preventDefault();
                  const tabs = ["details", "inspect", "collect", "write"] as const;
                  const next = tabs[(tabs.indexOf(tab) + (event.key === "ArrowRight" ? 1 : 3)) % 4];
                  setInspector(next);
                  document.getElementById(`inspector-tab-${next}`)?.focus();
                }
              }}
              onClick={() => setInspector(tab)}
            >
              {tab === "details"
                ? "Details"
                : tab === "inspect"
                  ? "Inspect"
                  : tab === "collect"
                    ? "Collect"
                    : "Write"}
            </button>
          ))}
        </div>
        <div
          className="inspector-content"
          id={`inspector-panel-${inspector}`}
          role="tabpanel"
          aria-labelledby={`inspector-tab-${inspector}`}
        >
          {inspector === "details" ? (
            <>
              <div className="inspector-section">
                <h3>Identity</h3>
                {profile || session ? (
                  <>
                    <dl className="detail-list">
                      <div>
                        <dt>Engine</dt>
                        <dd>{engine?.name ?? session?.engine}</dd>
                      </div>
                      <div>
                        <dt>Status</dt>
                        <dd>
                          <span className={`badge ${live ? "positive" : "neutral"}`}>
                            {session?.cleanupPending
                              ? "Cleanup pending"
                              : (session?.status ?? "Not started")}
                          </span>
                        </dd>
                      </div>
                      {profile && (
                        <>
                          <div>
                            <dt>Mode</dt>
                            <dd className="capitalize">{profile.mode}</dd>
                          </div>
                          <div>
                            <dt>Locale</dt>
                            <dd>{profile.locale}</dd>
                          </div>
                          <div>
                            <dt>Timezone</dt>
                            <dd>{profile.timezone}</dd>
                          </div>
                          <div>
                            <dt>Proxy</dt>
                            <dd>
                              {profile.proxy ? (
                                <>
                                  <span>{profile.proxy.server}</span>
                                  {profile.proxy.hasPassword && (
                                    <small>Authenticated · password hidden</small>
                                  )}
                                </>
                              ) : (
                                "Direct connection"
                              )}
                            </dd>
                          </div>
                          <div>
                            <dt>Input</dt>
                            <dd>
                              {profile.interaction === "natural" ? "Natural pacing" : "Immediate"}
                            </dd>
                          </div>
                          {profile.engine === "fingerprint" && (
                            <div>
                              <dt>Seed</dt>
                              <dd className="mono">{profile.seed}</dd>
                            </div>
                          )}
                        </>
                      )}
                      {session && (
                        <div>
                          <dt>Browser</dt>
                          <dd className="mono">{session.engineVersion || "Starting…"}</dd>
                        </div>
                      )}
                    </dl>
                    {profile?.notes && <p className="profile-notes">{profile.notes}</p>}
                    {profile?.tags.length ? (
                      <div className="tag-list">
                        {profile.tags.map((tag) => (
                          <span className="badge neutral" key={tag}>
                            {tag}
                          </span>
                        ))}
                      </div>
                    ) : null}
                  </>
                ) : (
                  <p className="muted">
                    Select a profile to see the identity and configuration used for browser work.
                  </p>
                )}
              </div>
              {session && (
                <div className="inspector-section">
                  <h3>Session resources</h3>
                  <dl className="detail-list">
                    <div>
                      <dt>Memory</dt>
                      <dd>
                        {session.metrics.memoryMb === null
                          ? "Unavailable"
                          : `${session.metrics.memoryMb.toFixed(0)} MB`}
                        <small>{session.metrics.memorySource}</small>
                      </dd>
                    </div>
                    <div>
                      <dt>Response traffic</dt>
                      <dd>{bytes(session.metrics.responseBytes)}</dd>
                    </div>
                    <div>
                      <dt>Requests</dt>
                      <dd>{session.metrics.requests.toLocaleString()}</dd>
                    </div>
                    <div>
                      <dt>Failed requests</dt>
                      <dd>{session.metrics.failedRequests.toLocaleString()}</dd>
                    </div>
                    <div>
                      <dt>Actions</dt>
                      <dd>{session.metrics.actions.toLocaleString()}</dd>
                    </div>
                    <div>
                      <dt>Started</dt>
                      <dd>{time(session.startedAt)}</dd>
                    </div>
                  </dl>
                </div>
              )}
              {profile && (
                <div className="inspector-section">
                  <h3>Profile actions</h3>
                  <div className="stacked-actions">
                    <button
                      className="button secondary"
                      disabled={busy || reserved}
                      onClick={() => onEdit(profile)}
                    >
                      <Settings2 size={14} />
                      Edit profile
                    </button>
                    <button
                      className="button secondary"
                      disabled={busy || reserved}
                      onClick={async () => {
                        const result = await execute(
                          { type: "profile.duplicate", profileId: profile.id },
                          "Profile duplicated.",
                        );
                        if (result?.data.profile) onSelectProfile(result.data.profile.id);
                      }}
                    >
                      <Copy size={14} />
                      Duplicate profile
                    </button>
                    <button
                      className="button secondary"
                      disabled={busy || reserved || profile.mode === "quick"}
                      title={
                        reserved
                          ? "Stop this session before saving a checkpoint"
                          : "Save supported profile state"
                      }
                      onClick={() =>
                        void execute(
                          { type: "checkpoint.create", profileId: profile.id },
                          "Checkpoint saved. Review its coverage in Checkpoints.",
                        )
                      }
                    >
                      <RotateCw size={14} />
                      Save checkpoint
                    </button>
                    <button
                      className="button quiet destructive-text"
                      disabled={busy || reserved}
                      onClick={() => onDelete(profile)}
                    >
                      <Trash2 size={14} />
                      Delete profile
                    </button>
                  </div>
                  {reserved && (
                    <p className="field-help">
                      Stop the session to edit, duplicate or checkpoint this identity.
                    </p>
                  )}
                </div>
              )}
              {live && session && (
                <div className="inspector-section">
                  <h3>Manual handoff</h3>
                  <p className="muted">
                    Mark the session for attention when login or a site challenge needs a person.
                  </p>
                  <button
                    className="button secondary"
                    disabled={busy}
                    onClick={() =>
                      void execute({
                        type: "session.attention",
                        sessionId: session.id,
                        reason: "Manual intervention requested from the workspace.",
                      })
                    }
                  >
                    <Hand size={14} />
                    Request attention
                  </button>
                </div>
              )}
            </>
          ) : !live || !session ? (
            <div className="inspector-empty">
              <Monitor size={27} />
              <h3>Start a session</h3>
              <p>
                {inspector === "collect"
                  ? "Collect records from a real page and preserve their sources."
                  : inspector === "write"
                    ? "Prepare an action and define how its outcome will be checked."
                    : "Observe a page and act on its current elements."}
              </p>
            </div>
          ) : inspector === "inspect" ? (
            <>
              <div className="inspector-section">
                <div className="section-heading">
                  <h3>Page observation</h3>
                  <button
                    className="button small secondary"
                    disabled={busy}
                    onClick={() => void observe()}
                  >
                    <RotateCw size={13} />
                    Observe
                  </button>
                </div>
                <p className="muted">Capture page text and actionable elements.</p>
                {observation && (
                  <>
                    <div className="observation-meta">
                      <span>Revision {observation.revision}</span>
                      <time>{time(observation.capturedAt)}</time>
                    </div>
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
                              ["input", "textarea", "select"].includes(element.tag)
                                ? "fill"
                                : "click",
                            );
                          }}
                        >
                          <code>{element.ref}</code>
                          <span>
                            <strong>{element.name || element.value || element.tag}</strong>
                            <small>
                              {element.role || element.tag}
                              {element.type ? ` · ${element.type}` : ""}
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
              <form
                className="inspector-section tool-form"
                onSubmit={(event) => void submitAction(event)}
              >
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
                        onChange={(event) => setActionSelector(event.target.value)}
                        placeholder={
                          actionKind === "upload" ? 'input[type="file"]' : "button, #element"
                        }
                        spellCheck={false}
                      />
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
                  {uploading ? "Uploading…" : "Run action"}
                  <ArrowRight size={14} />
                </button>
              </form>
            </>
          ) : inspector === "collect" ? (
            <>
              <form
                className="inspector-section tool-form"
                onSubmit={(event) => void collect(event)}
              >
                <h3>Collect from this page</h3>
                <p className="muted">Save matching records with their source and capture time.</p>
                <label className="field">
                  CSS selector
                  <input
                    value={collectSelector}
                    onChange={(event) => setCollectSelector(event.target.value)}
                    required
                    spellCheck={false}
                    placeholder="article, .result"
                  />
                </label>
                <label className="field">
                  Save to
                  <select value={appendId} onChange={(event) => setAppendId(event.target.value)}>
                    <option value="">New collection</option>
                    {state.collections.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.name} · {item.records.length} records
                      </option>
                    ))}
                  </select>
                </label>
                {!appendId && (
                  <label className="field">
                    Collection name
                    <input
                      value={collectName}
                      onChange={(event) => setCollectName(event.target.value)}
                      placeholder={page?.title || "Page collection"}
                    />
                  </label>
                )}
                <label className="field">
                  Query or research note
                  <input
                    value={collectQuery}
                    onChange={(event) => setCollectQuery(event.target.value)}
                    placeholder="What were you looking for?"
                  />
                </label>
                <div className="form-grid">
                  <label className="field">
                    Record limit
                    <input
                      type="number"
                      min={1}
                      max={500}
                      value={collectLimit}
                      onChange={(event) => setCollectLimit(Number(event.target.value))}
                      required
                    />
                  </label>
                  <label className="field">
                    Expected count
                    <input
                      type="number"
                      min={0}
                      value={expectedCount}
                      onChange={(event) => setExpectedCount(event.target.value)}
                      placeholder="Optional"
                    />
                  </label>
                </div>
                <div className="inline-notice">
                  Visible matches have a boundary. Unloaded or inaccessible records may be missing.
                </div>
                <button className="button primary full-width" disabled={busy}>
                  <Layers3 size={14} />
                  {appendId ? "Append records" : "Collect records"}
                </button>
              </form>
              {lastCollection && (
                <div className="inspector-section collection-result">
                  <div className="section-heading">
                    <h3>{lastCollection.name}</h3>
                    <span className="badge warning">{lastCollection.completeness}</span>
                  </div>
                  <strong>{lastCollection.records.length} saved records</strong>
                  <p className="muted">{lastCollection.terminationReason}</p>
                  <p className="field-help">
                    Open Collections to inspect records and export JSON, CSV or Markdown.
                  </p>
                </div>
              )}
            </>
          ) : (
            <>
              <form
                className="inspector-section tool-form"
                onSubmit={(event) => void prepareProposal(event)}
              >
                <h3>Prepare an operation</h3>
                <p className="muted">
                  Declare the click and the evidence that will confirm its result.
                </p>
                {profile?.allowUnattendedWrites && (
                  <div className="inline-notice">
                    Agents may dispatch unattended declared writes on this profile. Operations
                    prepared here still require approval.
                  </div>
                )}
                {proposalError && (
                  <div className="inline-error" role="alert">
                    {proposalError}
                  </div>
                )}
                <label className="field">
                  Operation title
                  <input
                    value={proposalTitle}
                    onChange={(event) => setProposalTitle(event.target.value)}
                    required
                    placeholder="e.g. Publish the reviewed draft"
                  />
                </label>
                <label className="field">
                  Click target
                  <input
                    value={proposalSelector}
                    onChange={(event) => setProposalSelector(event.target.value)}
                    required
                    placeholder="CSS selector of the submit button"
                    spellCheck={false}
                  />
                </label>
                <div className="verification-fields">
                  <h4>Confirm the outcome</h4>
                  <label className="field">
                    Element appears
                    <input
                      value={verifySelector}
                      onChange={(event) => setVerifySelector(event.target.value)}
                      placeholder="CSS selector · optional"
                      spellCheck={false}
                    />
                  </label>
                  <label className="field">
                    Confirmation text
                    <input
                      value={verifyText}
                      onChange={(event) => setVerifyText(event.target.value)}
                      placeholder="Confirmation text · optional"
                    />
                    <span className="field-help">
                      With an element selector, this text must appear inside that element.
                      Otherwise, it is checked on the page.
                    </span>
                  </label>
                  <label className="field">
                    Address contains
                    <input
                      value={verifyUrl}
                      onChange={(event) => setVerifyUrl(event.target.value)}
                      placeholder="/published · optional"
                      spellCheck={false}
                    />
                  </label>
                </div>
                <button className="button primary full-width" disabled={busy || !human}>
                  <ShieldCheck size={14} />
                  Prepare operation
                </button>
                {!human && (
                  <p className="field-help">Take control to prepare a browser operation.</p>
                )}
              </form>
              <div className="inspector-section">
                <h3>
                  Session operations <span className="count">{proposals.length}</span>
                </h3>
                {proposals.length ? (
                  proposals.map((proposal) => (
                    <div className="proposal-summary" key={proposal.id}>
                      <div className="section-heading">
                        <strong>{proposal.title}</strong>
                        <span
                          className={`badge ${proposal.status === "confirmed" ? "positive" : proposal.status === "failed" ? "negative" : "warning"}`}
                        >
                          {proposal.status}
                        </span>
                      </div>
                      <p className="muted break-word">{proposal.destination}</p>
                      <code className="proposal-target">
                        {proposal.action.type === "click"
                          ? proposal.action.selector || proposal.action.ref
                          : proposal.action.type}
                      </code>
                      {proposal.evidence && <p className="evidence-text">{proposal.evidence}</p>}
                      {proposal.error && <p className="error-text">{proposal.error}</p>}
                      {proposal.status === "failed" && (
                        <p className="field-help">
                          Fix the reported cause, then prepare a new operation above.
                        </p>
                      )}
                      <div className="button-row">
                        {proposal.status === "pending" && (
                          <>
                            <button
                              className="button small primary"
                              disabled={busy || !human}
                              onClick={() =>
                                void execute({ type: "proposal.approve", proposalId: proposal.id })
                              }
                            >
                              <Check size={13} />
                              Approve
                            </button>
                            <button
                              className="button small secondary"
                              disabled={busy}
                              onClick={() =>
                                void execute({ type: "proposal.reject", proposalId: proposal.id })
                              }
                            >
                              Reject
                            </button>
                          </>
                        )}
                        {proposal.status === "uncertain" && (
                          <button
                            className="button small secondary"
                            disabled={busy}
                            onClick={() =>
                              void execute({ type: "proposal.verify", proposalId: proposal.id })
                            }
                          >
                            <Search size={13} />
                            Verify outcome
                          </button>
                        )}
                      </div>
                    </div>
                  ))
                ) : (
                  <p className="muted">
                    Prepared operations appear here with their actual outcome.
                  </p>
                )}
              </div>
            </>
          )}
        </div>
      </aside>
    </div>
  );
}
