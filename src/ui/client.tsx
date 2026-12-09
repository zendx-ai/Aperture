import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { CommandResult, WorkspaceState } from "../shared/types";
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

export function useWorkspaceClient(notify: Notify) {
  useEffect(initializeBootstrap, []);
  const [state, setState] = useState<WorkspaceState | null>(null);
  const [connectionError, setConnectionError] = useState<string | null>(null);
  const [commands] = useState(commandList);
  const inFlight = useSyncExternalStore(commands.subscribe, commands.snapshot);
  const revision = useRef(0);
  // Counts applied polls and settled mutations, which may supersede a command response.
  const snapshots = useRef(0);
  const refreshInFlight = useRef<Promise<void> | null>(null);
  const [sendCommand] = useState(() =>
    createCommandSender("/api/command", { onStillWorking: commands.markSlow }),
  );
  const refresh = useCallback(() => {
    if (refreshInFlight.current) return refreshInFlight.current;
    let ticket = revision.current;
    const read = () => requestJson<WorkspaceState>("/api/state", {});
    refreshInFlight.current = (async () => {
      try {
        let next: WorkspaceState;
        do {
          ticket = revision.current;
          try {
            next = await read();
          } catch (error) {
            // A missing or expired cookie renews through the launch secret. Only
            // this read is retried; mutations are never replayed automatically.
            if (!(error instanceof ApiError && error.code === "AUTH_REQUIRED")) throw error;
            await bootstrapInterface();
            next = await read();
          }
        } while (ticket !== revision.current);
        snapshots.current += 1;
        setState(next);
        setConnectionError(null);
      } catch (error) {
        if (ticket === revision.current)
          setConnectionError(errorMessage(error, "The workspace could not be reached."));
      } finally {
        refreshInFlight.current = null;
      }
    })();
    return refreshInFlight.current;
  }, []);

  usePoll(refresh, 2500, [refresh], { cadence: "interval" });

  const execute = useCallback<Execute>(
    async (draft, { success, onError } = {}) => {
      const command = draft;
      const snapshotsBefore = snapshots.current;
      let appliedState = false;
      commands.add(command);
      try {
        const result = await sendCommand<CommandResult>(draft);
        // A poll or mutation applied meanwhile may hold a newer snapshot.
        // Selection callbacks need a fresh read that includes this mutation.
        revision.current += 1;
        if (
          commands.current.length === 1 &&
          snapshots.current === snapshotsBefore &&
          result.state
        ) {
          setState(result.state);
          appliedState = true;
        } else {
          await refresh();
          appliedState = true;
        }
        setConnectionError(null);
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
    [commands, notify, refresh, sendCommand],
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
    connectionError,
    refresh,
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
