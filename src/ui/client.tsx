import {
  createContext,
  useContext,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { Command, CommandResult, WorkspaceState } from "../shared/types";
import { errorMessage, usePoll } from "./common";
import { ApiError, requestJson } from "./request";

type DistributiveOmit<T, K extends PropertyKey> = T extends unknown ? Omit<T, K> : never;
export type CommandDraft = DistributiveOmit<Command, "requestId">;
export type ExecuteOptions = { success?: string; onError?: (message: string) => void };
export type Execute = (
  command: CommandDraft,
  options?: ExecuteOptions,
) => Promise<CommandResult | null>;

function prepareCommand(
  draft: CommandDraft,
  requests: Map<string, string>,
): { command: Command; requestKey?: string } {
  switch (draft.type) {
    case "profile.enginePolicy":
    case "task.save":
    case "task.archive":
    case "run.start":
    case "run.repeat":
    case "run.pause":
    case "run.cancel":
    case "run.resume":
    case "run.accept":
    case "run.export":
    case "session.bind":
    case "proposal.create": {
      const requestKey = JSON.stringify(draft);
      const requestId = requests.get(requestKey) ?? crypto.randomUUID();
      requests.set(requestKey, requestId);
      return { command: { ...draft, requestId }, requestKey };
    }
    default:
      return { command: { ...draft } };
  }
}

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
      | "session.observe";
  }
>;
export async function query(command: QueryCommand, signal?: AbortSignal) {
  const read = () =>
    requestJson<CommandResult>("/api/command", {
      method: "POST",
      body: JSON.stringify(command),
      signal,
    });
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
  | "browser"
  | "tasks"
  | "collections"
  | "operations"
  | "artifacts"
  | "checkpoints"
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
  let current: readonly Command[] = [];
  const listeners = new Set<() => void>();
  const publish = (next: readonly Command[]) => {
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
    add: (command: Command) => publish([...current, command]),
    remove: (command: Command) => publish(current.filter((item) => item !== command)),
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
  const taskRequests = useRef(new Map<string, string>());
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
      const { command, requestKey } = prepareCommand(draft, taskRequests.current);
      const snapshotsBefore = snapshots.current;
      commands.add(command);
      try {
        const result = await requestJson<CommandResult>(
          "/api/command",
          {
            method: "POST",
            body: JSON.stringify(command),
          },
          {},
        );
        // A poll or mutation applied meanwhile may hold a newer snapshot.
        // Selection callbacks need a fresh read that includes this mutation.
        revision.current += 1;
        if (commands.current.length === 1 && snapshots.current === snapshotsBefore)
          setState(result.state);
        else await refresh();
        if (requestKey) taskRequests.current.delete(requestKey);
        setConnectionError(null);
        if (success) notify(success);
        return result;
      } catch (error) {
        const message = errorMessage(error, "The command could not be completed.");
        if (onError) onError(message);
        else notify(message, "error");
        return null;
      } finally {
        snapshots.current += 1;
        commands.remove(command);
        if (commands.current.length === 0) void refresh();
      }
    },
    [commands, notify, refresh],
  );

  const pendingFor = (match: (command: Command) => boolean) => inFlight.some(match);
  return {
    state,
    connectionError,
    refresh,
    execute,
    notify,
    inFlight,
    pendingFor,
    busy: inFlight.length > 0,
  };
}

export const ClientContext = createContext<ReturnType<typeof useWorkspaceClient> | null>(null);
export function useClient() {
  const client = useContext(ClientContext);
  if (!client) throw new Error("Workspace client is unavailable.");
  return client;
}
export function controlPendingFor(command: Command, sessionId: string) {
  return (
    controlTransitions.has(command.type) &&
    "sessionId" in command &&
    command.sessionId === sessionId
  );
}

export function useCommand(match: (command: Command) => boolean) {
  const { execute, pendingFor } = useClient();
  const [error, setError] = useState("");
  const run: Execute = (command, options = {}) => {
    setError("");
    return execute(command, { onError: setError, ...options });
  };
  return { run, busy: pendingFor(match), error, setError };
}
