import { ClientContext, useWorkspaceClient } from "./client";
import type { CommandDraft } from "./client";
import type { View } from "./client";
import { occupied } from "./common";
import { engineSupportsDisplay } from "./engine-capabilities";
import {
  Component,
  StrictMode,
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type ComponentProps,
} from "react";
import { createRoot } from "react-dom/client";
import {
  Aperture,
  CircleHelp,
  Clock3,
  FolderOpen,
  Gauge,
  PanelsTopLeft,
  LayoutGrid,
  ListChecks,
  Network,
  History,
  ChevronDown,
  Layers3,
  Monitor,
  Plug,
  Plus,
  Settings2,
  Trash2,
  AlertCircle,
  RotateCw,
  Zap,
} from "lucide-react";
import type { Profile } from "../shared/types";
import { useWindowNumbers } from "./window-model";
import { Workspace } from "./workspace";
import { PageSwitcher } from "./page-switcher";
import { AppContextMenu } from "./context-menu";
import { ProfileEditor } from "./profile-editor";
import { useSettingsDraft } from "./settings-draft";
import { AttentionPage } from "./attention";
import { ToastNotice, useToasts } from "./toasts";
import "./styles.css";

const ProxiesPage = lazy(() => import("./proxies").then((m) => ({ default: m.ProxiesPage })));
const TemplatesPage = lazy(() => import("./templates").then((m) => ({ default: m.TemplatesPage })));
const ConnectionsPage = lazy(() =>
  import("./connections").then((m) => ({ default: m.ConnectionsPage })),
);
const SettingsPage = lazy(() => import("./settings").then((m) => ({ default: m.SettingsPage })));
const Tasks = lazy(() => import("./tasks").then((m) => ({ default: m.Tasks })));
const CollectionsPage = lazy(() =>
  import("./collections").then((m) => ({ default: m.CollectionsPage })),
);
const CheckpointsPage = lazy(() =>
  import("./checkpoints").then((m) => ({ default: m.CheckpointsPage })),
);
const ArtifactsPage = lazy(() => import("./artifacts").then((m) => ({ default: m.ArtifactsPage })));
const ActivityPage = lazy(() => import("./activity").then((m) => ({ default: m.ActivityPage })));
const TrashPage = lazy(() => import("./trash").then((m) => ({ default: m.TrashPage })));
const WindowBoard = lazy(() => import("./window-board"));
type PageContext = ComponentProps<typeof Workspace> & {
  slots: ReturnType<typeof useWindowNumbers>;
  collectionId: string | null;
  rememberWindow: (id: string, profileId: string) => void;
  settingsDraft: ReturnType<typeof useSettingsDraft>;
  onBrowse: () => void;
  onAttention: () => void;
  onOpenView: (view: View) => void;
  onOpenRun: (taskId: string, runId: string) => void;
  attentionFocusId: string | null;
  onAttentionFocusHandled: () => void;
};

const navigation: Record<
  View,
  {
    label: string;
    icon: typeof Monitor;
    description: string;
    render: (app: PageContext) => ReactNode;
  }
> = {
  attention: {
    label: "Attention",
    icon: AlertCircle,
    description: "Review blocked sessions and actions that need a decision.",
    render: (app) => (
      <AttentionPage
        state={app.state}
        onOpenSession={app.onSelectSession}
        onBrowse={app.onBrowse}
        focusId={app.attentionFocusId}
        onFocusHandled={app.onAttentionFocusHandled}
      />
    ),
  },
  browser: {
    label: "Browser",
    icon: Monitor,
    description: "Manage profiles and control live sessions.",
    render: (app) => <Workspace {...app} />,
  },
  windows: {
    label: "Windows",
    icon: LayoutGrid,
    description: "View live browsers together and direct them by voice or text.",
    render: (app) => (
      <WindowBoard
        slots={app.slots}
        state={app.state}
        preferredId={app.selectedSessionId}
        onOpenSession={app.onSelectSession}
        onCollections={app.openCollection}
        onProfile={app.onSelectProfile}
        onRun={app.onOpenRun}
        rememberWindow={app.rememberWindow}
      />
    ),
  },
  proxies: {
    label: "Proxies",
    icon: Network,
    description: "Check network routes and assign them to profiles.",
    render: (app) => (
      <ProxiesPage
        state={app.state}
        onSelectProfile={(id) => {
          app.onSelectProfile(id);
          app.onBrowse();
        }}
      />
    ),
  },
  templates: {
    label: "Templates",
    icon: PanelsTopLeft,
    description: "Reuse browser settings across multiple profiles.",
    render: (app) => (
      <TemplatesPage
        state={app.state}
        onBrowse={app.onBrowse}
        onSelectProfile={(id) => {
          app.onSelectProfile(id);
          app.onBrowse();
        }}
      />
    ),
  },
  tasks: {
    label: "Tasks",
    icon: ListChecks,
    description: "Set up repeatable collections and review each run.",
    // Tasks retains its draft when hidden and is mounted separately below.
    render: () => null,
  },
  collections: {
    label: "Collections",
    icon: Layers3,
    description: "Review saved records, sources and exports.",
    render: (app) => (
      <CollectionsPage
        initialId={app.collectionId}
        state={app.state}
        onBrowse={app.onBrowse}
        onArtifacts={() => app.onOpenView("artifacts")}
        onTasks={() => app.onOpenView("tasks")}
      />
    ),
  },
  operations: {
    label: "Activity",
    icon: Clock3,
    description: "Track browser actions and review their outcomes.",
    render: (app) => (
      <ActivityPage
        state={app.state}
        onBrowse={app.onBrowse}
        onSelectProfile={app.onSelectProfile}
        onAttention={app.onAttention}
      />
    ),
  },
  artifacts: {
    label: "Artifacts",
    icon: FolderOpen,
    description: "Screenshots, recordings and exported research.",
    render: (app) => <ArtifactsPage state={app.state} onBrowse={app.onBrowse} />,
  },
  checkpoints: {
    label: "Checkpoints",
    icon: History,
    description: "Save a profile’s browser data and restore it to a new profile.",
    render: (app) => <CheckpointsPage state={app.state} onSelectProfile={app.onSelectProfile} />,
  },
  trash: {
    label: "Trash",
    icon: Trash2,
    description: "Restore profiles or permanently delete them.",
    render: (app) => (
      <TrashPage
        state={app.state}
        onBrowse={app.onBrowse}
        onOpenView={app.onOpenView}
        onSelectProfile={(id) => {
          app.onSelectProfile(id);
          app.onBrowse();
        }}
      />
    ),
  },
  connections: {
    label: "Connections",
    icon: Plug,
    description: "Connect an agent and manage its access.",
    render: () => <ConnectionsPage />,
  },
  settings: {
    label: "Settings",
    icon: Settings2,
    description: "Manage defaults, browser engines and workspace preferences.",
    render: (app) => (
      <SettingsPage
        state={app.state}
        changes={app.settingsDraft}
        onOpenWindows={() => app.onOpenView("windows")}
      />
    ),
  },
};
const sections = [
  { title: "Workspace", views: ["browser", "windows", "attention", "tasks"] },
  { title: "Profiles", views: ["proxies", "templates", "checkpoints", "trash"] },
  { title: "Research", views: ["collections", "artifacts", "operations"] },
  { title: "System", views: ["connections", "settings"] },
] as const satisfies readonly { title: string; views: readonly View[] }[];

const pages = sections.flatMap(({ views }) =>
  views.map((id) => ({
    id,
    label: navigation[id].label,
    icon: navigation[id].icon,
  })),
);

function NavButton({
  id,
  view,
  onSelect,
  attentionCount,
  trashCount,
}: {
  id: View;
  view: View;
  onSelect: (id: View) => void;
  attentionCount: number;
  trashCount: number;
}) {
  const { label, icon: Icon } = navigation[id];
  return (
    <button
      className={`nav-item ${view === id ? "is-active" : ""}`}
      data-menu-scope={label}
      data-menu-action={view === id ? undefined : "Go to " + label}
      aria-current={view === id ? "page" : undefined}
      title={label}
      onClick={() => onSelect(id)}
    >
      <Icon size={18} />
      <span>{label}</span>
      {id === "attention" && attentionCount > 0 && (
        <span className="nav-count" aria-label={`${attentionCount} need attention`}>
          {attentionCount}
        </span>
      )}
      {id === "trash" && trashCount > 0 && (
        <span className="nav-count" aria-label={`${trashCount} in Trash`}>
          {trashCount}
        </span>
      )}
    </button>
  );
}

function App() {
  const settingsDraft = useSettingsDraft();
  const [view, setView] = useState<View>("browser");
  const [requestedRun, setRequestedRun] = useState<{ taskId: string; runId: string } | null>(null);
  const clearRunRequest = useCallback(() => setRequestedRun(null), []);
  const [openedTasks, setOpenedTasks] = useState(false);
  const [collectionId, setCollectionId] = useState<string | null>(null);
  useEffect(() => {
    if (view !== "collections") setCollectionId(null);
    if (view === "tasks") setOpenedTasks(true);
    else setRequestedRun(null);
  }, [view]);
  const [attentionFocusId, setAttentionFocusId] = useState<string | null>(null);
  const onAttentionFocusHandled = useCallback(() => setAttentionFocusId(null), []);
  useEffect(() => {
    const openAttention = (id: string) => {
      setAttentionFocusId(id);
      setView("attention");
      sessionStorage.removeItem("aperture.attention");
    };
    const pending = sessionStorage.getItem("aperture.attention");
    if (pending) openAttention(pending);
    const listener = (event: Event) => {
      if (event instanceof CustomEvent && typeof event.detail === "string")
        openAttention(event.detail);
    };
    window.addEventListener("aperture:attention", listener);
    return () => window.removeEventListener("aperture:attention", listener);
  }, []);
  const [selectedProfileId, setSelectedProfileId] = useState<string | null>(null);
  const [selectedSessionId, setSelectedSessionId] = useState<string | null>(null);
  const [profileEditor, setProfileEditor] = useState<Profile | "new" | null>(null);
  const [deleteProfile, setDeleteProfile] = useState<Profile | null>(null);
  const { toasts, dismiss, notify } = useToasts();
  const [focusTarget, setFocusTarget] = useState<"profile" | "page" | { accounts: string } | null>(
    null,
  );
  const heading = useRef<HTMLHeadingElement>(null);
  const editorGeneration = useRef(0);
  const deleteDialog = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    // The desktop shell reports failed link handoffs here; WebView alerts are invisible.
    const onNotice = (event: Event) => notify(String((event as CustomEvent).detail), "error");
    window.addEventListener("aperture:notice", onNotice);
    return () => window.removeEventListener("aperture:notice", onNotice);
  }, [notify]);

  const client = useWorkspaceClient(notify);
  const { state, connectionError, refresh, execute, pendingFor, pendingTarget, stillWorkingFor } =
    client;
  const quickStarting = pendingFor((command) => command.type === "session.quick");
  const practiceMatch = (command: CommandDraft) => {
    if (command.type === "profile.create") return !!command.input.tags?.includes("practice");
    const profileId =
      "profileId" in command
        ? command.profileId
        : "sessionId" in command
          ? state?.sessions.find((session) => session.id === command.sessionId)?.profileId
          : undefined;
    return (
      !!profileId &&
      !!state?.profiles.some(
        (profile) => profile.id === profileId && profile.tags.includes("practice"),
      )
    );
  };
  const [practiceActive, setPracticeActive] = useState(false);
  const practiceStarting = practiceActive || pendingFor(practiceMatch);
  const practiceStillWorking = stillWorkingFor(practiceMatch);
  const quickStillWorking = stillWorkingFor((command) => command.type === "session.quick");

  useEffect(() => {
    if (!state) return;
    const activeProfiles = state.profiles.filter((profile) => !profile.trashedAt);
    const retainedProfile = activeProfiles.some((profile) => profile.id === selectedProfileId);
    const retainedSession = state.sessions.some(
      (session) => session.profileId === selectedProfileId && occupied(session),
    );
    if (!retainedProfile && !retainedSession) {
      setSelectedProfileId(activeProfiles[0]?.id ?? null);
      setSelectedSessionId(null);
    } else if (
      selectedSessionId &&
      !state.sessions.some((session) => session.id === selectedSessionId)
    ) {
      setSelectedSessionId(null);
    }
  }, [state, selectedProfileId, selectedSessionId]);

  function openEditor(profile: Profile | "new") {
    editorGeneration.current += 1;
    setProfileEditor(profile);
  }
  function closeEditor() {
    editorGeneration.current += 1;
    setProfileEditor(null);
  }

  useEffect(() => {
    if (deleteProfile && !deleteDialog.current?.open) deleteDialog.current?.showModal();
    if (!deleteProfile) deleteDialog.current?.close();
  }, [deleteProfile]);

  function selectProfile(id: string) {
    setSelectedProfileId(id);
    setSelectedSessionId(null);
    setView("browser");
    setFocusTarget("profile");
  }
  function selectSession(id: string, profileId: string) {
    setSelectedProfileId(profileId);
    setSelectedSessionId(id);
    setView("browser");
  }
  async function startProfile(profile: Profile) {
    const result = await execute({ type: "session.start", profileId: profile.id });
    if (result?.data.session) selectSession(result.data.session.id, result.data.session.profileId);
  }
  const quickOptions = useRef<HTMLDivElement>(null);
  async function quickSession(preset?: "bandwidth" | "minimal-ssr") {
    quickOptions.current?.hidePopover();
    if (quickUnavailable) return;
    const inGrid = view === "windows";
    const engine = state?.settings.defaultEngine;
    const result = await execute({
      type: "session.quick",
      engine,
      ...(preset === "minimal-ssr"
        ? { preset }
        : preset === "bandwidth"
          ? { pageLoading: { images: "placeholder" as const, blockMedia: true } }
          : {}),
      ...(inGrid && engineSupportsDisplay(state?.engines, engine, "headless")
        ? { display: "headless" as const }
        : {}),
    });
    if (result?.data.session && !inGrid)
      selectSession(result.data.session.id, result.data.session.profileId);
  }
  async function practice() {
    if (practiceActive || atCapacity || connectionError) return;
    setPracticeActive(true);
    try {
      const profileResult = await execute({
        type: "profile.create",
        input: {
          name: `Practice ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`,
          engine: "chromium",
          startUrl: `${window.location.origin}/lab`,
          tags: ["practice"],
        },
      });
      if (!profileResult?.data.profile) return;
      selectProfile(profileResult.data.profile.id);
      const result = await execute({
        type: "session.start",
        profileId: profileResult.data.profile.id,
      });
      if (result?.data.session) {
        selectSession(result.data.session.id, result.data.session.profileId);
        if (result.data.session.control !== "human")
          await execute({ type: "session.takeover", sessionId: result.data.session.id });
      }
    } finally {
      setPracticeActive(false);
    }
  }

  const trashCount = state?.profiles.filter((profile) => !!profile.trashedAt).length ?? 0;
  const activeProfiles = state?.profiles.filter((profile) => !profile.trashedAt) ?? [];
  const activeSessions = state?.sessions.filter(occupied) ?? [];
  const atCapacity =
    !!state &&
    (!!state.capacity?.unavailable ||
      (state.settings.maxSessions > 0 && activeSessions.length >= state.settings.maxSessions));
  const quickUnavailable = !state || quickStarting || atCapacity || !!connectionError;
  const slots = useWindowNumbers(activeSessions);
  const attentionCount = state?.attention?.count ?? 0;
  const selectedRetained =
    activeProfiles.some((profile) => profile.id === selectedProfileId) ||
    state?.sessions.some((session) => session.profileId === selectedProfileId && occupied(session));
  const effectiveProfileId = selectedRetained ? selectedProfileId : (activeProfiles[0]?.id ?? null);
  const viewTitle = navigation[view].label;
  const content = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!focusTarget) return;
    const target =
      focusTarget === "profile"
        ? content.current?.querySelector<HTMLButtonElement>('.profile-select[aria-pressed="true"]')
        : null;
    if (typeof focusTarget === "string") (target ?? heading.current)?.focus();
    setFocusTarget(null);
  }, [focusTarget]);
  useEffect(() => {
    content.current?.scrollTo(0, 0);
    if (window.matchMedia("(max-width: 620px)").matches) window.scrollTo(0, 0);
  }, [view]);

  return (
    <ClientContext value={client}>
      <div className="app-shell">
        <AppContextMenu
          view={view}
          title={viewTitle}
          onEdit={openEditor}
          onTrash={setDeleteProfile}
          onSelect={selectProfile}
          onAccounts={(id) => {
            selectProfile(id);
            setFocusTarget({ accounts: id });
          }}
          onStart={startProfile}
          onSession={selectSession}
          onCreate={() => openEditor("new")}
          onQuick={() => void quickSession()}
          quickDisabled={quickUnavailable}
          atCapacity={atCapacity}
          go={setView}
        />
        <a className="skip-link" href="#main-content">
          Skip to workspace
        </a>
        <aside className="app-rail" aria-label="Workspace navigation">
          <button
            className="brand"
            onClick={() => setView("browser")}
            aria-label="Aperture browser workspace"
          >
            <Aperture size={28} />
            <span>Aperture</span>
          </button>
          <PageSwitcher
            pages={pages}
            view={view}
            profiles={activeProfiles}
            onProfile={selectProfile}
            onSelect={(id) => {
              setView(id);
              setFocusTarget("page");
            }}
          />
          <label className="mobile-navigation">
            <select
              aria-label="Go to page"
              value={view}
              onChange={(event) => setView(event.target.value as View)}
            >
              {sections.map(({ title, views }) => (
                <optgroup key={title} label={title}>
                  {views.map((id) => (
                    <option key={id} value={id}>
                      {navigation[id].label}
                      {id === "attention" && attentionCount ? ` (${attentionCount})` : ""}
                    </option>
                  ))}
                </optgroup>
              ))}
            </select>
            <ChevronDown size={16} aria-hidden="true" />
          </label>
          <nav className="main-nav" aria-label="Pages">
            {sections.map(({ title, views }) => (
              <div key={title} className="nav-group">
                <div className="nav-label">{title}</div>
                {views.map((id) => (
                  <NavButton
                    key={id}
                    id={id}
                    view={view}
                    onSelect={setView}
                    attentionCount={attentionCount}
                    trashCount={trashCount}
                  />
                ))}
              </div>
            ))}
          </nav>
          <div className="rail-bottom">
            <button
              className="nav-item practice-nav"
              title={
                state?.capacity?.unavailable
                  ? "Review the session limit in Settings."
                  : atCapacity
                    ? "Stop a session or change Local capacity in Settings."
                    : practiceStarting
                      ? "Starting practice browser…"
                      : "Open practice workspace"
              }
              aria-label={practiceStarting ? "Starting practice browser…" : "Practice workspace"}
              onClick={() => void practice()}
              disabled={
                practiceStarting ||
                atCapacity ||
                !!connectionError ||
                !state?.engines.some((engine) => engine.id === "chromium" && engine.available)
              }
            >
              <CircleHelp size={18} />
              <span>
                {practiceStillWorking
                  ? "Still working"
                  : practiceStarting
                    ? "Starting practice…"
                    : "Practice workspace"}
              </span>
            </button>
            <div className="rail-status">
              <span className={`status-dot ${connectionError ? "error" : state ? "live" : ""}`} />
              <span>
                {connectionError
                  ? "Connection interrupted"
                  : state
                    ? "Local service connected"
                    : "Connecting…"}
              </span>
              <small>{state ? `v${state.version}` : ""}</small>
            </div>
          </div>
        </aside>
        <div className="app-main">
          <header className="app-header">
            <div>
              <h1 ref={heading} tabIndex={-1}>
                {viewTitle}
              </h1>
              <p>{navigation[view].description}</p>
            </div>
            <div className="header-actions">
              {state && !state.capacity?.unavailable && (
                <span
                  className="capacity"
                  title={
                    state.settings.maxSessions === 0
                      ? `${activeSessions.length} occupied session slots; no session limit`
                      : `${activeSessions.length} occupied session slots; maximum ${state.settings.maxSessions}`
                  }
                >
                  {state.settings.maxSessions > 0 && (
                    <span className="capacity-bars" aria-hidden="true">
                      {Array.from({ length: state.settings.maxSessions }, (_, index) => (
                        <span
                          key={index}
                          className={index < activeSessions.length ? "occupied" : undefined}
                        />
                      ))}
                    </span>
                  )}
                  <span className="capacity-value">
                    {state.settings.maxSessions > 0
                      ? `${activeSessions.length}/${state.settings.maxSessions}`
                      : `${activeSessions.length} ${activeSessions.length === 1 ? "session" : "sessions"} · Unlimited`}
                  </span>
                </span>
              )}
              <div className="quick-start">
                <button
                  className="button secondary"
                  title={
                    state?.capacity?.unavailable
                      ? "Review the session limit in Settings."
                      : atCapacity
                        ? "Session limit reached. Stop a session or change Local capacity in Settings."
                        : "Start a temporary browser. Save it before stopping to keep its data."
                  }
                  onClick={() => void quickSession()}
                  disabled={quickUnavailable}
                  aria-label={quickStarting ? "Starting browser…" : undefined}
                >
                  <Zap size={15} />
                  <span>
                    {quickStillWorking
                      ? "Still working"
                      : quickStarting
                        ? "Starting…"
                        : "Quick session"}
                  </span>
                </button>
                <button
                  type="button"
                  className="button secondary quick-more"
                  popoverTarget="quick-session-options"
                  title="Temporary session options"
                  aria-label="Temporary session options"
                  disabled={quickUnavailable}
                  onClick={(event) => {
                    const menu = quickOptions.current;
                    if (!menu) return;
                    const rect = event.currentTarget.getBoundingClientRect();
                    menu.style.top = rect.bottom + 6 + "px";
                    menu.style.right =
                      Math.max(10, Math.min(innerWidth - 300, innerWidth - rect.right)) + "px";
                  }}
                >
                  <ChevronDown size={15} />
                </button>
                <div
                  popover="auto"
                  className="quick-options"
                  id="quick-session-options"
                  ref={quickOptions}
                >
                  <button
                    type="button"
                    className="button quiet"
                    aria-label="Save bandwidth"
                    disabled={quickUnavailable}
                    onClick={() => void quickSession("bandwidth")}
                  >
                    <Gauge size={16} />
                    <span>
                      Save bandwidth
                      <small>Start with image placeholders and skip video and audio.</small>
                    </span>
                  </button>
                  <button
                    type="button"
                    className="button quiet"
                    aria-label="Minimal SSR"
                    disabled={quickUnavailable}
                    onClick={() => void quickSession("minimal-ssr")}
                  >
                    <Gauge size={16} />
                    <span>
                      Minimal SSR
                      <small>
                        Keep page text and data. Skip media, scripts, styles, fonts and common
                        analytics. Replace images with placeholders.
                      </small>
                    </span>
                  </button>
                </div>
              </div>
              <button
                className={view === "browser" ? "button primary" : "button secondary"}
                onClick={() => openEditor("new")}
                disabled={!state}
              >
                <Plus size={16} />
                <span>New profile</span>
              </button>
            </div>
          </header>
          <div className="toast-stack" aria-live="polite">
            {toasts.map((toast) => (
              <ToastNotice
                key={toast.id}
                toast={toast}
                dismiss={dismiss}
                selectProfile={selectProfile}
              />
            ))}
          </div>
          {connectionError && state && (
            <div className="connection-banner" role="alert">
              <AlertCircle size={16} />
              <span>{connectionError} Displaying the last received state.</span>
              <button onClick={() => void refresh()}>Reconnect</button>
            </div>
          )}
          {state?.capacity?.unavailable && (
            <div className="connection-banner" role="alert">
              <AlertCircle size={16} />
              <span id="session-limit-warning">
                The saved session limit is invalid. New sessions are paused until you correct it.
              </span>
              <button
                type="button"
                onClick={() => {
                  setView("settings");
                  document.getElementById("maximum-sessions")?.focus();
                }}
              >
                Review session limit
              </button>
            </div>
          )}
          <main
            ref={content}
            id="main-content"
            className={`main-content ${view === "browser" ? "browser-main" : ""}`}
          >
            {!state ? (
              connectionError ? (
                <div className="center-state">
                  <AlertCircle size={32} />
                  <h2>Could not reach your workspace</h2>
                  <p>{connectionError}</p>
                  <button className="button primary" onClick={() => void refresh()}>
                    <RotateCw size={16} />
                    Retry connection
                  </button>
                </div>
              ) : (
                <div className="loading-workspace" aria-label="Loading workspace" aria-busy="true">
                  <div className="skeleton loading-line" />
                  <div className="skeleton loading-line short" />
                  <div className="skeleton loading-panel" />
                </div>
              )
            ) : (
              <>
                {(openedTasks || view === "tasks") && (
                  <div className="task-host" hidden={view !== "tasks"}>
                    <Suspense
                      fallback={
                        <div className="center-state" role="status">
                          Opening Tasks…
                        </div>
                      }
                    >
                      <Tasks
                        state={state}
                        requestedRun={requestedRun}
                        clearRunRequest={clearRunRequest}
                        onOpenSession={selectSession}
                        active={view === "tasks"}
                      />
                    </Suspense>
                  </div>
                )}
                <Suspense
                  key={view}
                  fallback={
                    <div className="center-state" role="status">
                      Opening {viewTitle}…
                    </div>
                  }
                >
                  {navigation[view].render({
                    settingsDraft,
                    slots,
                    collectionId,
                    openCollection: (id) => {
                      setCollectionId(id);
                      setView("collections");
                    },
                    rememberWindow: (id, profileId) => {
                      setSelectedProfileId(profileId);
                      setSelectedSessionId(id);
                    },
                    state,
                    selectedProfileId: effectiveProfileId,
                    revealAccountsFor:
                      typeof focusTarget === "object" ? focusTarget?.accounts : undefined,
                    selectedSessionId: selectedRetained ? selectedSessionId : null,
                    onSelectProfile: selectProfile,
                    onSelectSession: selectSession,
                    onEdit: openEditor,
                    onDelete: setDeleteProfile,
                    onCreate: () => openEditor("new"),
                    onStart: startProfile,
                    onPractice: practice,
                    practiceStarting,
                    onManageRules: () => setView("settings"),
                    onBrowse: () => setView("browser"),
                    onAttention: () => setView("attention"),
                    onOpenView: setView,
                    onOpenRun: (taskId, runId) => {
                      setRequestedRun({ taskId, runId });
                      setView("tasks");
                    },
                    attentionFocusId,
                    onAttentionFocusHandled,
                  })}
                </Suspense>
              </>
            )}
          </main>
        </div>
        {profileEditor && state && (
          <ProfileEditor
            profile={profileEditor === "new" ? null : profileEditor}
            proxies={state.proxies}
            engines={state.engines}
            profileEngines={state.profileEngines}
            settings={state.settings}
            key={editorGeneration.current}
            busy={pendingTarget(
              profileEditor === "new" ? { newProfile: true } : { profileId: profileEditor.id },
            )}
            onClose={closeEditor}
            onSave={async (input, onError, expectedProfile) => {
              const generation = editorGeneration.current;
              const result = await execute(
                profileEditor === "new"
                  ? {
                      type: "profile.create",
                      input,
                    }
                  : { type: "profile.update", profileId: profileEditor.id, input, expectedProfile },
                {
                  success: profileEditor === "new" ? "Profile created." : "Profile saved.",
                  onError,
                },
              );
              if (result && generation === editorGeneration.current) {
                closeEditor();
                if (result.data.profile) selectProfile(result.data.profile.id);
              }
            }}
          />
        )}
        <dialog
          ref={deleteDialog}
          className="confirmation-dialog"
          aria-labelledby="delete-profile-title"
          onCancel={() => setDeleteProfile(null)}
          onClose={() => setDeleteProfile(null)}
        >
          <h2 id="delete-profile-title">
            Move{" "}
            {deleteProfile &&
              (client.profileLabels.get(deleteProfile.id)?.title ?? deleteProfile.name)}{" "}
            to Trash?
          </h2>
          <p>You can restore this profile from Trash. Restoring it leaves unattended writes off.</p>
          <div className="dialog-actions">
            <button className="button secondary" onClick={() => setDeleteProfile(null)}>
              Keep profile
            </button>
            <button
              className="button danger"
              disabled={pendingTarget({ profileId: deleteProfile?.id })}
              onClick={async () => {
                if (!deleteProfile) return;
                const result = await execute({
                  type: "profile.delete",
                  profileId: deleteProfile.id,
                });
                if (!result) return;
                const moved = result.data.profile;
                notify(
                  `${client.profileLabels.get(deleteProfile.id)?.title ?? deleteProfile.name} moved to Trash.`,
                  "success",
                  moved ? { id: moved.id, trashedAt: moved.trashedAt } : undefined,
                );
                setDeleteProfile(null);
                setFocusTarget("page");
              }}
            >
              Move to Trash
            </button>
          </div>
        </dialog>
      </div>
    </ClientContext>
  );
}

class AppBoundary extends Component<{ children: ReactNode }, { error: boolean }> {
  state = { error: false };
  static getDerivedStateFromError() {
    return { error: true };
  }
  render() {
    return this.state.error ? (
      <div className="center-state">
        <Aperture size={32} />
        <h1>The workspace could not be displayed</h1>
        <p>Reload the interface to reconnect to your local workspace.</p>
        <button className="button primary" onClick={() => window.location.reload()}>
          Reload workspace
        </button>
      </div>
    ) : (
      this.props.children
    );
  }
}

document
  .querySelector<HTMLMetaElement>('meta[name="theme-color"]')
  ?.setAttribute(
    "content",
    getComputedStyle(document.documentElement).getPropertyValue("--rail").trim(),
  );

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AppBoundary>
      <App />
    </AppBoundary>
  </StrictMode>,
);
