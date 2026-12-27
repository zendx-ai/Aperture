import type { BrowserAction, Observation } from "../shared/types";
import { collectionSelectors } from "./collection-presets";
import type { CommandDraft } from "./client";
import { query } from "./client";
import {
  type WindowPlan,
  resolveControl,
  type CommandSource,
  type WindowIntent,
} from "./window-command";
import { assertTarget, expectedTarget, type Tile } from "./window-model";

type Operation = { tile: Tile; command: CommandDraft };
export type Plan = {
  tiles: Tile[];
  title: string;
  completion?: string;
  operations: Operation[];
  review: boolean;
  labels?: string[];
  collection?: boolean;
  control?: ReviewedControl;
  scrolling?: boolean;
};
export type WindowSnapshot = { tiles: Tile[]; selected: number | null };

export function windowAction(tile: Tile, action: BrowserAction): CommandDraft {
  return { type: "session.act", sessionId: tile.id, expectedTarget: expectedTarget(tile), action };
}
export const windowCollectionLimit = 100;
export function collectionCommand(
  tile: Tile,
  source: Extract<WindowIntent, { kind: "collect" }>["source"],
): CommandDraft {
  return {
    type: "session.extract",
    sessionId: tile.id,
    expectedTarget: expectedTarget(tile),
    input: {
      selector: collectionSelectors[source],
      limit: windowCollectionLimit,
      name: (tile.name + " · " + source).slice(0, 160),
    },
  };
}
function simpleAction(
  action: Exclude<
    WindowIntent,
    { kind: "click" | "fill" | "hover" | "select" | "collect" | "scroll" | "wait" | "check" }
  >,
  tile: Tile,
): [string, BrowserAction] {
  switch (action.kind) {
    case "back":
      return ["Go back", { type: "back" }];
    case "forward":
      return ["Go forward", { type: "forward" }];
    case "reload":
      return ["Reload page", { type: "reload" }];
    case "newTab":
      return ["Open a new tab", { type: "newPage" }];
    case "navigate":
      return ["Open " + action.url, { type: "navigate", url: action.url }];
    case "nextTab":
    case "previousTab": {
      const pages = tile.session.pages;
      const index = pages.findIndex((p) => p.id === tile.pageId);
      if (pages.length < 2 || index < 0) throw new Error("This window has no other tab.");
      const next =
        pages[(index + (action.kind === "nextTab" ? 1 : -1) + pages.length) % pages.length];
      return ["Switch tab", { type: "switchPage", pageId: next.id }];
    }
    default:
      throw new Error("Choose a different command.");
  }
}

type ReviewedControl = {
  source: CommandSource;
  requestedLabel: string;
  kind: "click" | "fill" | "hover" | "select";
  ref: string;
  name: string;
  tag: string;
  type?: string;
  role: string;
  origin: string;
};
async function inspect(tile: Tile, live: () => WindowSnapshot, signal: AbortSignal) {
  signal.throwIfAborted();
  assertTarget(tile, live().tiles);
  const result = await query(
    {
      type: "session.observe",
      sessionId: tile.id,
      pageId: tile.pageId,
      interactiveOnly: true,
      maxElements: 500,
      omitState: true,
    },
    signal,
  );
  signal.throwIfAborted();
  assertTarget(tile, live().tiles);
  const observation = result.data.observation;
  if (
    !observation ||
    observation.pageId !== tile.pageId ||
    observation.revision !== tile.revision ||
    observation.dialog
  )
    throw new Error("The page changed. Inspect it and try again.");

  return observation;
}

// Optional context is deliberately restricted to the selected top document.
// Review every label before any are sent. Values and screenshots stay out.
export async function inspectForPlanning(
  tile: Tile,
  live: () => WindowSnapshot,
  signal: AbortSignal,
) {
  const observation = await inspect(tile, live, signal);
  const origin = URL.parse(observation.url)?.origin;
  if (!origin || origin === "null") return [];
  const labels = observation.elements
    .filter(
      (el) =>
        !el.sensitive &&
        el.name !== el.tag &&
        el.frame &&
        !el.frame.path.length &&
        el.frame.origin === origin &&
        !["password", "email", "tel", "hidden", "file"].includes(el.type ?? "") &&
        !/password|passcode|verification|one.time|secret|token|cvv|otp|密码|验证码|@|:\/\//i.test(
          el.name,
        ),
    )
    .map((el) => el.name.trim())
    .filter((name) => name && name.length <= 100);
  return [...new Set(labels)].slice(0, 24);
}

function reviewControl(
  observation: Observation,
  label: string,
  kind: ReviewedControl["kind"],
  source: CommandSource,
): ReviewedControl {
  if (
    observation.truncated ||
    observation.coverage?.excludedOrigins?.length ||
    observation.coverage?.unavailableFrames?.length
  ) {
    throw new Error(
      "Only part of this page was inspected. Open it in Browser to choose the control.",
    );
  }
  const control = resolveControl(observation.elements, label, kind, source);
  const origin = URL.parse(observation.url)?.origin;
  if (
    !origin ||
    origin === "null" ||
    !control.frame ||
    control.frame.path.length ||
    control.frame.origin !== origin
  ) {
    throw new Error(
      "Open Browser to interact directly with embedded controls or a different site.",
    );
  }
  // Keep the reviewed identity, never an input's current value.
  const { ref, name, tag, type, role } = control;
  return { kind, ref, name, tag, type, role, origin, source, requestedLabel: label };
}

// A site can repurpose the same DOM node without a document navigation.
// Re-observe the operator's reviewed label and require the same unique node.
export async function recheckControl(
  tile: Tile,
  previous: ReviewedControl,
  live: () => WindowSnapshot,
  signal: AbortSignal,
) {
  const observation = await inspect(tile, live, signal);
  const current = reviewControl(
    observation,
    previous.requestedLabel,
    previous.kind,
    previous.source,
  );
  if (
    current.ref !== previous.ref ||
    current.name !== previous.name ||
    current.origin !== previous.origin ||
    current.role !== previous.role ||
    current.type !== previous.type ||
    current.tag !== previous.tag
  )
    throw new Error("The reviewed control changed. Check the window and review again.");
  if (!observation.snapshotId || observation.cacheStatus === "full_uncached")
    throw new Error("This page cannot retain a control review. Open it in Browser.");
  return observation.snapshotId;
}

export async function preparePlan(
  { numbers, action }: WindowPlan,
  source: WindowSnapshot,
  live: () => WindowSnapshot,
  signal: AbortSignal,
  reportTarget: (targets: Tile[]) => void,
  guard: (tile: Tile) => void,
  input: CommandSource,
): Promise<Plan> {
  const tiles = numbers.map((number) => source.tiles.find((tile) => tile.number === number)!);
  const first = tiles[0];
  reportTarget(tiles);
  if (action.kind === "focus") {
    if (!live().tiles.some((t) => t.number === first.number && t.id === first.id))
      throw new Error("This window has closed.");
    return { tiles, title: "Selected window " + first.number, operations: [], review: false };
  }
  for (const tile of tiles) guard(tile);
  if (action.kind === "scroll") {
    const { x, y } = action;
    return {
      tiles,
      scrolling: true,
      title: "Scrolled " + (y > 0 ? "down" : y < 0 ? "up" : x < 0 ? "left" : "right"),
      operations: tiles.map((tile) => ({
        tile,
        command: windowAction(tile, { type: "scroll", x, y }),
      })),
      review: false,
    };
  }
  if (action.kind === "collect") {
    return {
      tiles,
      title:
        "Collect " + action.source + " · up to " + windowCollectionLimit + " records per window",
      operations: tiles.map((tile) => ({ tile, command: collectionCommand(tile, action.source) })),
      review: true,
      collection: true,
    };
  }
  if (action.kind === "wait" || action.kind === "check") {
    if (!action.text.trim()) throw new Error("Enter the exact text to look for.");
    return {
      tiles,
      title: "Found “" + action.text + "”",
      review: false,
      operations: tiles.map((tile) => ({
        tile,
        command: windowAction(tile, {
          type: "wait",
          condition: { text: action.text, state: "visible" },
          timeoutMs: action.kind === "check" ? 750 : 10000,
        }),
      })),
    };
  }
  if (action.kind === "inspect") {
    const labels: string[] = [];
    let limited = false;
    for (const tile of tiles) {
      guard(tile);
      const observation = await inspect(tile, live, signal);
      const names = [
        ...new Set(
          observation.elements
            .filter((el) => !el.sensitive)
            .map((item) => item.name.trim())
            .filter(Boolean),
        ),
      ];
      limited ||= !!observation.truncated || names.length > 16;
      const prefix = tiles.length > 1 ? "Window " + tile.number + " · " : "";
      for (const name of names.slice(0, 16)) labels.push(prefix + name);
      if (!names.length && tiles.length > 1) labels.push(prefix + "No named controls");
    }
    return {
      tiles,
      title: !labels.length
        ? "No named controls in this view"
        : limited
          ? "Named controls · partial view"
          : "Named controls",
      labels,
      operations: [],
      review: false,
    };
  }
  if ("label" in action) {
    guard(first);
    const observation = await inspect(first, live, signal);
    const control = reviewControl(observation, action.label, action.kind, input);
    const target = { ref: control.ref, revision: observation.revision };
    const command = windowAction(
      first,
      action.kind === "fill"
        ? { type: "fill", text: action.text, ...target }
        : action.kind === "select"
          ? { type: "select", labels: [action.option], ...target }
          : { type: action.kind, ...target },
    );
    const name = "“" + control.name + "”";
    const [title, completion] =
      action.kind === "fill"
        ? ["Type “" + action.text + "” into " + name, "Typed into " + name]
        : action.kind === "select"
          ? ["Choose “" + action.option + "” in " + name, "Selected an option in " + name]
          : action.kind === "hover"
            ? ["Hover over " + name, "Hovered over " + name]
            : ["Click " + name, "Clicked " + name];
    return {
      tiles,
      title,
      completion,
      control,
      operations: [{ tile: first, command }],
      review: true,
    };
  }
  const [title, operation] = simpleAction(action, first);
  return {
    tiles,
    title,
    completion: action.kind === "navigate" ? "Opened page" : undefined,
    operations: [{ tile: first, command: windowAction(first, operation) }],
    review: ["navigate", "back", "forward", "reload"].includes(action.kind),
  };
}
