import {
  Component,
  StrictMode,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createRoot } from "react-dom/client";
import {
  Aperture,
  ArrowUpRight,
  Check,
  CircleHelp,
  Clock3,
  FolderOpen,
  Layers3,
  LoaderCircle,
  Monitor,
  Plug,
  Plus,
  Settings2,
  X,
  AlertCircle,
  RotateCw,
  Zap,
} from "lucide-react";
import type { Command, CommandResult, Profile, WorkspaceState } from "../shared/types";
import { Workspace } from "./workspace";
import { ProfileEditor } from "./profile-editor";
import { Library } from "./library";
import { Settings } from "./settings";
import "./styles.css";

export type Execute = (command: Command, successMessage?: string) => Promise<CommandResult | null>;
export type Notify = (message: string, kind?: "success" | "error") => void;
export type View =
  | "browser"
  | "collections"
  | "operations"
  | "artifacts"
  | "checkpoints"
  | "connections"
  | "settings";

const navigation: { id: View; label: string; icon: typeof Monitor }[] = [
  { id: "browser", label: "Browser", icon: Monitor },
  { id: "collections", label: "Collections", icon: Layers3 },
  { id: "operations", label: "Activity", icon: Clock3 },
  { id: "artifacts", label: "Artifacts", icon: FolderOpen },
  { id: "checkpoints", label: "Checkpoints", icon: RotateCw },
];
const descriptions: Record<View, string> = {
  browser: "Your identities. Your browser work.",
  collections: "Research records, with their sources and boundaries.",
  operations: "Review proposed actions and follow what happened.",
  artifacts: "Screenshots, recordings and exported research.",
  checkpoints: "Saved state with an explicit restore contract.",
  connections: "Bring the agents you already use.",
  settings: "Control how your local workspace runs.",
};

async function responseJson<T>(response: Response): Promise<T> {
  const value = await response.json();
  if (!response.ok)
    throw new Error(value.error?.message || `The request failed (${response.status}).`);
  return value as T;
}

function App() {
  const [state, setState] = useState<WorkspaceState | null>(null);
  const [view, setView] = useState<View>("browser");
  const [selectedProfileId, setSelectedProfileId] = useState<string | null>(null);
  const [selectedSessionId, setSelectedSessionId] = useState<string | null>(null);
  const [profileEditor, setProfileEditor] = useState<Profile | "new" | null>(null);
  const [deleteProfile, setDeleteProfile] = useState<Profile | null>(null);
  const [connectionError, setConnectionError] = useState<string | null>(null);
  const [pending, setPending] = useState(0);
  const [pendingLabel, setPendingLabel] = useState("");
  const [toasts, setToasts] = useState<
    { id: number; message: string; kind: "success" | "error" }[]
  >([]);
  const pendingRef = useRef(0);
  const revision = useRef(0);
  const toastId = useRef(0);
  const toastTimers = useRef<ReturnType<typeof setTimeout>[]>([]);
  const bootstrap = useRef(false);
  const refreshInFlight = useRef(false);
  const deleteDialog = useRef<HTMLDialogElement>(null);

  const notify = useCallback<Notify>((message, kind = "success") => {
    const id = ++toastId.current;
    setToasts((current) => [...current.slice(-2), { id, message, kind }]);
    toastTimers.current.push(
      setTimeout(
        () => setToasts((current) => current.filter((toast) => toast.id !== id)),
        kind === "error" ? 12000 : 6000,
      ),
    );
  }, []);

  const refresh = useCallback(async () => {
    if (pendingRef.current > 0 || refreshInFlight.current) return;
    refreshInFlight.current = true;
    const ticket = ++revision.current;
    try {
      if (!bootstrap.current) {
        await responseJson(await fetch("/api/bootstrap", { credentials: "include" }));
        bootstrap.current = true;
      }
      const next = await responseJson<WorkspaceState>(
        await fetch("/api/state", { credentials: "include", cache: "no-store" }),
      );
      if (ticket !== revision.current) return;
      setState(next);
      setConnectionError(null);
    } catch (error) {
      if (ticket === revision.current)
        setConnectionError(
          error instanceof Error ? error.message : "The workspace could not be reached.",
        );
    } finally {
      refreshInFlight.current = false;
    }
  }, []);

  useEffect(() => {
    void refresh();
    const interval = setInterval(() => {
      if (!document.hidden) void refresh();
    }, 2500);
    const onVisible = () => {
      if (!document.hidden) void refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(interval);
      document.removeEventListener("visibilitychange", onVisible);
      toastTimers.current.forEach(clearTimeout);
    };
  }, [refresh]);

  const execute = useCallback<Execute>(
    async (command, successMessage) => {
      const ticket = ++revision.current;
      pendingRef.current += 1;
      setPending(pendingRef.current);
      setPendingLabel(
        command.type === "session.start" || command.type === "session.quick"
          ? "Starting browser…"
          : command.type === "checkpoint.restore"
            ? "Restoring checkpoint…"
            : "Working…",
      );
      try {
        const result = await responseJson<CommandResult>(
          await fetch("/api/command", {
            method: "POST",
            credentials: "include",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(command),
          }),
        );
        if (ticket === revision.current) setState(result.state);
        setConnectionError(null);
        if (successMessage) notify(successMessage);
        return result;
      } catch (error) {
        notify(
          error instanceof Error ? error.message : "The command could not be completed.",
          "error",
        );
        return null;
      } finally {
        pendingRef.current -= 1;
        setPending(pendingRef.current);
        if (pendingRef.current === 0) void refresh();
      }
    },
    [notify, refresh],
  );

  useEffect(() => {
    if (!state) return;
    if (!selectedProfileId && !selectedSessionId && state.profiles.length)
      setSelectedProfileId(state.profiles[0].id);
    if (
      selectedProfileId &&
      !state.profiles.some((profile) => profile.id === selectedProfileId) &&
      !state.sessions.some((session) => session.profileId === selectedProfileId)
    ) {
      setSelectedProfileId(state.profiles[0]?.id ?? null);
      setSelectedSessionId(null);
    }
  }, [state, selectedProfileId, selectedSessionId]);

  useEffect(() => {
    if (deleteProfile && !deleteDialog.current?.open) deleteDialog.current?.showModal();
    if (!deleteProfile) deleteDialog.current?.close();
  }, [deleteProfile]);

  function selectProfile(id: string) {
    setSelectedProfileId(id);
    setSelectedSessionId(null);
    setView("browser");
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
  async function quickSession() {
    const result = await execute({ type: "session.quick", engine: state?.settings.defaultEngine });
    if (result?.data.session) selectSession(result.data.session.id, result.data.session.profileId);
  }
  async function practice() {
    const profileResult = await execute({
      type: "profile.create",
      input: {
        name: `Practice ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`,
        engine: "chromium",
        mode: "persistent",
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
  }

  const activeSessions =
    state?.sessions.filter(
      (session) =>
        session.status === "running" || session.status === "starting" || session.cleanupPending,
    ) ?? [];
  const pendingProposals =
    state?.proposals.filter((proposal) => proposal.status === "pending").length ?? 0;
  const viewTitle = [
    ...navigation,
    { id: "connections", label: "Connections" },
    { id: "settings", label: "Settings" },
  ].find((item) => item.id === view)?.label;

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main-content">
        Skip to workspace
      </a>
      <aside className="app-rail" aria-label="Workspace navigation">
        <button
          className="brand"
          onClick={() => setView("browser")}
          aria-label="Aperture browser workspace"
        >
          <Aperture size={26} strokeWidth={1.65} />
          <span>
            Aperture<span className="brand-dot">.</span>
          </span>
        </button>
        <div className="workspace-name">
          <span className="workspace-monogram">A</span>
          <span>
            Local workspace<small>On this device</small>
          </span>
        </div>
        <nav className="main-nav">
          {navigation.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              className={`nav-item ${view === id ? "is-active" : ""}`}
              aria-current={view === id ? "page" : undefined}
              title={label}
              onClick={() => setView(id)}
            >
              <Icon size={18} />
              <span>{label}</span>
              {id === "operations" && pendingProposals > 0 && (
                <span className="nav-count">{pendingProposals}</span>
              )}
            </button>
          ))}
        </nav>
        <div className="rail-bottom">
          <button
            className={`nav-item ${view === "connections" ? "is-active" : ""}`}
            title="Connections"
            onClick={() => setView("connections")}
            aria-current={view === "connections" ? "page" : undefined}
          >
            <Plug size={18} />
            <span>Connections</span>
          </button>
          <button
            className={`nav-item ${view === "settings" ? "is-active" : ""}`}
            title="Settings"
            onClick={() => setView("settings")}
            aria-current={view === "settings" ? "page" : undefined}
          >
            <Settings2 size={18} />
            <span>Settings</span>
          </button>
          <button
            className="nav-item practice-nav"
            title="Open practice workspace"
            onClick={() => void practice()}
            disabled={
              pending > 0 ||
              !state?.engines.some((engine) => engine.id === "chromium" && engine.available)
            }
          >
            <CircleHelp size={18} />
            <span>Practice workspace</span>
            <ArrowUpRight size={14} />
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
            <h1>{viewTitle}</h1>
            <p>{descriptions[view]}</p>
          </div>
          <div className="header-actions">
            {state && (
              <span
                className="capacity"
                title={`${activeSessions.length} occupied session slots; maximum ${state.settings.maxSessions}`}
              >
                <span className={`status-dot ${activeSessions.length ? "live" : ""}`} />
                {activeSessions.length}
                <span className="capacity-label"> / {state.settings.maxSessions} in use</span>
              </span>
            )}
            <button
              className="button secondary"
              onClick={() => void quickSession()}
              disabled={!state || pending > 0}
            >
              <Zap size={15} />
              <span>Quick session</span>
            </button>
            <button
              className="button primary"
              onClick={() => setProfileEditor("new")}
              disabled={!state}
            >
              <Plus size={16} />
              <span>New profile</span>
            </button>
          </div>
        </header>
        <div className="toast-stack" aria-live="polite">
          {toasts.map((toast) => (
            <div
              key={toast.id}
              className={`toast ${toast.kind}`}
              role={toast.kind === "error" ? "alert" : "status"}
            >
              {toast.kind === "success" ? <Check size={17} /> : <AlertCircle size={17} />}
              <span>{toast.message}</span>
              <button
                aria-label="Dismiss notification"
                onClick={() =>
                  setToasts((current) => current.filter((item) => item.id !== toast.id))
                }
              >
                <X size={15} />
              </button>
            </div>
          ))}
        </div>
        {pending > 0 && (
          <div className="working-status" role="status">
            <LoaderCircle size={14} className="spin" />
            {pendingLabel}
          </div>
        )}
        {connectionError && state && (
          <div className="connection-banner" role="alert">
            <AlertCircle size={16} />
            <span>{connectionError} Displaying the last received state.</span>
            <button
              onClick={() => {
                bootstrap.current = false;
                void refresh();
              }}
            >
              Reconnect
            </button>
          </div>
        )}
        <main
          id="main-content"
          className={`main-content ${view === "browser" ? "browser-main" : ""}`}
        >
          {!state ? (
            connectionError ? (
              <div className="center-state">
                <AlertCircle size={32} />
                <h2>Could not reach your workspace</h2>
                <p>{connectionError}</p>
                <button
                  className="button primary"
                  onClick={() => {
                    bootstrap.current = false;
                    void refresh();
                  }}
                >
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
          ) : view === "browser" ? (
            <Workspace
              state={state}
              selectedProfileId={selectedProfileId}
              selectedSessionId={selectedSessionId}
              onSelectProfile={selectProfile}
              onSelectSession={selectSession}
              onEdit={setProfileEditor}
              onDelete={setDeleteProfile}
              onCreate={() => setProfileEditor("new")}
              onStart={startProfile}
              onPractice={practice}
              execute={execute}
              notify={notify}
              busy={pending > 0}
            />
          ) : view === "connections" || view === "settings" ? (
            <Settings
              view={view}
              state={state}
              execute={execute}
              notify={notify}
              busy={pending > 0}
            />
          ) : (
            <Library
              view={view}
              state={state}
              execute={execute}
              busy={pending > 0}
              onSelectProfile={selectProfile}
              onBrowse={() => setView("browser")}
            />
          )}
        </main>
      </div>
      {profileEditor && state && (
        <ProfileEditor
          profile={profileEditor === "new" ? null : profileEditor}
          engines={state.engines}
          settings={state.settings}
          busy={pending > 0}
          onClose={() => setProfileEditor(null)}
          onSave={async (input) => {
            const result = await execute(
              profileEditor === "new"
                ? {
                    type: "profile.create",
                    input: { name: input.name ?? "Untitled profile", ...input },
                  }
                : { type: "profile.update", profileId: profileEditor.id, input },
              profileEditor === "new" ? "Profile created." : "Profile saved.",
            );
            if (result) {
              setProfileEditor(null);
              if (result.data.profile) selectProfile(result.data.profile.id);
            }
          }}
        />
      )}
      <dialog
        ref={deleteDialog}
        className="confirmation-dialog"
        onCancel={() => setDeleteProfile(null)}
        onClose={() => setDeleteProfile(null)}
      >
        <h2>Delete {deleteProfile?.name}?</h2>
        <p>This removes the saved profile. Stop its running session before deleting it.</p>
        <div className="dialog-actions">
          <button className="button secondary" onClick={() => setDeleteProfile(null)}>
            Keep profile
          </button>
          <button
            className="button danger"
            disabled={pending > 0}
            onClick={async () => {
              if (
                deleteProfile &&
                (await execute(
                  { type: "profile.delete", profileId: deleteProfile.id },
                  "Profile deleted.",
                ))
              )
                setDeleteProfile(null);
            }}
          >
            Delete profile
          </button>
        </div>
      </dialog>
    </div>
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

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <AppBoundary>
      <App />
    </AppBoundary>
  </StrictMode>,
);
