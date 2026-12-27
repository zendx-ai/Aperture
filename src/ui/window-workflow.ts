import { parseCommand, type WindowPlan, type WindowScope } from "./window-command.ts";
import { localSteps } from "./voice-shortcuts.ts";

export const maxSteps = 8;
export const workflowSeparator =
  /(?:^|[,，]\s*|\s)(?:and\s+)?then(?=$|[ ,，])[,，]?|[,，。]?\s?(?:然后|然後|接着|接著)[,，]?|[；;](?:\s+|$)/iu;
const invalid = /[\p{Cc}\u2028\u2029\u202a-\u202e\u2066-\u2069]/u;

function validLine(text: string) {
  if (!text.trim() || text.length > 1400 || invalid.test(text))
    throw new Error("Use a short, single-line instruction for each step.");
}

// A viewer can dictate a phrase like “type now then later into Search”.
// Keep connectors in a value until the field has actually been specified.
function clauses(text: string) {
  const parts = text.split(workflowSeparator);
  const out: string[] = [];
  for (const part of parts) {
    const last = out.at(-1);
    if (last && /(?:^|\s)type\s+/i.test(last) && !/\s+into\s+\S/i.test(last)) {
      // Never rewrite user-provided text. Allow the unsplit single command,
      // or ask for separate commands rather than inferring a literal.
      if (parts.length === 2 && /\s+into\s+\S/i.test(part)) return [text];
      throw new Error("Type text containing step separators as a separate command.");
    }
    out.push(part.trim());
  }
  return out;
}

export function parseWorkflow(raw: string, scope: WindowScope): WindowPlan[] {
  validLine(raw);
  const lines = clauses(raw.trim().replace(/^(?:plan\b|计划|計畫)\s*[:：,，]?\s*/i, "")).flatMap(
    (line) => localSteps(line) ?? [line],
  );
  if (lines.length > maxSteps) throw new Error("Use at most " + maxSteps + " steps in one plan.");
  let previous: number[] | undefined;
  return lines.map((line) => {
    validLine(line);
    const selected = previous?.length === 1 ? previous[0] : scope.selected;
    const step = parseCommand(line, { ...scope, selected }, previous);
    previous = step.numbers;
    return step;
  });
}

// A planner can only propose one fully addressed browser action per line.
// No inferred destination, settings, workspace command or executable content.
export function parseProposal(lines: string[], scope: WindowScope): WindowPlan[] {
  if (!Array.isArray(lines) || !lines.length || lines.length > maxSteps)
    throw new Error("The assistant returned an invalid number of steps.");
  return lines.map((line) => {
    if (
      typeof line !== "string" ||
      !/^(?:all windows|windows? [1-9]\d{0,2}(?: and [1-9]\d{0,2})*)\s*,\s*\S/i.test(line) ||
      workflowSeparator.test(line)
    ) {
      throw new Error("Each suggested step must name its windows and use one supported command.");
    }
    validLine(line);
    return parseCommand(line, { ...scope, selected: null });
  });
}

export function describeStep({ numbers, action }: WindowPlan): string {
  const prefix = (numbers.length === 1 ? "Window " : "Windows ") + numbers.join(", ") + " · ";
  switch (action.kind) {
    case "scroll":
      return (
        prefix +
        "Scroll " +
        (action.x ? (action.x > 0 ? "right" : "left") : action.y > 0 ? "down" : "up")
      );
    case "collect":
      return prefix + "Collect " + action.source;
    case "inspect":
      return prefix + "Show controls";
    case "focus":
      return prefix + "Select window";
    case "navigate":
      return prefix + "Open " + action.url;
    case "hover":
      return prefix + "Hover over “" + action.label + "”";
    case "select":
      return prefix + "Choose “" + action.option + "” in “" + action.label + "”";
    case "click":
      return prefix + "Click “" + action.label + "”";
    case "fill":
      return prefix + "Type “" + action.text + "” into “" + action.label + "”";
    case "check":
      return prefix + "Check for “" + action.text + "”";
    case "wait":
      return prefix + "Wait for “" + action.text + "”";
    case "back":
      return prefix + "Go back";
    case "forward":
      return prefix + "Go forward";
    case "reload":
      return prefix + "Reload";
    case "nextTab":
      return prefix + "Next tab";
    case "previousTab":
      return prefix + "Previous tab";
    case "newTab":
      return prefix + "New tab";
  }
}
