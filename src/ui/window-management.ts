import { localizedManagement, startsAssignment } from "./voice-templates.ts";
import type { Proxy, WorkspaceState } from "../shared/types.ts";
import type { ExpectedProfile } from "../shared/commands.ts";
import type { Page, TaskSummary, TaskConfig } from "../shared/task.types.ts";
import type { CommandDraft, query } from "./client.tsx";
import { opensSpokenAddress, type CommandSource } from "./window-command.ts";
import { workflowSeparator } from "./window-workflow.ts";
import { engineSupportsDisplay } from "./engine-capabilities.ts";

export type ManagementIntent =
  | { kind: "launch"; profile: string }
  | { kind: "task"; task: string }
  | { kind: "assign"; profile: string; proxy: string; ip?: string };

export type ManagementReview = {
  title: string;
  details: string[];
  identifiers?: string[];
  button: string;
  completion: string;
  command: Extract<CommandDraft, { type: "session.start" | "profile.update" | "run.start" }> & {
    expectedProfile: ExpectedProfile;
  };
};

function savedName(text: string) {
  const name = text.trim();
  if (!name || name.length > 120 || /[@\\/:\n\r\u202a-\u202e\u2066-\u2069]/u.test(name))
    throw new Error("Use a saved name or ID. Never dictate a server address or credentials.");
  return name;
}

export function spokenIP(raw: string) {
  const value = raw
    .trim()
    .replace(/[.。!]$/, "")
    .replace(/\s+dot\s+|\s*[点點]\s*/gi, ".")
    .replace(/\s*\.\s*/g, ".");
  if (
    /^(?:(?:0|[1-9][0-9]{0,2})\.){3}(?:0|[1-9][0-9]{0,2})$/.test(value) &&
    value.split(".").every((part) => Number(part) <= 255)
  )
    return value;
  if (value.includes(":") && /^[\da-f:.]+$/i.test(value) && URL.parse("http://[" + value + "]/"))
    return value;
  throw new Error(
    "Include the full assigned IPv4 or IPv6 address. You can type it in the command box.",
  );
}

export function managementIntent(raw: string): ManagementIntent | null {
  const text = raw.trim();
  if (text.length > 1400) throw new Error("Keep commands under 1,400 characters.");
  // "Open profile dot example dot org" is an address, even if a saved
  // profile happens to be named "dot example dot org".
  if (opensSpokenAddress(text.split(workflowSeparator, 1)[0].trim())) return null;
  const request =
    /^(?:(?:assign|bind)\s+(?:the\s+)?(?:proxy|connection|static|dynamic|provider-managed)(?:\s+|$)|(?:start|launch|open|run)\s+(?:the\s+)?(?:profile|collection task|task)(?:\s+|$)|启动配置|打开配置|运行任务|運行任務|把[动静動靜])/i.test(
      text,
    );
  if (request && /(?:\s+then\s+|[；;]|然后|然後)/i.test(text))
    throw new Error("Use a separate request for each assignment, launch or saved task.");
  const launch =
    /^(?:(?:start|launch|open) (?:the )?profile\s+|(?:打开|打開|启动|啟動)配置(?:文件|檔)?\s*)(.+)$/i.exec(
      text,
    );
  if (launch) return { kind: "launch", profile: savedName(launch[1]) };
  const run =
    /^(?:(?:start|run) (?:the )?(?:collection )?task\s+|(?:运行|運行|执行|執行|启动|啟動)(?:采集|採集)?(?:任务|任務)[,， ]*)(.+)$/i.exec(
      text,
    );
  if (run) return { kind: "task", task: savedName(run[1]) };
  const assign =
    /^(?:assign|bind)\s+(?:the\s+)?(?:(static|dynamic|provider-managed)\s+)?(?:proxy|connection)\s+(.+?)\s+to\s+(?:the\s+)?profile\s+(.+?)(?:\s+with\s+(?:i\s*p(?: address)?\s*(?:of\s+)?)?(.+))?$/i.exec(
      text,
    ) ??
    /^(?:把|将|將)\s*(静态|动态|靜態|動態)(?:代理|连接|連接)\s*(.+?)\s*(?:分配给|分配給|绑定到|綁定到)配置(?:文件|檔)?\s*(.+?)(?:[，, ]*(?:地址|IP(?:地址)?)\s*(.+))?$/i.exec(
      text,
    );
  if (!assign) {
    const parts = localizedManagement(text);
    if (!parts) {
      if (
        /^(?:assign|bind)\b|^(?:把|将|將)\s*(?:静态|动态|靜態|動態)/i.test(text) ||
        startsAssignment(text)
      )
        throw new Error(
          "Choose a dynamic or static proxy. A static assignment needs the assigned IP. See Examples for both commands.",
        );
      if (request)
        throw new Error(
          "Use a saved profile or task name. Try “Start profile” or “Run task” followed by its name.",
        );
      return null;
    }
    if (parts.task) return { kind: "task", task: savedName(parts.task) };
    const profile = savedName(parts.profile);
    if (!parts.proxy) return { kind: "launch", profile };
    return {
      kind: "assign",
      proxy: savedName(parts.proxy),
      profile,
      ...(parts.ip ? { ip: spokenIP(parts.ip) } : {}),
    };
  }
  const [, mode, proxy, profile, address] = assign;
  if (!mode && !address)
    throw new Error(
      "Specify a static or dynamic proxy. Include the assigned IP for a static connection.",
    );
  const fixed = !mode || /^(?:static|静态|靜態)$/i.test(mode);
  if (fixed !== !!address)
    throw new Error(
      fixed
        ? "Include the assigned address with “with IP 203.0.113.7”."
        : "Use a static assignment to require an IP address.",
    );
  return {
    kind: "assign",
    proxy: savedName(proxy),
    profile: savedName(profile),
    ...(address ? { ip: spokenIP(address) } : {}),
  };
}

type Named = { name: string; id: string };
export function matchName<T extends Named>(
  items: T[],
  text: string,
  source: CommandSource,
  kind: string,
  active?: (item: T) => boolean,
) {
  const normalize = (s: string) => s.trim().normalize("NFC").toLowerCase().replace(/\s+/g, " ");
  const choices = [normalize(text)];
  if (source === "voice" && /[^.。][.。]$/u.test(text)) choices.push(normalize(text.slice(0, -1)));
  const found = items.filter(
    (item) => choices.includes(normalize(item.name)) || choices.includes(normalize(item.id)),
  );
  const eligible = active ? found.filter(active) : found;
  const matches = eligible.length ? eligible : found;
  if (!matches.length)
    throw new Error("No saved " + kind + " matches that name. Use its exact name or ID.");
  if (matches.length !== 1)
    throw new Error("More than one " + kind + " matches. Use the exact ID.");
  return matches[0];
}

// A partial inventory cannot establish uniqueness. Verify every page including
// the total, cursor progress and duplicate IDs before presenting a review.
async function complete<T extends Named>(
  initial: T[],
  count: number,
  load: (cursor?: string) => Promise<Page<T> | undefined>,
  signal: AbortSignal,
) {
  if (initial.length === count) return initial;
  const seen = new Set<string>();
  const all: T[] = [];
  let cursor: string | undefined;
  do {
    signal.throwIfAborted();
    const page = await load(cursor);
    if (
      !page ||
      page.total !== count ||
      !page.items.length ||
      page.items.some((item) => seen.has(item.id))
    )
      break;
    for (const item of page.items) seen.add(item.id);
    all.push(...page.items);
    cursor = page.nextCursor;
  } while (cursor && all.length < count);
  signal.throwIfAborted();
  if (cursor || all.length !== count || seen.size !== count)
    throw new Error("The inventory changed. Check the saved entries and try again.");
  return all;
}

function describe(proxy: Proxy) {
  return (
    proxy.name +
    " · " +
    proxy.scheme +
    "://" +
    (proxy.host.includes(":") ? "[" + proxy.host + "]" : proxy.host) +
    ":" +
    proxy.port +
    " · revision " +
    proxy.revision
  );
}

// Match the Run's query overrides. Preserve field names and non-private
// filters. A review never needs raw form values, file IDs or record data.
function recipeDetails(config: TaskConfig) {
  const { source, allowedOrigins, limits, collection } = config;
  const url = new URL(source.url);
  for (const [key, parameter] of Object.entries(source.queryBindings ?? {}))
    url.searchParams.set(key, config.parameters[parameter]);
  for (const key of new Set(url.searchParams.keys())) {
    const values = url.searchParams.getAll(key);
    if (
      !/^(region|country|locale|language|lang|page|limit|sort|order|category|market)$/i.test(key) ||
      values.some((v) => !/^[\p{L}\p{N} _.-]{0,48}$/u.test(v))
    )
      url.searchParams.set(key, "hidden");
  }
  url.username = "";
  url.password = "";
  if (url.hash) url.hash = "hidden";
  const fields = collection.fields.map((field) => field.name).join(", ");
  const info = [
    "Start page · " + url.href,
    "Allowed sites · " + allowedOrigins.join(", "),
    "Collect " +
      fields +
      " · up to " +
      limits.maxRecords +
      " records from " +
      limits.maxPages +
      " pages.",
  ];
  if (config.capture) {
    const mode = config.capture.captureBodies ?? "none";
    const scope =
      mode === "none"
        ? "metadata only"
        : mode === "documents"
          ? "eligible public documents"
          : "eligible public documents and data responses";
    info.push("Archive " + scope + " in Artifacts on completion.");
  }
  if (collection.detail)
    info.push(
      "Open up to " +
        limits.maxDetails +
        " detail pages for " +
        collection.detail.fields.map((field) => field.name).join(", ") +
        ".",
    );
  const bindings = source.bindings ?? [];
  const actions = [];
  for (const { value } of bindings) {
    switch (value.kind) {
      case "file":
        actions.push("upload a saved file (" + value.sizeBytes + " bytes)");
        break;
      case "parameter":
        actions.push("enter a saved parameter");
        break;
      case "record":
        actions.push("enter a value from a prior run");
        break;
      case "text":
        actions.push("enter saved text");
        break;
    }
  }
  if (source.applyFilter) actions.push("click the saved filter control");
  const paging = collection.next.kind;
  if (paging !== "none")
    actions.push(
      paging === "next-link"
        ? "follow page links"
        : paging === "load-more"
          ? "click Load more"
          : "click the next-page button",
    );
  if (actions.length) info.push("Saved actions · " + actions.join(", ") + ".");
  if (url.search || url.hash)
    info.push("Saved query values apply. Some values are hidden here. Review them in Tasks.");
  info.push(
    "Time limit · " +
      limits.activeSeconds +
      " active seconds. Authorization expires in " +
      limits.authorizationSeconds +
      " seconds.",
  );
  return info;
}

export async function reviewManagement(
  intent: ManagementIntent,
  state: WorkspaceState,
  source: CommandSource,
  signal: AbortSignal,
  read: typeof query,
): Promise<ManagementReview> {
  signal.throwIfAborted();
  let task: TaskSummary | undefined;
  if (intent.kind === "task") {
    const tasks = await complete(
      state.tasks,
      state.taskCount,
      async (cursor) =>
        (await read({ type: "task.list", input: { cursor, limit: 500 }, omitState: true }, signal))
          .data.tasks,
      signal,
    );
    task = matchName(tasks, intent.task, source, "task", (item) => !item.archived);
    if (task.archived) throw new Error("Restore this task before starting it.");
  }
  const profile =
    intent.kind === "task"
      ? state.profiles.find((p) => p.id === task?.profileId)
      : matchName(
          state.profiles,
          intent.profile,
          source,
          "profile",
          (item) => !item.disposable && !item.trashedAt && !item.purging,
        );
  if (!profile || profile.disposable || profile.trashedAt || profile.purging)
    throw new Error("Choose a saved, active profile.");
  if (
    state.sessions.some(
      (s) =>
        s.profileId === profile.id &&
        (s.cleanupPending || s.status === "running" || s.status === "starting"),
    )
  )
    throw new Error("Stop this profile before starting a new operation.");
  if (intent.kind === "launch" && state.capacity?.unavailable)
    throw new Error("Review the session limit in Settings.");
  if (
    intent.kind === "launch" &&
    state.settings.maxSessions > 0 &&
    state.sessions.filter(
      (s) => s.cleanupPending || s.status === "running" || s.status === "starting",
    ).length >= state.settings.maxSessions
  )
    throw new Error(
      "At capacity. Stop a session or increase Local capacity in Settings before starting another profile.",
    );
  const proxies =
    profile.proxyId || intent.kind === "assign"
      ? await complete(
          state.proxies,
          state.proxyCount,
          async (cursor) =>
            (await read({ type: "proxy.list", cursor, limit: 500, omitState: true }, signal)).data
              .proxies,
          signal,
        )
      : [];
  const current = proxies.find((item) => item.id === profile.proxyId);
  if (profile.proxyId && !current)
    throw new Error("The saved connection is unavailable. Review the profile in Browser.");
  const expectedProfile: ExpectedProfile = {
    id: profile.id,
    updatedAt: profile.updatedAt,
    ...(current ? { proxyId: current.id, proxyRevision: current.revision } : {}),
  };
  const identifiers = ["Profile · " + profile.id];
  if (current) identifiers.push("Current connection · " + current.id);
  const details = [
    "Profile “" + profile.name + "” · " + profile.engine,
    "Current connection · " +
      (current ? describe(current) : "Direct") +
      (profile.expectedProxyIp ? " · required IP " + profile.expectedProxyIp : ""),
  ];
  if (profile.strictProxy) details.push("Strict country checks remain enabled.");
  if (intent.kind === "assign") {
    const proxy = matchName(proxies, intent.proxy, source, "connection");
    if (profile.expectedProxyIp && !intent.ip)
      throw new Error(
        "This profile has a required IP. Review that rule in the profile editor before switching to a dynamic connection.",
      );
    identifiers.push("New connection · " + proxy.id);
    details.push("New connection · " + describe(proxy));
    details.push(
      intent.ip
        ? "Require " + intent.ip + " at launch. Later IP changes do not stop a running browser."
        : "The provider determines the exit IP. This does not change its rotation settings.",
    );
    return {
      title: intent.ip
        ? "Require IP " + intent.ip + " for " + profile.name
        : "Assign provider-managed connection",
      details,
      identifiers,
      button: "Save assignment",
      completion:
        "Saved connection for " +
        profile.name +
        (intent.ip ? ". The IP will be checked at the next launch." : "."),
      command: {
        type: "profile.update",
        profileId: profile.id,
        expectedProfile,
        input: {
          proxyId: proxy.id,
          ...(intent.ip ? { expectedProxyIp: intent.ip } : {}),
          proxyGuard: {
            ...(current ? { assignedId: current.id } : {}),
            ...(profile.expectedProxyIp ? { expectedProxyIp: profile.expectedProxyIp } : {}),
            selectedId: proxy.id,
            revision: proxy.revision,
          },
        },
      },
    };
  }
  if (task) {
    const detail = (await read({ type: "task.get", taskId: task.id, omitState: true }, signal)).data
      .task;
    signal.throwIfAborted();
    if (
      !detail ||
      detail.id !== task.id ||
      detail.revision !== task.revision ||
      detail.archived ||
      detail.config.profileId !== profile.id
    )
      throw new Error("This task changed. Review the current configuration in Tasks.");
    identifiers.push("Task · " + task.id);
    details.push("Recipe revision " + task.revision, ...recipeDetails(detail.config));
    details.push("Queuing starts an independent Run. Monitor or cancel it in Tasks.");
    return {
      title: "Run “" + task.name + "”",
      details,
      identifiers,
      button: detail.config.capture ? "Queue run and archive evidence" : "Queue run",
      completion: "Run queued. Follow its progress in Tasks.",
      command: {
        type: "run.start",
        taskId: task.id,
        expectedProfile,
        input: { taskRevision: task.revision },
        ...(detail.config.capture ? { captureRevision: task.revision } : {}),
      },
    };
  }
  details.push("Opens " + (profile.startUrl || "a new tab"));
  return {
    title: "Start “" + profile.name + "”",
    details,
    identifiers,
    button: "Start browser",
    completion: "Started " + profile.name,
    command: {
      type: "session.start",
      profileId: profile.id,
      expectedProfile,
      ...(engineSupportsDisplay(state.engines, profile.engine, "headless")
        ? { display: "headless" as const }
        : {}),
    },
  };
}
