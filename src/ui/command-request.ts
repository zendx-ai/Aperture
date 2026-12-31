import type { Command } from "../shared/types.ts";
import { ApiError, requestJson } from "./request.ts";

type DistributiveOmit<T, K extends PropertyKey> = T extends unknown ? Omit<T, K> : never;
export type CommandDraft = DistributiveOmit<Command, "requestId">;

function prepareCommand(
  draft: CommandDraft,
  requests: Map<string, string>,
): { command: Command; requestKey?: string } {
  switch (draft.type) {
    case "profile.enginePolicy":
    case "profile.keep":
    case "session.act":
    case "session.batch":
    case "session.capture.export":
    case "session.recover":
    case "session.evaluate":
    case "session.pick":
    case "session.attach":
    case "profile.open":
    case "outcome.reconcile":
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
    case "proposal.create":
    case "proxy.create":
    case "proxy.paste":
    case "proxy.rotate":
    case "profile.bulk":
    case "template.instantiate":
    case "profile.purge":
    case "cookie.import":
    case "profile.importCsv":
    case "retention.prune":
    case "extension.import":
    case "extension.pin":
    case "sync.create":
    case "sync.dispatch":
    case "schedule.save":
    case "schedule.setEnabled":
    case "schedule.triggerNow":
    case "device.bind":
    case "device.unbind": {
      const requestKey = JSON.stringify(draft);
      const requestId = requests.get(requestKey) ?? crypto.randomUUID();
      requests.set(requestKey, requestId);
      return { command: { ...draft, requestId }, requestKey };
    }
    default:
      return { command: { ...draft } };
  }
}

export function createCommandSender(
  path = "/api/command",
  options: { stillWorkingMs?: number; onStillWorking?: (command: CommandDraft) => void } = {},
) {
  const requests = new Map<string, string>();
  return async function send<T>(draft: CommandDraft): Promise<T> {
    const { command, requestKey } = prepareCommand(draft, requests);
    const timer = setTimeout(
      () => options.onStillWorking?.(draft),
      options.stillWorkingMs ?? 30_000,
    );
    try {
      const result = await requestJson<T>(
        path,
        { method: "POST", body: JSON.stringify(command) },
        {
          kind: "command",
        },
      );
      if (requestKey) requests.delete(requestKey);
      return result;
    } catch (error) {
      if (requestKey && error instanceof ApiError && error.definiteResponse)
        requests.delete(requestKey);
      throw error;
    } finally {
      clearTimeout(timer);
    }
  };
}
