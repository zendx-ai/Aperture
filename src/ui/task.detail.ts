import type { Task, TaskConfig } from "../shared/task.types";

export type Detail = {
  // Reopening the same task must still fence callbacks from its earlier selection.
  selection: symbol;
  error: string;
} & (
  | { kind: "empty" }
  | { kind: "loading"; taskId: string }
  | { kind: "task"; task: Task; runId: string | null; runCursor?: string }
  | { kind: "editor"; task: Task; runId: string | null; runCursor?: string }
  | { kind: "editor"; task: null; initialConfig?: TaskConfig }
);

type DetailAction =
  | { type: "load"; taskId: string; selection: symbol }
  | { type: "loaded"; task: Task; selection: symbol }
  | { type: "loadFailed"; message: string; selection: symbol }
  | { type: "new"; initialConfig?: TaskConfig }
  | { type: "empty" }
  | { type: "edit" }
  | { type: "closeEditor"; selection: symbol }
  | { type: "saved"; task: Task; selection: symbol }
  | { type: "updated"; task: Task; selection: symbol }
  | { type: "run"; runId: string | null; selection: symbol }
  | { type: "repeat"; runId: string; selection: symbol }
  | { type: "cursor"; cursor?: string; selection: symbol }
  | { type: "accepted"; runId: string; selection: symbol }
  | { type: "unaccepted"; selection: symbol }
  | { type: "runDeleted"; runId: string; selection: symbol }
  | { type: "error"; message: string; selection: symbol }
  | { type: "clearError" };

export function emptyDetail(): Detail {
  return { kind: "empty", selection: Symbol(), error: "" };
}

export function detailReducer(detail: Detail, action: DetailAction): Detail {
  if ("selection" in action && action.type !== "load" && action.selection !== detail.selection)
    return detail;
  switch (action.type) {
    case "load":
      return { kind: "loading", taskId: action.taskId, selection: action.selection, error: "" };
    case "loaded":
      return detail.kind === "loading" && detail.taskId === action.task.id
        ? { kind: "task", task: action.task, runId: null, selection: detail.selection, error: "" }
        : detail;
    case "loadFailed":
      return detail.kind === "loading"
        ? { kind: "empty", selection: detail.selection, error: action.message }
        : detail;
    case "new":
      return {
        kind: "editor",
        task: null,
        initialConfig: action.initialConfig,
        selection: Symbol(),
        error: detail.error,
      };
    case "empty":
      return { kind: "empty", selection: Symbol(), error: detail.error };
    case "edit":
      return detail.kind === "task" ? { ...detail, kind: "editor" } : detail;
    case "closeEditor":
      return detail.kind !== "editor"
        ? detail
        : detail.task
          ? { ...detail, kind: "task" }
          : { kind: "empty", selection: detail.selection, error: detail.error };
    case "saved":
      if (detail.kind === "loading") return detail;
      return {
        kind: "task",
        task: action.task,
        runId: detail.kind !== "empty" && detail.task ? detail.runId : null,
        runCursor: detail.kind !== "empty" && detail.task ? detail.runCursor : undefined,
        selection: detail.selection,
        error: detail.error,
      };
    case "updated":
      if (detail.kind === "task" && detail.task.id === action.task.id)
        return { ...detail, task: action.task };
      if (detail.kind === "editor" && detail.task && detail.task.id === action.task.id)
        return { ...detail, task: action.task };
      return detail;
    case "run":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? { ...detail, runId: action.runId }
        : detail;
    case "repeat":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? { ...detail, runId: action.runId, runCursor: undefined }
        : detail;
    case "cursor":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? { ...detail, runCursor: action.cursor }
        : detail;
    case "accepted":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? { ...detail, task: { ...detail.task, acceptedRunId: action.runId } }
        : detail;
    case "unaccepted":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? { ...detail, task: { ...detail.task, acceptedRunId: undefined } }
        : detail;
    case "runDeleted":
      return detail.kind === "task" || (detail.kind === "editor" && detail.task)
        ? {
            ...detail,
            runId: detail.runId === action.runId ? null : detail.runId,
            task: {
              ...detail.task,
              acceptedRunId:
                detail.task.acceptedRunId === action.runId ? undefined : detail.task.acceptedRunId,
            },
          }
        : detail;
    case "error":
      return { ...detail, error: action.message };
    case "clearError":
      return { ...detail, error: "" };
  }
}
