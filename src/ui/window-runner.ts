import type { CommandDraft, PendingTarget } from "./client";
import type { CommandResult, Session } from "../shared/types";
import {
  preparePlan,
  recheckControl,
  windowCollectionLimit,
  type Plan,
  type WindowSnapshot,
} from "./window-actions";
import { assertTarget, expectedTarget, type Tile } from "./window-model";
import { sameWindow, type CommandSource, type WindowPlan } from "./window-command";
import { describeStep } from "./window-workflow";
import type { ManagementReview } from "./window-management";

export type Review = {
  tiles: Tile[];
  title: string;
  details: string[];
  button: string;
  steps?: string[];
  goal?: string;
  identifiers?: string[];
  canEdit?: boolean;
};
export type Progress = { title: string; tiles: Tile[] };
type SavedResult = {
  number: number;
  id: string;
  added: number;
  duplicates: number;
  completeness: string;
  limit: boolean;
  omitted: boolean;
};
export type StepLog = {
  total: number;
  completed: number;
  sent: string[];
  receipt?: Feedback;
  rejection?: string;
};
export function stepSummary(log: StepLog) {
  const last = log.sent.at(-1);
  return (
    (log.completed && log.total > 1
      ? "Completed " + log.completed + " of " + log.total + " steps. "
      : "") + (last ? "Last confirmed action · " + last + ". " : "")
  );
}
export type Feedback = {
  run?: { taskId: string; runId: string };
  profileId?: string;
  message: string;
  advice?: boolean;
  stopped?: boolean;
  failed?: boolean;
  labels?: string[];
  saved?: SavedResult[];
};
export type Turn = {
  signal: AbortSignal;
  live: () => WindowSnapshot;
  available: (target: PendingTarget) => void;
  review: (prompt: Review) => Promise<void>;
  progress: (value: Progress) => void;
  send: (command: CommandDraft) => Promise<CommandResult>;
  refresh: (id: string) => void;
  select: (tile: Tile) => void;
  opened: (id: string) => void;
  saved: SavedResult[];
  log: StepLog;
};
export function windowNames(tiles: Tile[]) {
  if (!tiles.length) return "Workspace";
  return (
    (tiles.length === 1 ? "Window " : "Windows ") + tiles.map((tile) => tile.number).join(", ")
  );
}

function guard(turn: Turn, tile: Tile) {
  turn.signal.throwIfAborted();
  turn.available({ sessionId: tile.id });
  assertTarget(tile, turn.live().tiles);
}

export async function runManagement(turn: Turn, plan: ManagementReview): Promise<Feedback> {
  const { command, title, details, button, completion } = plan;
  const target = {
    profileId: command.expectedProfile.id,
    taskId: command.type === "run.start" ? command.taskId : undefined,
    proxyId: command.type === "profile.update" ? (command.input.proxyId ?? undefined) : undefined,
  };
  turn.available(target);
  await turn.review({
    tiles: [],
    title,
    details,
    identifiers: plan.identifiers,
    button,
    canEdit: true,
  });
  turn.signal.throwIfAborted();
  turn.available(target);
  turn.progress({
    title:
      command.type === "session.start"
        ? "Starting browser"
        : command.type === "run.start"
          ? "Queuing run"
          : "Saving assignment",
    tiles: [],
  });
  const result = await turn.send(command);
  turn.log.sent.push(completion);
  turn.log.receipt =
    command.type === "run.start" && result.data.run
      ? { message: completion, run: { taskId: command.taskId, runId: result.data.run.id } }
      : command.type === "profile.update"
        ? { message: completion, profileId: command.profileId }
        : { message: completion };
  if (command.type === "session.start" && result.data.session && !turn.signal.aborted)
    turn.opened(result.data.session.id);
  return turn.log.receipt;
}

function destinations(tiles: Tile[]) {
  return tiles.map(
    (tile) =>
      "Window " +
      tile.number +
      " · " +
      tile.name +
      " · " +
      (URL.parse(tile.url)?.origin ?? "New tab"),
  );
}

function stepPrompt(plan: Plan): Review {
  return {
    tiles: plan.tiles,
    title: plan.title,
    details: destinations(plan.tiles),
    button: plan.collection
      ? "Collect records"
      : plan.control?.kind === "fill"
        ? "Type in window " + plan.tiles[0].number
        : "Confirm action",
  };
}

function record(turn: Turn, tile: Tile, result: CommandResult) {
  const { collection, added = 0, duplicates = 0 } = result.data;
  if (!collection)
    throw new Error("The collection receipt is unavailable. Check Collections before retrying.");
  turn.saved.push({
    id: collection.id,
    number: tile.number,
    added,
    duplicates,
    completeness: collection.textClipped ? "Text clipped" : collection.completeness,
    omitted: !!collection.omittedByReadLimit,
    limit: added + duplicates >= windowCollectionLimit,
  });
}

// Continue only from the document returned by our own navigation. Never bind
// a plan to the latest page merely because a window number still exists.
async function afterNavigation(
  turn: Turn,
  prior: Tile,
  session: Session | undefined,
): Promise<Tile> {
  const page = session?.pages.find((item) => item.id === session.activePageId);
  if (
    !page ||
    !session ||
    session.id !== prior.id ||
    session.generation !== prior.generation ||
    session.control !== "human" ||
    session.status !== "running" ||
    session.dialog ||
    session.external ||
    session.cleanupPending
  )
    throw new Error(
      "The navigation result could not be verified. Check the window before continuing.",
    );
  const next = {
    ...prior,
    session,
    page,
    pageId: page.id,
    url: page.url,
    revision: page.revision ?? 0,
  };
  // State delivery can lag the command response by a React render.
  for (let n = 0; n < 30; n++) {
    turn.signal.throwIfAborted();
    const live = turn.live().tiles.find((tile) => tile.id === prior.id);
    if (sameWindow(next, live)) return next;
    if (!sameWindow(prior, live)) break;
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
  throw new Error(
    "Couldn’t verify the final page. Check the window for redirects before continuing.",
  );
}

async function dispatch(turn: Turn, plan: Plan, progress: Progress): Promise<Session | undefined> {
  for (const { tile } of plan.operations) guard(turn, tile);
  turn.progress(progress);
  const reviewedSnapshotId = plan.control
    ? await recheckControl(plan.tiles[0], plan.control, turn.live, turn.signal)
    : undefined;
  let completed = 0;
  let session: Session | undefined;
  for (const { tile, command } of plan.operations) {
    try {
      guard(turn, tile);
      const actual =
        reviewedSnapshotId && command.type === "session.act"
          ? { ...command, expectedTarget: { ...expectedTarget(tile), reviewedSnapshotId } }
          : command;
      const lightweight =
        plan.tiles.length > 1 &&
        (plan.collection ||
          plan.scrolling ||
          (command.type === "session.act" && command.action.type === "wait"));
      const result = await turn.send(lightweight ? { ...actual, omitState: true } : actual);
      if (plan.collection) record(turn, tile, result);
      const effect = plan.collection
        ? "Collection saved"
        : plan.control
          ? {
              fill: "Text entered",
              click: "Control clicked",
              hover: "Control hovered",
              select: "Option selected",
            }[plan.control.kind]
          : (plan.completion ?? plan.title);
      if (command.type !== "session.act" || command.action.type !== "navigate")
        turn.log.sent.push("Window " + tile.number + " · " + effect);
      turn.signal.throwIfAborted();
      turn.refresh(tile.id);
      // session.act returns its persisted record as data.session. Only the
      // accompanying workspace snapshot contains refreshed tab information.
      session = result.state?.sessions.find((s) => s.id === tile.id);
      completed++;
    } catch (error) {
      const prefix = completed
        ? "Completed " + completed + " of " + plan.operations.length + ". "
        : "";
      throw new Error(
        prefix +
          "Window " +
          tile.number +
          " · " +
          (error instanceof Error ? error.message : "Check this window before retrying."),
      );
    }
  }
  turn.signal.throwIfAborted();
  if (plan.tiles.length === 1) turn.select(plan.tiles[0]);
  return session;
}

function finished(plan: Plan, steps: number, labels: string[], saved: SavedResult[]): Feedback {
  const count = saved.reduce((sum, item) => sum + item.added, 0);
  let message = plan.operations.length
    ? (plan.completion ?? plan.title) + " · " + windowNames(plan.tiles)
    : plan.labels
      ? windowNames(plan.tiles) + " · " + plan.title
      : plan.title;
  if (saved.length)
    message = count
      ? count + (count === 1 ? " record saved" : " records saved")
      : saved.some((item) => item.omitted)
        ? "No records saved. Some matches exceeded the text or node limit. Use a narrower selector in Browser."
        : "No matching records. Check the active page or choose another preset.";
  if (steps > 1) message = steps + " steps completed · " + message;
  return { message, failed: !!saved.length && !count, labels, saved };
}

export async function runWindowSteps(
  turn: Turn,
  scope: WindowSnapshot,
  steps: WindowPlan[],
  source: CommandSource,
  goal?: string,
  translated = false,
): Promise<Feedback> {
  turn.log.total = steps.length;
  const initial = scope.tiles.filter((tile) =>
    steps.some((step) => step.numbers.includes(tile.number)),
  );
  const sequence = steps.length > 1 || !!goal || translated;
  if (sequence) {
    for (const tile of initial) guard(turn, tile);
    const details = destinations(initial);
    if (steps.some((s) => s.action.kind === "collect"))
      details.push("Each collection saves up to " + windowCollectionLimit + " records per window.");
    if (
      steps.some((s) =>
        ["click", "fill", "select", "hover", "navigate", "back", "forward", "reload"].includes(
          s.action.kind,
        ),
      )
    )
      details.push("You’ll review navigation and labeled controls again before input.");
    await turn.review({
      tiles: initial,
      title: goal
        ? "Review suggested plan"
        : translated
          ? "Review translated commands"
          : "Review " + steps.length + " steps",
      canEdit: true,
      steps: steps.map(describeStep),
      details,
      button: "Run plan",
      goal,
    });
    for (const tile of initial) guard(turn, tile);
  }
  const current = { ...scope, tiles: [...scope.tiles] };
  const labels: string[] = [];
  const changed = new Set<string>();
  for (const [i, step] of steps.entries()) {
    const heading = steps.length > 1 ? "Step " + (i + 1) + " of " + steps.length + " · " : "";
    try {
      turn.signal.throwIfAborted();
      // A read (even fetching labels) is an action on the new page. Ask
      // before preparing it, then verify the actual control again separately.
      const targets = step.numbers.map((n) => current.tiles.find((tile) => tile.number === n)!);
      const newPage = targets.some((tile) => changed.has(tile.id));
      if (newPage) {
        for (const tile of targets) guard(turn, tile);
        await turn.review({
          tiles: targets,
          title: heading + "New page · " + describeStep(step),
          details: targets.map(
            (tile) => "Window " + tile.number + " · " + tile.name + " · " + tile.url,
          ),
          button:
            step.action.kind === "collect"
              ? "Collect records"
              : step.action.kind === "inspect" || "label" in step.action
                ? "Inspect page"
                : "Continue",
        });
        for (const tile of targets) {
          guard(turn, tile);
          changed.delete(tile.id);
        }
      }
      const plan = await preparePlan(
        step,
        current,
        turn.live,
        turn.signal,
        (tiles) => turn.progress({ title: heading + "Preparing command", tiles }),
        (tile) => guard(turn, tile),
        source,
      );
      turn.signal.throwIfAborted();
      if (plan.review && (!sequence || !plan.collection) && (!newPage || !!plan.control)) {
        for (const tile of plan.tiles) guard(turn, tile);
        const prompt = stepPrompt(plan);
        await turn.review({ ...prompt, title: heading + prompt.title, canEdit: !sequence });
        for (const tile of plan.tiles) guard(turn, tile);
      }
      if (plan.labels)
        labels.push(
          ...plan.labels.map((label) =>
            steps.length > 1 && plan.tiles.length === 1
              ? windowNames(plan.tiles) + " · " + label
              : label,
          ),
        );
      const session = await dispatch(turn, plan, {
        tiles: plan.tiles,
        title:
          heading +
          (plan.collection
            ? "Collecting"
            : plan.scrolling
              ? "Scrolling"
              : step.action.kind === "wait"
                ? "Waiting for text"
                : "Running command"),
      });
      const first = plan.tiles[0];
      if (
        step.action.kind === "navigate" ||
        ([
          "click",
          "select",
          "back",
          "forward",
          "reload",
          "nextTab",
          "previousTab",
          "newTab",
        ].includes(step.action.kind) &&
          steps.slice(i + 1).some((later) => later.numbers.includes(first.number)))
      ) {
        const next = await afterNavigation(turn, first, session);
        if (!sameWindow(first, next)) changed.add(first.id);
        else if (step.action.kind === "navigate")
          throw new Error(
            "No new page was verified. Check for a download or redirect before continuing.",
          );
        // A click may open a background tab while the active page stays put.
        current.tiles[current.tiles.indexOf(first)] = next;
        if (step.action.kind === "navigate")
          turn.log.sent.push("Window " + first.number + " · Opened page");
      }
      turn.log.completed = i + 1;
      if (i === steps.length - 1)
        return finished(plan, steps.length, [...new Set(labels)], turn.saved);
    } catch (error) {
      throw new Error(
        heading + (error instanceof Error ? error.message : "Check the window before continuing."),
      );
    }
  }
  throw new Error("The plan has no steps.");
}
