import { requestJson } from "./request";
import { assertTarget } from "./window-model";
import { inspectForPlanning, type WindowSnapshot } from "./window-actions";
import type { Turn, Feedback } from "./window-runner";
import { runWindowSteps } from "./window-runner";
import { parseProposal } from "./window-workflow";
import { shortcutStepFloor } from "./voice-shortcuts";
import type { CommandSource } from "./window-command";

type Proposal = { message: string; steps: string[] };

export async function planGoal(
  turn: Turn,
  scope: WindowSnapshot,
  source: CommandSource,
  request: string,
  language: string,
  includeLabels: boolean,
  confirmedProvider?: string,
): Promise<Feedback> {
  const selected = scope.tiles.find((tile) => tile.number === scope.selected);
  if (!selected) throw new Error("Select a window before asking for a browser plan.");
  const { signal } = turn;
  function check() {
    signal.throwIfAborted();
    turn.available({});
    if (turn.live().selected !== scope.selected)
      throw new Error("The selected window changed. Review the new selection before planning.");
  }
  check();
  let controls: string[] | undefined;
  if (includeLabels) {
    turn.progress({ tiles: [selected], title: "Checking labels" });
    assertTarget(selected, turn.live().tiles);
    turn.available({ sessionId: selected.id });
    controls = await inspectForPlanning(selected, turn.live, signal);
    if (!controls.length)
      throw new Error(
        "No suitable labels here. Send the request without labels or use a different page.",
      );
    check();
    if (!confirmedProvider)
      await turn.review({
        tiles: [selected],
        title: "Share these control names with the planner?",
        details: [
          "Window " + selected.number + " · " + (URL.parse(selected.url)?.origin ?? "New tab"),
          ...controls,
        ],
        button: "Send labels",
      });
    check();
    assertTarget(selected, turn.live().tiles);
  }
  const windows = scope.tiles.map((tile) => tile.number);
  if (confirmedProvider) {
    await turn.review({
      tiles: scope.tiles,
      title: "Send this request to " + confirmedProvider + "?",
      details: [
        "This provider is outside your computer. It receives your text, language, window numbers and any labels listed below. Check its data policy before sending.",
        request,
        ...(controls ?? []),
      ],
      button: "Send to provider",
    });
    check();
    if (controls) assertTarget(selected, turn.live().tiles);
  }
  turn.progress({ tiles: scope.tiles, title: "Drafting a proposal" });
  const result = await requestJson<Proposal>(
    "/api/voice/plan",
    {
      method: "POST",
      signal,
      body: JSON.stringify({
        request,
        language,
        selected: scope.selected,
        windows,
        controls,
        confirmedProvider,
      }),
    },
    { kind: "read", timeoutMs: 95000, timeoutMessage: "Planning timed out. No steps ran." },
  );
  check();
  if (!result || !Array.isArray(result.steps) || typeof result.message !== "string")
    throw new Error("The planner returned an invalid reply. No steps ran.");
  if (!result.steps.length)
    return { message: "Planner reply · " + result.message + " · No steps ran.", advice: true };
  const steps = parseProposal(result.steps, { numbers: windows, selected: scope.selected });
  if (steps.length < shortcutStepFloor(request))
    throw new Error(
      "The assistant may have missed a step. Edit the request or try each step separately. No steps ran.",
    );
  return runWindowSteps(turn, scope, steps, source, request);
}
