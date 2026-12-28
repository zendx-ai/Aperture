import { useClient, useCommand, query as taskQuery } from "./client";
import { PageButtons, errorMessage, occupied } from "./common";
import { useCallback, useEffect, useLayoutEffect, useReducer, useRef, useState } from "react";
import { Archive, ListChecks, ChevronLeft, Pencil, Play, Plus, Search, Trash2 } from "lucide-react";
import type { WorkspaceState } from "../shared/types";
import type { Page, RunSummary, TaskSummary, TaskDefaults } from "../shared/task.types";
import { ProfileStatusBadge } from "./library.common";
import { TaskEditor, captureMode, captureModeLabels, newTaskConfig } from "./task.editor";
import { TaskRun, statusLabel } from "./task.run";
import { detailReducer, emptyDetail } from "./task.detail";
import "./tasks.css";

export function Tasks({
  state,
  onOpenSession,
  requestedRun,
  clearRunRequest,
  active = true,
}: {
  active?: boolean;
  requestedRun?: { taskId: string; runId: string } | null;
  clearRunRequest?: () => void;
  state: WorkspaceState;
  onOpenSession: (sessionId: string, profileId: string) => void;
}) {
  const [tasks, setTasks] = useState<Page<TaskSummary> | null>(null);
  const [defaults, setDefaults] = useState<TaskDefaults | null>(null);
  const [detail, dispatch] = useReducer(detailReducer, undefined, emptyDetail);
  const selected = detail.kind === "task" || detail.kind === "editor" ? detail.task : null;
  const startLabel = selected?.config.capture ? "Run and archive evidence" : "Run task";
  const runId =
    detail.kind === "task" || (detail.kind === "editor" && detail.task) ? detail.runId : null;
  const runCursor =
    detail.kind === "task" || (detail.kind === "editor" && detail.task)
      ? detail.runCursor
      : undefined;
  const [runs, setRuns] = useState<Page<RunSummary> | null>(null);

  const [runLoadError, setRunLoadError] = useState("");
  const [query, setQuery] = useState("");
  const [taskCursor, setTaskCursor] = useState<string | undefined>();
  const selectedId = selected?.id;
  const detailPane = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    detailPane.current?.scrollTo(0, 0);
  }, [selectedId, detail.kind]);
  const {
    run: runCommand,
    busy,
    stillWorking,
    error,
    setError,
  } = useCommand(
    (command) =>
      ((command.type === "task.archive" ||
        command.type === "task.delete" ||
        command.type === "run.start") &&
        command.taskId === selectedId) ||
      (command.type === "profile.create" && command.input.tags?.includes("practice") === true),
  );
  const { streamHealthy, subscribeEvent } = useClient();
  const [reload, setReload] = useState(0);

  const refresh = useCallback(() => setReload((value) => value + 1), []);
  useEffect(
    () =>
      subscribeEvent((event) => {
        if (!active) return;
        if (
          event.type === "reset" ||
          (event.type === "run" && (!selectedId || event.data.taskId === selectedId)) ||
          (event.type === "state" &&
            (event.data.command === "task.save" ||
              event.data.command === "task.archive" ||
              event.data.command === "task.delete" ||
              event.data.command === "run.accept" ||
              event.data.command === "run.unaccept"))
        ) {
          refresh();
        }
      }),
    [active, refresh, selectedId, subscribeEvent],
  );
  useEffect(() => {
    // Progress events refresh runs. The preset limits are fixed for this service.
    if (!active || defaults) return;
    const controller = new AbortController();
    void taskQuery({ type: "task.defaults", omitState: true }, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted && result.data.taskDefaults)
          setDefaults(result.data.taskDefaults);
      })
      .catch((reason: unknown) => {
        if (!controller.signal.aborted)
          setError(errorMessage(reason, "Task defaults could not be loaded."));
      });
    return () => controller.abort();
  }, [reload, active, defaults]);
  // The page stays mounted to keep its selection, so each visit rereads the list.
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const timer = setTimeout(
      () => {
        void taskQuery(
          { type: "task.list", input: { query, cursor: taskCursor }, omitState: true },
          controller.signal,
        )
          .then((result) => {
            if (!controller.signal.aborted && result.data.tasks) setTasks(result.data.tasks);
          })
          .catch((reason: unknown) => {
            if (!controller.signal.aborted)
              setError(errorMessage(reason, "Tasks could not be loaded."));
          });
      },
      query ? 200 : 0,
    );
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [query, taskCursor, reload, active]);
  useEffect(() => {
    if (!active || !selectedId) return;
    const controller = new AbortController();
    void taskQuery(
      { type: "run.list", input: { taskId: selectedId, cursor: runCursor }, omitState: true },
      controller.signal,
    )
      .then((result) => {
        if (!controller.signal.aborted && result.data.runs) {
          setRuns(result.data.runs);
          setRunLoadError("");
        }
      })
      .catch((reason: unknown) => {
        if (!controller.signal.aborted)
          setRunLoadError(errorMessage(reason, "Runs could not be loaded."));
      });
    return () => controller.abort();
  }, [selectedId, runCursor, reload, active]);
  useEffect(() => {
    if (!active || !selectedId || streamHealthy) return;
    const id = setInterval(() => {
      if (!document.hidden) refresh();
    }, 3000);
    const onVisible = () => {
      if (!document.hidden) refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [active, refresh, selectedId, streamHealthy]);

  const editing = detail.kind === "editor";
  useEffect(() => {
    if (!active || !requestedRun || editing) return;
    clearRunRequest?.();
    setTaskCursor(undefined);
    setQuery("");
    void select({ id: requestedRun.taskId }, requestedRun.runId);
  }, [active, requestedRun, editing, clearRunRequest]);
  async function select(task: Pick<TaskSummary, "id">, focusRun?: string) {
    const selection = Symbol(task.id);
    dispatch({ type: "load", taskId: task.id, selection });
    setRuns(null);
    setError("");
    setRunLoadError("");
    try {
      const result = await taskQuery({ type: "task.get", taskId: task.id, omitState: true });
      if (result.data.task) {
        dispatch({ type: "loaded", task: result.data.task, selection });
        if (focusRun) dispatch({ type: "run", runId: focusRun, selection });
      } else dispatch({ type: "loadFailed", message: "", selection });
    } catch (reason) {
      dispatch({
        type: "loadFailed",
        message: errorMessage(reason, "The task could not be loaded."),
        selection,
      });
    }
  }
  async function start() {
    if (detail.kind !== "task") return;
    const { id, revision, config } = detail.task;
    setError("");
    dispatch({ type: "clearError" });
    const result = await runCommand(
      {
        type: "run.start",
        taskId: id,
        input: { taskRevision: revision },
        ...(config.capture ? { captureRevision: revision } : {}),
      },
      { onError: setError },
    );
    refresh();
    if (result?.data.run)
      dispatch({ type: "run", runId: result.data.run.id, selection: detail.selection });
  }
  async function practice() {
    if (!defaults) return;
    const names = new Set(state.profiles.map((profile) => profile.name));
    const title = "Collection practice";
    let name = title;
    for (let suffix = 2; names.has(name); suffix++) name = `${title} ${suffix}`;
    setError("");
    dispatch({ type: "clearError" });
    const result = await runCommand(
      {
        type: "profile.create",
        input: {
          name,
          engine: "chromium",
          tags: ["practice"],
          startUrl: `${location.origin}/lab/tasks`,
        },
      },
      { onError: setError },
    );
    if (!result?.data.profile) return;
    const config = newTaskConfig(result.data.profile.id, defaults);
    config.source.url = `${location.origin}/lab/tasks`;
    config.source.ready = { selector: "#records", state: "visible" };
    config.allowedOrigins = [location.origin];
    config.collection = {
      rows: "#records article",
      identity: ["id"],
      next: { kind: "next-link", selector: "a[rel=next]" },
      empty: { selector: "#empty", state: "visible" },
      fields: [
        {
          name: "id",
          type: "string",
          source: { read: "attribute", attribute: "data-id" },
          required: true,
          normalize: "none",
        },
        {
          name: "name",
          type: "string",
          source: { selector: "h2", read: "text" },
          required: true,
          normalize: "none",
        },
        {
          name: "price",
          type: "decimal",
          source: { selector: ".price", read: "text" },
          required: true,
          normalize: "none",
        },
      ],
    };
    dispatch({ type: "new", initialConfig: config });
  }
  const displayedError = error || detail.error || runLoadError;
  return (
    <div className={`tasks-workspace ${detail.kind !== "empty" ? "has-selection" : ""}`}>
      <aside className="task-list" aria-label="Saved tasks">
        <div className="task-list-heading">
          <h2>Saved tasks</h2>
          <button
            className="button secondary"
            data-view-action="New task"
            disabled={!defaults}
            onClick={() => {
              dispatch({ type: "new" });
              setRunLoadError("");
            }}
          >
            <Plus size={14} />
            New task
          </button>
        </div>
        <label className="task-search">
          <Search size={16} />
          <span className="sr-only">Search tasks</span>
          <input
            type="search"
            placeholder="Search tasks"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setTaskCursor(undefined);
            }}
          />
        </label>
        {tasks ? (
          tasks.items.length ? (
            <div className="task-list-items">
              {tasks.items.map((task) => (
                <button
                  key={task.id}
                  data-menu-scope={task.name}
                  data-copy-id={task.id}
                  data-menu-action="View task"
                  className={`task-list-item ${selected?.id === task.id ? "selected" : ""}`}
                  aria-current={selected?.id === task.id ? "true" : undefined}
                  onClick={() => void select(task)}
                >
                  <strong>{task.name}</strong>
                  <span>
                    {state.profiles.find((profile) => profile.id === task.profileId)?.name ??
                      "Deleted profile"}{" "}
                    <ProfileStatusBadge state={state} profileId={task.profileId} /> · Revision{" "}
                    {task.revision}
                  </span>
                  {task.archived && <small>Archived</small>}
                </button>
              ))}
            </div>
          ) : (
            <p className="task-list-empty">
              {query ? "No matching tasks." : "Saved tasks will appear here."}
            </p>
          )
        ) : (
          <p className="task-list-empty" role="status">
            Loading tasks…
          </p>
        )}
        <PageButtons
          hasPrevious={!!taskCursor}
          next={tasks?.nextCursor}
          onFirst={() => setTaskCursor(undefined)}
          onNext={setTaskCursor}
          className="button quiet"
          firstLabel="First"
          nextLabel="Next"
        />
        <div className="task-practice">
          <p>Try a real run on local sample pages.</p>
          <button
            className="button secondary"
            disabled={busy || !defaults}
            onClick={() => void practice()}
          >
            Set up practice task
          </button>
          <small>
            Creates a separate profile and editable task configuration. Sample data stays local.
          </small>
        </div>
      </aside>
      <div className="task-detail" ref={detailPane}>
        {requestedRun && editing && (
          <p className="inline-notice" role="status">
            Save or close this draft to open the requested run.{" "}
            <button className="button quiet small" onClick={clearRunRequest}>
              Stay here
            </button>
          </p>
        )}
        <button
          className="button quiet task-back"
          onClick={() => {
            dispatch({ type: "empty" });
            setRunLoadError("");
          }}
        >
          <ChevronLeft size={16} />
          All tasks
        </button>
        {displayedError && (
          <p className="form-error" role="alert">
            {displayedError}{" "}
            <button
              className="button quiet"
              onClick={() => {
                setError("");
                dispatch({ type: "clearError" });
                setRunLoadError("");
                refresh();
              }}
            >
              Retry loading
            </button>
          </p>
        )}
        {detail.kind === "loading" ? (
          <p role="status">Loading task configuration…</p>
        ) : detail.kind === "editor" && defaults ? (
          <TaskEditor
            key={
              detail.task?.id ??
              (detail.task ? undefined : detail.initialConfig?.profileId) ??
              "new"
            }
            task={detail.task}
            initialConfig={detail.task ? undefined : detail.initialConfig}
            defaults={defaults}
            profiles={state.profiles.filter(
              (profile) => !profile.trashedAt || profile.id === detail.task?.config.profileId,
            )}
            sessions={state.sessions}
            onClose={() => dispatch({ type: "closeEditor", selection: detail.selection })}
            onSaved={(task) => {
              dispatch({ type: "saved", task, selection: detail.selection });
              refresh();
            }}
          />
        ) : detail.kind === "task" && selected ? (
          <>
            <div
              className="task-heading"
              data-menu-scope={selected.name}
              data-copy-id={selected.id}
            >
              <div>
                <h2>{selected.name}</h2>
                <p>{selected.description || selected.config.source.url}</p>
              </div>
              <div className="task-actions">
                <button
                  className="button secondary"
                  data-menu-action="Edit task"
                  onClick={() => dispatch({ type: "edit" })}
                >
                  <Pencil size={14} />
                  Edit
                </button>
                <button
                  className="button primary"
                  disabled={busy || selected.archived}
                  onClick={() => void start()}
                  data-menu-action={startLabel}
                >
                  <Play size={14} />
                  {stillWorking ? "Still working" : busy ? "Starting…" : startLabel}
                </button>
              </div>
            </div>
            <div className="task-summary">
              <span>
                {state.profiles.find((profile) => profile.id === selected.config.profileId)?.name ??
                  "Deleted profile"}{" "}
                <ProfileStatusBadge state={state} profileId={selected.config.profileId} />
              </span>
              <span>
                {selected.config.collection.fields.length}{" "}
                {selected.config.collection.fields.length === 1 ? "field" : "fields"}
              </span>
              <span>
                Up to {selected.config.limits.maxPages}{" "}
                {selected.config.limits.maxPages === 1 ? "page" : "pages"} /{" "}
                {selected.config.limits.maxRecords}{" "}
                {selected.config.limits.maxRecords === 1 ? "record" : "records"}
              </span>
              {selected.config.capture && (
                <span>
                  Response evidence · {captureModeLabels[captureMode(selected.config.capture)]}
                </span>
              )}
              <button
                className="button quiet"
                disabled={busy}
                onClick={async () => {
                  dispatch({ type: "clearError" });
                  const result = await runCommand(
                    {
                      type: "task.archive",
                      taskId: selected.id,
                      input: { expectedRevision: selected.revision, archived: !selected.archived },
                    },
                    {
                      onError: (message) => {
                        dispatch({ type: "error", message, selection: detail.selection });
                      },
                    },
                  );
                  if (result?.data.task) {
                    dispatch({
                      type: "updated",
                      task: result.data.task,
                      selection: detail.selection,
                    });
                    refresh();
                  }
                }}
              >
                <Archive size={14} />
                {selected.archived ? "Restore task" : "Archive"}
              </button>
              {selected.archived && (
                <button
                  className="button quiet destructive-text"
                  disabled={busy}
                  onClick={async () => {
                    dispatch({ type: "clearError" });
                    const result = await runCommand(
                      { type: "task.delete", taskId: selected.id },
                      {
                        success: "Task deleted.",
                        onError: (message) => {
                          dispatch({ type: "error", message, selection: detail.selection });
                        },
                      },
                    );
                    if (result) {
                      dispatch({ type: "empty" });
                      refresh();
                    }
                  }}
                >
                  <Trash2 size={14} />
                  Delete task
                </button>
              )}
            </div>
            {!selected.archived &&
              !runId &&
              state.sessions.some(
                (item) => item.profileId === selected.config.profileId && occupied(item),
              ) && (
                <p className="task-notice">
                  This profile is in use. If you start a run, it will queue until the session
                  closes.
                </p>
              )}
            <div className="task-run-picker">
              <label>
                Run history
                <select
                  value={runId ?? ""}
                  onChange={(e) =>
                    dispatch({
                      type: "run",
                      runId: e.target.value || null,
                      selection: detail.selection,
                    })
                  }
                >
                  <option value="">Choose a run</option>
                  {runs?.items.map((run) => (
                    <option key={run.id} value={run.id}>
                      {new Date(run.createdAt).toLocaleString()} · {statusLabel(run.status)} ·{" "}
                      {run.progress.records} {run.progress.records === 1 ? "record" : "records"}
                      {run.result.completeness === "partial" ? " · Partial" : ""}
                      {run.id === selected.acceptedRunId ? " · Baseline" : ""}
                    </option>
                  ))}
                </select>
              </label>
              <PageButtons
                hasPrevious={!!runCursor}
                next={runs?.nextCursor}
                onFirst={() =>
                  dispatch({ type: "cursor", cursor: undefined, selection: detail.selection })
                }
                onNext={(cursor) =>
                  dispatch({ type: "cursor", cursor, selection: detail.selection })
                }
                className="button quiet"
                firstLabel="Latest"
                nextLabel="Older runs"
              />
            </div>
            {runId ? (
              <TaskRun
                key={runId}
                runId={runId}
                active={active}
                state={state}
                onOpenSession={onOpenSession}
                baselineRunId={selected.acceptedRunId}
                onAccepted={(id) => {
                  dispatch({ type: "accepted", runId: id, selection: detail.selection });
                  refresh();
                }}
                onUnaccepted={() => {
                  dispatch({ type: "unaccepted", selection: detail.selection });
                  refresh();
                }}
                onDeleted={(deletedId) => {
                  dispatch({ type: "runDeleted", runId: deletedId, selection: detail.selection });
                  refresh();
                }}
                onRepeat={(run) => {
                  dispatch({ type: "repeat", runId: run.id, selection: detail.selection });
                  refresh();
                }}
              />
            ) : (
              <div className="task-empty">
                <h3>
                  {runs?.total ? "Choose a run to inspect its results" : "Ready for its first run"}
                </h3>
                <p>
                  Each run saves records as it goes. If login or page changes need attention, you
                  can inspect the browser and resume.
                </p>
              </div>
            )}
          </>
        ) : (
          detail.kind !== "editor" && (
            <div className="task-empty task-start">
              <ListChecks size={28} aria-hidden="true" />
              <h2>
                {state.taskCount
                  ? "Choose a task or create one"
                  : "Create your first collection task"}
              </h2>
              <p>
                Choose a page and the fields to collect. Run the task again to see what changed.
              </p>
              <button
                className="button primary"
                disabled={!defaults}
                onClick={() => {
                  dispatch({ type: "new" });
                }}
              >
                <Plus size={16} />
                Create a collection task
              </button>
            </div>
          )
        )}
      </div>
    </div>
  );
}
