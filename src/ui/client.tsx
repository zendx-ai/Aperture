import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { CommandResult, WorkspaceState } from "../shared/types";
import { duplicateProfileLabels } from "./profile-labels";
import { errorMessage, usePoll } from "./common";
import { ApiError, requestJson } from "./request";
import { createCommandSender, type CommandDraft } from "./command-request";
export type { CommandDraft } from "./command-request";

export type ExecuteOptions = {
  success?: string;
  onError?: (message: string, error: unknown) => void;
};
export type Execute = (
  command: CommandDraft,
  options?: ExecuteOptions,
) => Promise<CommandResult | null>;

type QueryCommand = Extract<
  CommandDraft,
  {
    type:
      | "account.list"
      | "account.find"
      | "task.defaults"
      | "task.list"
      | "task.get"
      | "run.list"
      | "run.get"
      | "run.records"
      | "run.events"
      | "run.compare"
      | "collection.records"
      | "operation.list"
      | "attention.list"
      | "session.observe"
      | "bulk.get"
      | "proxy.list"
      | "pageLoading.preview"
      | "cache.stats"
      | "persona.list"
      | "persona.presets"
      | "persona.get"
      | "persona.lint"
      | "session.health"
      | "session.files"
      | "session.capture.stats"
      | "capture.lookup"
      | "capture.replay"
      | "profile.cleanupPlan"
      | "profile.identity";
  }
>;
export async function query(command: QueryCommand, signal?: AbortSignal) {
  const read = () =>
    requestJson<CommandResult>(
      "/api/command",
      {
        method: "POST",
        body: JSON.stringify(command),
        signal,
      },
      { kind: "read" },
    );
  try {
    return await read();
  } catch (error) {
    if (!(error instanceof ApiError && error.code === "AUTH_REQUIRED")) throw error;
    await bootstrapInterface();
    return read();
  }
}
export type Notify = (message: string, kind?: "success" | "error") => void;
export type View =
  | "attention"
  | "browser"
  | "windows"
  | "proxies"
  | "templates"
  | "tasks"
  | "collections"
  | "operations"
  | "artifacts"
  | "checkpoints"
  | "trash"
  | "connections"
  | "settings";

// The launch URL carries the human bootstrap secret in its fragment. Keep it
// for this window only and remove it from the visible address.
const bootstrapKey = "aperture.bootstrap";
function initializeBootstrap() {
  const launchSecret = new URLSearchParams(location.hash.slice(1)).get("bootstrap");
  if (launchSecret) {
    sessionStorage.setItem(bootstrapKey, launchSecret);
    history.replaceState(null, "", location.pathname + location.search);
  }
}

async function bootstrapInterface() {
  try {
    await requestJson(
      "/api/bootstrap",
      {
        cache: "default",
        headers: { "X-Aperture-Bootstrap": sessionStorage.getItem(bootstrapKey) ?? "" },
      },
      {},
    );
  } catch (error) {
    // A restarted service has a new secret; this one can never succeed again.
    if (error instanceof ApiError && error.code === "BOOTSTRAP_REQUIRED")
      sessionStorage.removeItem(bootstrapKey);
    throw error;
  }
}

const controlTransitions = new Set([
  "session.stop",
  "session.takeover",
  "session.release",
  "session.resume",
]);

function commandList() {
  let current: readonly CommandDraft[] = [];
  const slow = new Set<CommandDraft>();
  const listeners = new Set<() => void>();
  const publish = (next: readonly CommandDraft[]) => {
    current = next;
    listeners.forEach((listener) => listener());
  };
  return {
    get current() {
      return current;
    },
    snapshot: () => current,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    add: (command: CommandDraft) => publish([...current, command]),
    remove: (command: CommandDraft) => {
      slow.delete(command);
      publish(current.filter((item) => item !== command));
    },
    markSlow: (command: CommandDraft) => {
      if (current.includes(command)) {
        slow.add(command);
        publish([...current]);
      }
    },
    isSlow: (command: CommandDraft) => slow.has(command),
  };
}

export type PendingTarget = {
  profileId?: string;
  proxyId?: string;
  groupId?: string;
  templateId?: string;
  sessionId?: string;
  taskId?: string;
  runId?: string;
  collectionId?: string;
  proposalId?: string;
  checkpointId?: string;
  artifactId?: string;
  operationId?: string;
  settings?: boolean;
  newProfile?: boolean;
};

function targets(command: CommandDraft, state: WorkspaceState | null): PendingTarget {
  const run =
    "runId" in command ? state?.runs.find((item) => item.id === command.runId) : undefined;
  const proposal =
    "proposalId" in command
      ? state?.proposals.find((item) => item.id === command.proposalId)
      : undefined;
  const sessionId =
    "sessionId" in command ? command.sessionId : (run?.sessionId ?? proposal?.sessionId);
  return {
    profileId:
      "profileId" in command
        ? command.profileId
        : state?.sessions.find((item) => item.id === sessionId)?.profileId,
    proxyId: "proxyId" in command ? command.proxyId : undefined,
    groupId: "groupId" in command ? command.groupId : undefined,
    templateId: "templateId" in command ? command.templateId : undefined,
    sessionId,
    taskId: "taskId" in command ? command.taskId : run?.taskId,
    runId: "runId" in command ? command.runId : undefined,
    collectionId: "collectionId" in command ? command.collectionId : undefined,
    proposalId: "proposalId" in command ? command.proposalId : undefined,
    checkpointId: "checkpointId" in command ? command.checkpointId : undefined,
    artifactId: "artifactId" in command ? command.artifactId : undefined,
    operationId: "operationId" in command ? command.operationId : undefined,
    settings: command.type === "settings.update" || undefined,
    newProfile: command.type === "profile.create" || undefined,
  };
}

export type WorkspaceStreamEvent = {
  id: string;
  type:
    | "ready"
    | "ping"
    | "reset"
    | "state"
    | "session"
    | "run"
    | "operation"
    | "attention"
    | "bulk";
  data: Record<string, unknown>;
};

function compactWindowAction(command: CommandDraft) {
  return (
    !!command.omitState &&
    (command.type === "session.extract" ||
      (command.type === "session.act" &&
        (command.action.type === "scroll" || command.action.type === "wait")))
  );
}
export function useWorkspaceClient(notify: Notify) {
  useEffect(initializeBootstrap, []);
  const [snapshot, setState] = useState<WorkspaceState | null>(null);
  // Guard every existing start control, including the window board. Never
  // allocate UI elements from an invalid limit or write a fallback to disk.
  const state = useMemo(() => {
    if (!snapshot?.capacity?.unavailable) return snapshot;
    return { ...snapshot, settings: { ...snapshot.settings, maxSessions: 0 } };
  }, [snapshot]);
  const profileLabels = useMemo(
    () => duplicateProfileLabels(state?.profiles ?? [], state?.groups ?? []),
    [state?.profiles, state?.groups],
  );
  const [connectionError, setConnectionError] = useState<string | null>(null);
  const [streamReady, setStreamReady] = useState(false);
  const [streamHealthy, setStreamHealthy] = useState(false);
  const [commands] = useState(commandList);
  const inFlight = useSyncExternalStore(commands.subscribe, commands.snapshot);
  const revision = useRef(0);
  // Counts applied polls and settled mutations, which may supersede a command response.
  const snapshots = useRef(0);
  const refreshInFlight = useRef<Promise<void> | null>(null);
  const refreshAgain = useRef(false);
  const eventListeners = useRef(new Set<(event: WorkspaceStreamEvent) => void>());
  const [sendCommand] = useState(() =>
    createCommandSender("/api/command", { onStillWorking: commands.markSlow }),
  );
  const refresh = useCallback(() => {
    if (refreshInFlight.current) {
      refreshAgain.current = true;
      return refreshInFlight.current;
    }
    let ticket = revision.current;
    const read = () => requestJson<WorkspaceState>("/api/state", {});
    refreshInFlight.current = (async () => {
      try {
        let next: WorkspaceState;
        do {
          ticket = revision.current;
          refreshAgain.current = false;
          try {
            next = await read();
          } catch (error) {
            // A missing or expired cookie renews through the launch secret. Only
            // this read is retried; mutations are never replayed automatically.
            if (!(error instanceof ApiError && error.code === "AUTH_REQUIRED")) throw error;
            await bootstrapInterface();
            next = await read();
          }
          if (ticket === revision.current) {
            snapshots.current += 1;
            setState(next);
            setConnectionError(null);
            setStreamReady(true);
          }
        } while (ticket !== revision.current || refreshAgain.current);
      } catch (error) {
        if (ticket === revision.current)
          setConnectionError(errorMessage(error, "The workspace could not be reached."));
      } finally {
        refreshInFlight.current = null;
      }
    })();
    return refreshInFlight.current;
  }, []);

  // A group sends one guarded command per session. Coalesce their state
  // events and responses, retaining a bounded refresh cadence on slow pages.
  const coalesced = useRef<number | undefined>(undefined);
  const refreshSoon = useCallback(() => {
    if (coalesced.current !== undefined) return;
    coalesced.current = window.setTimeout(() => {
      coalesced.current = undefined;
      revision.current++;
      void refresh();
    }, 150);
  }, [refresh]);
  useEffect(
    () => () => {
      clearTimeout(coalesced.current);
      coalesced.current = undefined;
    },
    [],
  );
  const subscribeEvent = useCallback((listener: (event: WorkspaceStreamEvent) => void) => {
    eventListeners.current.add(listener);
    return () => {
      eventListeners.current.delete(listener);
    };
  }, []);

  useEffect(() => {
    if (!streamReady || typeof EventSource === "undefined") return;
    let disposed = false;
    let current: EventSource | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    let heartbeatTimer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let hasConnected = false;
    let needsResync = false;

    const clearTimers = () => {
      clearTimeout(reconnectTimer);
      clearTimeout(heartbeatTimer);
    };
    const emit = (event: WorkspaceStreamEvent) => {
      eventListeners.current.forEach((listener) => listener(event));
    };
    const bumpRefresh = () => {
      if (coalesced.current !== undefined || commands.current.some(compactWindowAction)) {
        refreshSoon();
        return;
      }
      revision.current += 1;
      void refresh();
    };
    const resetHeartbeat = () => {
      clearTimeout(heartbeatTimer);
      heartbeatTimer = setTimeout(() => {
        if (disposed) return;
        needsResync = true;
        setStreamHealthy(false);
        current?.close();
        current = null;
        scheduleReconnect();
      }, 25000);
    };
    const scheduleReconnect = () => {
      if (disposed) return;
      clearTimeout(reconnectTimer);
      const delay = Math.min(1000 * 2 ** Math.min(attempt, 4), 10000);
      attempt += 1;
      reconnectTimer = setTimeout(() => {
        if (!disposed) connect();
      }, delay);
    };
    const parseData = (raw: string): Record<string, unknown> => {
      try {
        const parsed: unknown = JSON.parse(raw);
        return typeof parsed === "object" && parsed !== null
          ? (parsed as Record<string, unknown>)
          : {};
      } catch {
        return {};
      }
    };
    const connect = () => {
      if (disposed) return;
      clearTimers();
      current?.close();
      const source = new EventSource("/api/events", { withCredentials: true });
      current = source;
      resetHeartbeat();

      source.addEventListener("ready", (ev) => {
        if (disposed || current !== source) return;
        attempt = 0;
        setStreamHealthy(true);
        resetHeartbeat();
        const readyId = ev.lastEventId ?? "";
        const event: WorkspaceStreamEvent = {
          id: readyId,
          type: "ready",
          data: parseData(String(ev.data ?? "")),
        };
        emit(event);
        if (!hasConnected) {
          hasConnected = true;
          bumpRefresh();
        } else if (needsResync) {
          needsResync = false;
          emit({ id: readyId, type: "reset", data: { reason: "reconnect" } });
          bumpRefresh();
        }
      });

      source.addEventListener("ping", () => {
        if (disposed || current !== source) return;
        setStreamHealthy(true);
        resetHeartbeat();
      });

      for (const kind of [
        "reset",
        "state",
        "session",
        "run",
        "operation",
        "attention",
        "bulk",
      ] as const) {
        source.addEventListener(kind, (ev) => {
          if (disposed || current !== source) return;
          resetHeartbeat();
          const event: WorkspaceStreamEvent = {
            id: ev.lastEventId ?? "",
            type: kind,
            data: parseData(String(ev.data ?? "")),
          };
          emit(event);
          bumpRefresh();
        });
      }

      source.onerror = () => {
        if (disposed || current !== source) return;
        needsResync = true;
        setStreamHealthy(false);
        clearTimeout(heartbeatTimer);
        source.close();
        if (current === source) current = null;
        scheduleReconnect();
      };
    };

    const onVisible = () => {
      if (document.hidden || disposed) return;
      if (!current) {
        attempt = 0;
        connect();
      } else {
        bumpRefresh();
      }
    };
    connect();
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      disposed = true;
      clearTimers();
      document.removeEventListener("visibilitychange", onVisible);
      current?.close();
      current = null;
      setStreamHealthy(false);
    };
  }, [refresh, streamReady, commands, refreshSoon]);

  usePoll(refresh, 2500, [refresh, streamHealthy], {
    cadence: "interval",
    enabled: !streamHealthy,
  });

  const execute = useCallback<Execute>(
    async (draft, { success, onError } = {}) => {
      const command = draft;
      const snapshotsBefore = snapshots.current;
      let appliedState = false;
      commands.add(command);
      try {
        const result = await sendCommand<CommandResult>(draft);
        if (compactWindowAction(draft)) {
          refreshSoon();
          appliedState = true;
          if (success) notify(success);
          return result;
        }
        // A poll or mutation applied meanwhile may hold a newer snapshot.
        // Selection callbacks need a fresh read that includes this mutation.
        revision.current += 1;
        if (
          commands.current.length === 1 &&
          snapshots.current === snapshotsBefore &&
          result.state
        ) {
          setState(result.state);
          setConnectionError(null);
          appliedState = true;
        } else {
          await refresh();
          appliedState = true;
        }
        if (success) notify(success);
        return result;
      } catch (error) {
        const message = errorMessage(error, "The command could not be completed.");
        if (onError) onError(message, error);
        else notify(message, "error");
        return null;
      } finally {
        snapshots.current += 1;
        commands.remove(command);
        if (!appliedState && commands.current.length === 0) void refresh();
      }
    },
    [commands, notify, refresh, sendCommand, refreshSoon],
  );

  const pendingFor = (match: (command: CommandDraft) => boolean) => inFlight.some(match);
  const stillWorkingFor = (match: (command: CommandDraft) => boolean) =>
    inFlight.some((command) => commands.isSlow(command) && match(command));
  const matchesTarget = (command: CommandDraft, target: PendingTarget) => {
    const current = targets(command, state);
    return Object.entries(target).some(
      ([key, value]) => value !== undefined && value === Reflect.get(current, key),
    );
  };
  const pendingTarget = (target: PendingTarget) =>
    pendingFor((command) => matchesTarget(command, target));
  const stillWorkingTarget = (target: PendingTarget, type?: CommandDraft["type"]) =>
    stillWorkingFor(
      (command) => (!type || command.type === type) && matchesTarget(command, target),
    );
  return {
    state,
    profileLabels,
    connectionError,
    refresh,
    streamHealthy,
    subscribeEvent,
    execute,
    notify,
    inFlight,
    pendingFor,
    pendingTarget,
    stillWorkingFor,
    stillWorkingTarget,
  };
}

export const ClientContext = createContext<ReturnType<typeof useWorkspaceClient> | null>(null);
export function useClient() {
  const client = useContext(ClientContext);
  if (!client) throw new Error("Workspace client is unavailable.");
  return client;
}
export function controlPendingFor(command: CommandDraft, sessionId: string) {
  return (
    controlTransitions.has(command.type) &&
    "sessionId" in command &&
    command.sessionId === sessionId
  );
}

export function useCommand(match: (command: CommandDraft) => boolean) {
  const { execute, pendingFor, stillWorkingFor } = useClient();
  const [error, setError] = useState("");
  const run: Execute = (command, options = {}) => {
    setError("");
    return execute(command, { onError: setError, ...options });
  };
  return { run, busy: pendingFor(match), stillWorking: stillWorkingFor(match), error, setError };
}
