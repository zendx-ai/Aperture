import { useCallback, useEffect, useRef, useState, useId, type ReactNode } from "react";
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  ChevronUp,
  Columns2,
  Eye,
  EyeOff,
  Globe2,
  Grid2X2,
  LayoutGrid,
  Layers,
  Monitor,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Square,
  SquareArrowOutUpRight,
} from "lucide-react";
import { useClient } from "./client";
import { occupied } from "./common";
import { engineSupportsDisplay } from "./engine-capabilities";
import { controlLabel } from "./session-status";
import type { BrowserAction, Profile, WorkspaceState } from "../shared/types";
import { useVoiceOptions } from "./voice-settings";
import { windowAction } from "./window-actions";
import { type Tile, windowTiles } from "./window-model";
import { type Slot } from "./window-command";
import { WindowPreview } from "./window-preview";
import { WindowConsole } from "./window-console";
import "./window-board.css";

type Props = {
  state: WorkspaceState;
  slots: Slot[];
  preferredId: string | null;
  onOpenSession: (id: string, profileId: string) => void;
  onCollections: (id: string) => void;
  onRun: (taskId: string, runId: string) => void;
  onProfile: (id: string) => void;
  rememberWindow: (id: string, profileId: string) => void;
};

function pageAddress(url: string) {
  const parsed = URL.parse(url);
  if (!parsed || url === "about:blank") return "New tab";
  return (
    parsed.host +
    (parsed.pathname === "/" ? "" : parsed.pathname) +
    (parsed.search ? "?…" : "") +
    (parsed.hash ? "#…" : "")
  );
}

// A list of buttons requires an explicit activation. Browsing the choices
// with the keyboard must never launch a profile or switch the current tab.
function WindowMenu({
  label,
  trigger,
  items,
  choose,
  disabled,
  small = false,
}: {
  label: string;
  trigger: ReactNode;
  items: { id: string; label: string; current?: boolean }[];
  choose: (id: string) => void;
  disabled: boolean;
  small?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  function close() {
    setOpen(false);
    button.current?.focus();
  }
  return (
    <div
      className="window-menu"
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && open) {
          event.stopPropagation();
          close();
        }
      }}
    >
      <button
        type="button"
        ref={button}
        className={small ? "window-tabs" : "window-start button secondary small"}
        aria-label={label}
        disabled={disabled}
        aria-controls={open ? id : undefined}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {trigger}
      </button>
      {open && !disabled && (
        <div role="group" aria-label={label} className="window-choices" id={id}>
          {items.map((item) => (
            <button
              type="button"
              key={item.id}
              aria-current={item.current}
              onClick={() => {
                close();
                choose(item.id);
              }}
            >
              {item.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

type NavigationProps = {
  tile: Tile;
  select: () => void;
  refresh: () => void;
};
function useWindowAction({ tile, select, refresh }: NavigationProps) {
  const { execute, pendingTarget, connectionError } = useClient();
  const inputsBlocked =
    !!connectionError || pendingTarget({ sessionId: tile.id }) || !tile.eligible;
  async function act(action: BrowserAction) {
    if (inputsBlocked) return;
    select();
    const response = await execute(windowAction(tile, action));
    if (response) refresh();
  }

  return { act, inputsBlocked };
}

function WindowScroll(props: NavigationProps) {
  const { number } = props.tile;
  const { act, inputsBlocked } = useWindowAction(props);
  return (
    <div className="window-scroll">
      <button
        className="window-icon"
        title="Scroll up"
        aria-label={"Scroll up in window " + number}
        disabled={inputsBlocked}
        onClick={() => void act({ type: "scroll", y: -500 })}
      >
        <ChevronUp size={16} />
      </button>
      <button
        className="window-icon"
        title="Scroll down"
        aria-label={"Scroll down in window " + number}
        disabled={inputsBlocked}
        onClick={() => void act({ type: "scroll", y: 500 })}
      >
        <ChevronDown size={16} />
      </button>
    </div>
  );
}
function StopWindow({ tile, blocked }: { tile: Tile; blocked: boolean }) {
  const { state, execute, notify } = useClient();
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId();
  if (!tile.eligible || tile.session.purpose === "run") return null;
  const profile = state?.profiles.find((profile) => profile.id === tile.session.profileId);
  const temporary = !profile || profile.disposable;
  return (
    <>
      <button
        type="button"
        className="window-icon window-stop"
        aria-label={`Stop window ${tile.number}`}
        title={`Stop window ${tile.number} · ${tile.name}`}
        data-menu-action="Stop window…"
        data-menu-danger=""
        disabled={blocked}
        onClick={() => dialog.current?.showModal()}
      >
        <Square size={12} /> <span>Stop</span>
      </button>
      <dialog ref={dialog} className="confirmation-dialog" aria-labelledby={title}>
        <h2 id={title}>
          Stop window {tile.number} · {tile.name}?
        </h2>
        <p>
          {temporary
            ? "Stopping this Quick session deletes its temporary browser data."
            : "This closes the session and all its tabs. The saved profile stays on this device."}
        </p>
        <div className="dialog-actions">
          <button
            type="button"
            className="button secondary"
            onClick={() => dialog.current?.close()}
          >
            Keep running
          </button>
          <button
            type="button"
            className="button danger"
            disabled={blocked}
            onClick={async () => {
              dialog.current?.close();
              // The controller can revoke the grant and replace this tile before stop returns.
              await execute(
                { type: "session.stop", sessionId: tile.id },
                {
                  onError: (message) => {
                    notify(`Window ${tile.number} · ${tile.name}. ${message}`, "error");
                    if (document.activeElement === document.body)
                      document
                        .querySelector<HTMLButtonElement>(
                          `[data-session="${CSS.escape(tile.id)}"] .window-identity`,
                        )
                        ?.focus();
                  },
                  success: `Stopped window ${tile.number} · ${tile.name}.`,
                },
              );
            }}
          >
            Stop session
          </button>
        </div>
      </dialog>
    </>
  );
}

function WindowNavigation({
  overview = false,
  ...props
}: NavigationProps & { overview?: boolean }) {
  const { tile, select } = props;
  const { session, number, page } = tile;
  const { act, inputsBlocked } = useWindowAction(props);
  const [address, setAddress] = useState<string | null>(null);
  const [revealedURL, setRevealedURL] = useState<string | null>(null);
  const complete = revealedURL === tile.url;
  const concealed = !!(URL.parse(tile.url)?.search || URL.parse(tile.url)?.hash);
  const addressAction = (complete ? "Hide" : "Show") + " full address for window " + number;
  return (
    <div role="group" aria-label={"Controls for window " + number} className="window-nav">
      {overview && (
        <span className="window-index" title={"Window " + number}>
          {number}
        </span>
      )}
      {(
        [
          ["back", "Back", ArrowLeft],
          ["forward", "Forward", ArrowRight],
          ["reload", "Reload", RefreshCw],
        ] as const
      ).map(([type, label, Icon]) => (
        <button
          type="button"
          key={type}
          title={label}
          disabled={inputsBlocked}
          onClick={() => void act({ type })}
          className="window-icon"
          aria-label={label + " in window " + number}
        >
          <Icon size={14} />
        </button>
      ))}
      <form
        className="window-location"
        onSubmit={(e) => {
          e.preventDefault();
          const input = e.currentTarget.querySelector("input")!;
          const raw = address?.trim();
          if (!raw) {
            setAddress(null);
            input.blur();
            return;
          }
          const url = URL.parse(/^[a-z]+:\/\//i.test(raw) ? raw : "https://" + raw);
          if (
            !url ||
            !/^https?:$/.test(url.protocol) ||
            url.username ||
            url.password ||
            /^\w+:(?!\/\/|[0-9]+(\/|$))/.test(raw)
          ) {
            input.setCustomValidity("Use a website address without credentials.");
            input.reportValidity();
            return;
          }
          setAddress(null);
          input.blur();
          void act({ type: "navigate", url: url.href });
        }}
      >
        <Globe2 size={13} />
        <input
          disabled={inputsBlocked}
          autoComplete="off"
          spellCheck={false}
          aria-label={"Address for window " + number}
          value={address ?? (complete ? tile.url : pageAddress(tile.url))}
          title={
            concealed && !complete
              ? "Focus to see the complete address"
              : page?.title || pageAddress(tile.url)
          }
          onChange={(e) => {
            e.target.setCustomValidity("");
            setAddress(e.target.value);
          }}
          onFocus={(e) => {
            select();
            const full = tile.url === "about:blank" ? "" : tile.url;
            setAddress(full);
            const el = e.currentTarget;
            el.select();
            requestAnimationFrame(() => {
              if (document.activeElement === el && el.value === full) el.select();
            });
          }}
          onBlur={(e) => {
            e.target.setCustomValidity("");
            setAddress(null);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.currentTarget.blur();
            }
          }}
        />
        {concealed && tile.eligible && (
          <button
            type="button"
            className="window-icon window-reveal"
            aria-label={addressAction}
            title={addressAction}
            onClick={() => setRevealedURL(complete ? null : tile.url)}
          >
            {complete ? <EyeOff size={14} /> : <Eye size={14} />}
          </button>
        )}
      </form>
      {session.pages.length > 1 && (
        <WindowMenu
          small
          label={"Tab in window " + number}
          trigger={
            <>
              <Layers size={14} />
              {session.pages.length}
            </>
          }
          disabled={inputsBlocked}
          items={session.pages.map((p, i) => ({
            id: p.id,
            label: i + 1 + ". " + (p.title || pageAddress(p.url)),
            current: p.id === tile.pageId,
          }))}
          choose={(pageId) => void act({ type: "switchPage", pageId })}
        />
      )}
      {overview && <WindowScroll {...props} />}
      <StopWindow tile={tile} blocked={inputsBlocked} />
    </div>
  );
}

function WindowCard({
  tile,
  selected,
  paused,
  economy,
  select,
  open,
  refresh,
  update,
  onStale,
  overview,
}: {
  overview: boolean;
  onStale: () => void;
  tile: Tile;
  selected: boolean;
  paused: boolean;
  economy: boolean;
  select: () => void;
  open: () => void;
  refresh: () => void;
  update: number;
}) {
  const { connectionError } = useClient();
  const { number, session, page, id, name } = tile;
  const previewNote = connectionError
    ? "Reconnect to see this window"
    : session.cleanupPending
      ? session.status === "crashed"
        ? "Cleanup incomplete · retry Stop in Browser"
        : "Waiting for cleanup"
      : session.status === "starting"
        ? "Starting browser…"
        : session.control === "external" || session.external
          ? "External control · open Browser for details"
          : session.dialog
            ? "Dialog waiting · open Browser to respond"
            : !page
              ? "Waiting for a tab…"
              : "";
  return (
    <article
      className={"window-card" + (selected ? " selected" : "")}
      aria-label={"Window " + number + " · " + name}
      data-window={number}
      data-session={id}
      data-menu-scope={"Window " + number + " · " + name}
      data-selected={selected}
    >
      <div className="window-card-title">
        <button
          type="button"
          className="window-identity"
          aria-pressed={selected}
          title={"Select " + name}
          onClick={select}
          data-menu-action="Select window"
        >
          <span className="window-index">{number}</span>
          <strong dir="auto">{name}</strong>
        </button>
        {overview && (
          <span className="window-host" dir="ltr" title={pageAddress(tile.url)}>
            {URL.parse(tile.url)?.host || "New tab"}
          </span>
        )}
        <span
          className={"window-control" + (tile.eligible ? " yours" : "")}
          title={controlLabel(session)}
        >
          <span className="window-dot" />
          {session.external
            ? "External control"
            : session.dialog
              ? "Dialog waiting"
              : controlLabel(session)}
        </span>
        <button
          type="button"
          className="window-icon open"
          title="Open in Browser"
          aria-label={"Open window " + number + " in Browser"}
          onClick={open}
          data-menu-action="Open in Browser"
        >
          <ArrowUpRight size={17} />
        </button>
      </div>
      {!overview && <WindowNavigation tile={tile} select={select} refresh={refresh} />}
      <WindowPreview
        key={[id, tile.pageId, tile.revision, tile.generation].join("/")}
        id={id}
        pageId={tile.pageId}
        revision={tile.revision}
        onStale={onStale}
        number={number}
        active={selected}
        paused={paused}
        message={previewNote}
        update={update}
        economy={economy}
        onSelect={select}
      />
      {!overview && (
        <footer className="window-foot">
          <span dir="auto" title={page?.title}>
            {page?.title || pageAddress(tile.url)}
          </span>
          {tile.eligible ? (
            <WindowScroll tile={tile} select={select} refresh={refresh} />
          ) : (
            <button onClick={open} className="button quiet small">
              Review in Browser
            </button>
          )}
        </footer>
      )}
    </article>
  );
}

function WindowEmpty({
  start,
  disabled,
  spaces,
}: {
  start: () => void;
  disabled: boolean;
  spaces: number;
}) {
  return (
    <section className="window-empty">
      <div className="window-illustration" aria-hidden="true">
        {[1, 2].map((n) => (
          <div key={n}>
            <span>{n}</span>
            <i />
            <div />
            <div />
            <div />
          </div>
        ))}
      </div>
      <h2>Put browsers side by side</h2>
      <p>
        {spaces >= 2
          ? "Open two practice pages, then choose Collect to save articles from both."
          : "Open a practice page, then choose Collect to save its articles."}{" "}
        You can also say or type a window number and command.
      </p>
      <button className="button primary" disabled={disabled} onClick={start}>
        <LayoutGrid size={16} />
        {spaces >= 2 ? "Open practice pair" : "Open practice window"}
      </button>
      <small>Uses temporary sessions. No site accounts required.</small>
    </section>
  );
}
export default function WindowBoard({
  state,
  slots,
  preferredId,
  rememberWindow,
  onOpenSession,
  onCollections,
  onRun,
  onProfile,
}: Props) {
  const { execute, connectionError, pendingFor, notify, refresh: refreshState } = useClient();
  // A site can navigate without a workspace command or state event. Coalesce
  // mismatches from simultaneous previews into one live metadata read.
  const refreshing = useRef(false);
  const onStale = useCallback(() => {
    if (refreshing.current) return;
    refreshing.current = true;
    void refreshState().finally(() => {
      refreshing.current = false;
    });
  }, [refreshState]);
  const config = useVoiceOptions();
  const tiles = windowTiles(state, slots);
  const [selection, setSelection] = useState(preferredId);
  // A second click on the same tile is still an explicit choice, for
  // example after selecting All in the open collection form.
  const [picked, setPicked] = useState<{ id: string }>();
  const [paused, setPaused] = useState(false);
  const [compact, setCompact] = useState(true);
  const [narrow, setNarrow] = useState(() => matchMedia("(max-width: 785px)").matches);
  useEffect(() => {
    const query = matchMedia("(max-width: 785px)");
    const changed = () => setNarrow(query.matches);
    changed();
    query.addEventListener("change", changed);
    return () => query.removeEventListener("change", changed);
  }, []);
  const fit = compact && tiles.length >= 3;
  const overview = narrow || fit;

  const [targets, setTargets] = useState<string[]>([]);
  const [updates, setUpdates] = useState<Record<string, number>>({});
  const [launching, setLaunching] = useState(false);
  const starting = useRef(false);
  const selected =
    tiles.find((tile) => tile.id === selection) ?? tiles.find((tile) => tile.eligible) ?? tiles[0];
  const unlimited = state.settings.maxSessions === 0 && !state.capacity?.unavailable;
  const spaces = unlimited
    ? 2
    : Math.max(0, state.settings.maxSessions - state.sessions.filter(occupied).length);
  const atCapacity = !unlimited && spaces === 0 && !state.capacity?.unavailable;
  const cannotStart =
    !!connectionError ||
    launching ||
    spaces === 0 ||
    pendingFor((command) => command.type === "session.quick" || command.type === "session.start");
  const occupiedIds = new Set(state.sessions.filter(occupied).map((s) => s.profileId));
  const candidates = state.profiles.filter(
    (p) => !p.trashedAt && !p.disposable && !occupiedIds.has(p.id),
  );
  const online = state.engines.some((e) => e.id === "chromium" && e.available);
  const refresh = (id: string) => setUpdates((u) => ({ ...u, [id]: (u[id] ?? 0) + 1 }));
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    if (selected?.id) setSelection(selected.id);
  }, [selected?.id]);
  function focus(tile: Tile) {
    setPicked({ id: tile.id });
    setSelection(tile.id);
    rememberWindow(tile.id, tile.session.profileId);
    const element = document.querySelector<HTMLElement>('[data-window="' + tile.number + '"]');
    if (
      element &&
      (element.getBoundingClientRect().bottom > window.innerHeight ||
        element.getBoundingClientRect().top < 130)
    )
      element.scrollIntoView({ block: "nearest", behavior: "instant" });
  }
  async function add(profile?: Profile) {
    if (cannotStart || starting.current) return;
    setLaunching(true);
    starting.current = true;
    try {
      if (profile) {
        const result = await execute({
          type: "session.start",
          profileId: profile.id,
          ...(engineSupportsDisplay(state.engines, profile.engine, "headless")
            ? { display: "headless" as const }
            : {}),
        });
        if (result?.data.session) setSelection(result.data.session.id);
        return;
      }
      const count = tiles.length ? 1 : Math.min(2, spaces);
      for (let i = 0; i < count && mounted.current; i++) {
        const url = new URL((tiles.length + i) % 2 ? "/lab/tasks" : "/lab", location.origin).href;
        const result = await execute({
          type: "session.quick",
          engine: "chromium",
          display: "headless",
          url,
        });
        if (!result?.data.session) {
          if (i > 0) notify("The first window is open. The second could not start.", "error");
          break;
        }
        if (i === 0) setSelection(result.data.session.id);
      }
    } finally {
      starting.current = false;
      setLaunching(false);
    }
  }
  const focused = targets.length === 1 ? tiles.find((tile) => tile.id === targets[0]) : selected;
  const entries = tiles.map((tile) => (
    <WindowCard
      key={[tile.id, tile.pageId, tile.revision, tile.generation].join("/")}
      tile={tile}
      overview={overview}
      selected={targets.length ? targets.includes(tile.id) : selected?.id === tile.id}
      paused={paused}
      economy={config.options.rate === "economy"}
      select={() => focus(tile)}
      open={() => onOpenSession(tile.id, tile.session.profileId)}
      refresh={() => refresh(tile.id)}
      onStale={onStale}
      update={updates[tile.id] ?? 0}
    />
  ));
  return (
    <div className={"windows-page" + (fit ? " fit" : "")}>
      <div className="windows-shell">
        <WindowConsole
          picked={picked}
          state={state}
          opened={setSelection}
          narrow={narrow}
          config={config}
          tiles={tiles}
          selected={selected}
          select={focus}
          onRefresh={refresh}
          onTargets={setTargets}
          onCollections={onCollections}
          onRun={onRun}
          onProfile={onProfile}
        />
        <div className="windows-controls">
          <h2>
            Live windows <span>{tiles.length}</span>
            {atCapacity && (
              <small
                className="window-at-limit"
                title="Stop a session in Browser or change Local capacity in Settings."
              >
                At capacity
              </small>
            )}
          </h2>
          {overview && focused && (
            <div className="window-focus">
              {focused.eligible ? (
                <WindowNavigation
                  key={[focused.id, focused.pageId, focused.revision, focused.generation].join("/")}
                  overview
                  tile={focused}
                  select={() => focus(focused)}
                  refresh={() => refresh(focused.id)}
                />
              ) : (
                <button
                  className="button secondary small"
                  type="button"
                  onClick={() => onOpenSession(focused.id, focused.session.profileId)}
                >
                  Window {focused.number} ·{" "}
                  {focused.session.external
                    ? "External control"
                    : focused.session.dialog
                      ? "Dialog waiting"
                      : controlLabel(focused.session)}{" "}
                  · Review in Browser
                </button>
              )}
            </div>
          )}
          <div className="window-actions">
            {candidates.length > 0 && (
              <WindowMenu
                label="Start profile in Windows"
                disabled={cannotStart}
                trigger={
                  <>
                    <Plus size={15} />
                    Start profile
                    <ChevronDown size={13} />
                  </>
                }
                items={candidates.map((p) => ({ id: p.id, label: p.name }))}
                choose={(id) => {
                  const profile = candidates.find((item) => item.id === id);
                  if (profile) void add(profile);
                }}
              />
            )}
            {!!tiles.length && (
              <button
                type="button"
                className="button secondary small"
                title={paused ? "Resume previews" : "Pause previews"}
                aria-label={paused ? "Resume previews" : "Pause previews"}
                onClick={() => setPaused(!paused)}
              >
                {paused ? <Play size={14} /> : <Pause size={14} />}
                <span>{paused ? "Resume previews" : "Pause previews"}</span>
              </button>
            )}
            {tiles.length >= 3 && (
              <div role="group" aria-label="Window layout" className="window-layout">
                <button
                  className="window-icon"
                  title="Large previews"
                  aria-label="Large previews"
                  aria-pressed={!compact}
                  onClick={() => setCompact(false)}
                >
                  <Columns2 size={16} />
                </button>
                <button
                  className="window-icon"
                  title="Fit windows"
                  aria-label="Fit windows"
                  aria-pressed={compact}
                  onClick={() => setCompact(true)}
                >
                  <Grid2X2 size={16} />
                </button>
              </div>
            )}
          </div>
        </div>
        {atCapacity && narrow && (
          <p className="window-notice">
            At capacity. Stop a session or raise the limit in Settings.
          </p>
        )}
        {launching && (
          <div className="window-notice" role="status">
            Starting a browser…
          </div>
        )}

        {!tiles.length ? (
          <WindowEmpty spaces={spaces} disabled={cannotStart || !online} start={() => void add()} />
        ) : (
          <div
            className={
              "windows-grid" +
              (compact && tiles.length >= 3 ? " compact" : "") +
              (tiles.length >= 5 ? " many" : "") +
              (tiles.length === 1 && spaces === 0 ? " single" : "")
            }
          >
            {entries}
            {tiles.length === 1 && spaces > 0 && (
              <div className="window-add">
                <Monitor size={23} />
                <h3>Open another window</h3>
                <p>Use Quick session, a saved profile or a temporary practice page.</p>
                <button
                  className="button secondary small"
                  onClick={() => void add()}
                  disabled={cannotStart || !online}
                >
                  <SquareArrowOutUpRight size={14} />
                  Open practice window
                </button>
              </div>
            )}
          </div>
        )}
        {!online && tiles.length < 2 && (
          <p className="window-notice">
            Install Chromium to open the practice pages. Available profiles can still be started
            above.
          </p>
        )}
      </div>
    </div>
  );
}
