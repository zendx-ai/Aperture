import { RunReplayDialog } from "./capture-replay";
import { OpenInProfile } from "./open-in-profile";
import { useClient, useCommand, query } from "./client";
import { bytes, download, PageButtons, moveTab, errorMessage, occupied } from "./common";
import { useCallback, useEffect, useId, useState } from "react";
import { ArrowUpRight, Download, Pause, Play, RefreshCw, Square, Trash2 } from "lucide-react";
import type { WorkspaceState } from "../shared/types";
import { ProfileStatusBadge } from "./library.common";
import type {
  CapturedRecord,
  Page,
  RecordPage,
  Run,
  RunChange,
  RunComparison,
  RunEvent,
  RunResult,
  TaskCommand,
  RunStatus,
} from "../shared/task.types";
import type { CommandDraft } from "./client";

const runPhase: Record<RunStatus, "active" | "waiting" | "terminal"> = {
  queued: "active",
  running: "active",
  pausing: "active",
  cancelling: "active",
  paused: "waiting",
  "waiting-human": "waiting",
  completed: "terminal",
  cancelled: "terminal",
  failed: "terminal",
  uncertain: "terminal",
};
export function statusLabel(status: string) {
  return status.replaceAll("-", " ").replaceAll("_", " ");
}

const archiveStatusLabels: Record<NonNullable<RunResult["archive"]>["status"], string> = {
  pending: "Evidence will be saved when this run completes",
  saved: "Response evidence saved",
  skipped: "Response evidence skipped",
  failed: "Response evidence could not be saved",
};

function RunArchive({ run }: { run: Run }) {
  const headingId = useId();
  const [reviewing, setReviewing] = useState(false);
  const archive = run.result.archive;
  if (!archive && !run.config.capture) return null;

  let status = "Waiting for successful completion";
  if (archive) status = archiveStatusLabels[archive.status];
  else if (run.status === "completed") status = "No archive outcome recorded";
  else if (runPhase[run.status] === "terminal") status = "Archiving requires a successful run";
  const counts = archive?.reasons ? Object.entries(archive.reasons) : [];
  return (
    <section className="run-archive" aria-labelledby={headingId}>
      <div className="run-archive-heading">
        <h4 id={headingId}>Response evidence archive</h4>
        {archive?.artifactId && archive.complete !== undefined && archive.complete > 0 && (
          <button
            type="button"
            className="button small secondary"
            onClick={() => setReviewing(true)}
          >
            Open offline
          </button>
        )}
      </div>
      {reviewing && archive?.artifactId && (
        <RunReplayDialog
          key={archive.artifactId}
          artifactId={archive.artifactId}
          artifactName={run.name}
          onClose={() => setReviewing(false)}
        />
      )}
      <div role="status">
        <p className="run-archive-status">{status}</p>
        {archive?.reason && <p className="task-hint">Reason · {statusLabel(archive.reason)}</p>}
      </div>
      {archive && (
        <>
          {archive.status === "saved" && (
            <div className="run-archive-counts task-hint">
              {archive.records !== undefined && (
                <span>
                  {archive.records} response {archive.records === 1 ? "record" : "records"}
                </span>
              )}
              {archive.complete !== undefined && (
                <span>
                  {archive.complete} complete {archive.complete === 1 ? "body" : "bodies"}
                </span>
              )}
              {archive.storedBytes !== undefined && (
                <span>{bytes(archive.storedBytes)} stored</span>
              )}
              {archive.truncated && <span>Archive truncated</span>}
            </div>
          )}
          {(archive.artifactId || archive.operationId || counts.length > 0) && (
            <details>
              <summary>Response evidence details</summary>
              {archive.artifactId && (
                <p className="task-hint">
                  Artifact ID <code>{archive.artifactId}</code>
                </p>
              )}
              {archive.operationId && (
                <p className="task-hint">
                  Operation ID <code>{archive.operationId}</code>
                </p>
              )}
              {counts.length > 0 && (
                <ul>
                  {counts.map(([reason, count]) => (
                    <li key={reason}>
                      {statusLabel(reason)} · {count}
                    </li>
                  ))}
                </ul>
              )}
            </details>
          )}
          {archive.status === "saved" && archive.complete === 0 && (
            <p className="task-hint">
              {run.config.capture?.captureBodies === "none"
                ? "Metadata only. Download the report from Artifacts."
                : "No complete response bodies were saved. See the evidence details before trying again."}
            </p>
          )}
        </>
      )}
      {archive?.status === "skipped" && (
        <p className="task-hint">
          {archive.reason === "active_limit"
            ? "The active time limit was reached before archiving. Allow more time for the next run."
            : archive.reason === "control_changed"
              ? "Collection finished, but control changed before the archive was saved."
              : "Capture stopped when this run was interrupted. Review the saved records before starting another run."}
        </p>
      )}
      {archive?.status === "failed" && (
        <p className="task-hint">
          {archive.reason === "archive_timeout"
            ? "Collection finished. Increase the step or active time limit before trying to archive another run."
            : archive.reason === "capture_quota"
              ? "Evidence storage is full. Review saved runs and exports in Artifacts."
              : "The saved records are still available. Check Activity before starting another run."}
        </p>
      )}
    </section>
  );
}

export function TaskRun({
  runId,
  active = true,
  state,
  onOpenSession,
  onRepeat,
  baselineRunId,
  onAccepted,
  onUnaccepted,
  onDeleted,
}: {
  active?: boolean;
  runId: string;
  state: WorkspaceState;
  onOpenSession: (sessionId: string, profileId: string) => void;
  onRepeat: (run: Run) => void;
  baselineRunId?: string;
  onAccepted: (runId: string) => void;
  onUnaccepted?: () => void;
  onDeleted?: (runId: string) => void;
}) {
  const [run, setRun] = useState<Run | null>(null);
  const [records, setRecords] = useState<RecordPage | null>(null);
  const [events, setEvents] = useState<Page<RunEvent> | null>(null);
  const [comparison, setComparison] = useState<RunComparison | null>(null);

  const [loadError, setLoadError] = useState("");
  const {
    run: runCommand,
    busy,
    stillWorking,
    error,
  } = useCommand((command) => "runId" in command && command.runId === runId);
  const [note, setNote] = useState("");
  const [partial, setPartial] = useState(false);
  const [confirmDeleteRun, setConfirmDeleteRun] = useState(false);
  const [tab, setTab] = useState<"records" | "events" | "compare">("records");
  const [recordCursor, setRecordCursor] = useState<string | undefined>();
  const [eventCursor, setEventCursor] = useState<string | undefined>();
  const [compareCursor, setCompareCursor] = useState<string | undefined>();
  const [refreshKey, setRefreshKey] = useState(0);
  const refresh = useCallback(() => setRefreshKey((value) => value + 1), []);

  const { streamHealthy, subscribeEvent } = useClient();
  const sessionId = run?.sessionId;
  useEffect(
    () =>
      subscribeEvent((event) => {
        if (!active) return;
        if (
          event.type === "reset" ||
          (event.type === "run" && event.data.runId === runId) ||
          ((event.type === "operation" || event.type === "session") &&
            sessionId &&
            event.data.sessionId === sessionId) ||
          (event.type === "state" &&
            (event.data.command === "run.accept" ||
              event.data.command === "run.unaccept" ||
              event.data.command === "outcome.reconcile" ||
              event.data.command === "proposal.approve" ||
              event.data.command === "proposal.reject" ||
              event.data.command === "proposal.verify"))
        ) {
          refresh();
        }
      }),
    [active, refresh, runId, sessionId, subscribeEvent],
  );
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    const { signal } = controller;
    void (async () => {
      try {
        const next = await query({ type: "run.get", runId, omitState: true }, signal);
        if (!next.data.run) throw new Error("The service returned no run.");
        if (signal.aborted) return;
        setRun(next.data.run);
        const command: TaskCommand =
          tab === "records"
            ? { type: "run.records", runId, input: { cursor: recordCursor } }
            : tab === "events"
              ? { type: "run.events", runId, input: { cursor: eventCursor } }
              : { type: "run.compare", runId, input: { cursor: compareCursor } };
        const page = await query({ ...command, omitState: true }, signal);
        if (signal.aborted) return;
        if (page.data.records) setRecords(page.data.records);
        if (page.data.events) setEvents(page.data.events);
        if (page.data.comparison) setComparison(page.data.comparison);
        setLoadError("");
      } catch (reason) {
        if (!signal.aborted) setLoadError(errorMessage(reason, "The run could not be loaded."));
      }
    })();
    return () => controller.abort();
  }, [runId, tab, recordCursor, eventCursor, compareCursor, refreshKey, active]);
  useEffect(() => {
    if (!active || streamHealthy) return;
    const id = setInterval(() => {
      if (!document.hidden) refresh();
    }, 2500);
    const onVisible = () => {
      if (!document.hidden) refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      clearInterval(id);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [active, refresh, streamHealthy]);

  async function mutate(command: CommandDraft) {
    const result = await runCommand(command);
    if (result) {
      refresh();
      if (result.data.run) setRun(result.data.run);
    }
    return result;
  }
  const session = state.sessions.find((item) => item.id === run?.sessionId);
  const queued = run?.status === "queued";
  const blockedBy = queued
    ? state.sessions.find(
        (item) =>
          item.id !== run.sessionId && item.profileId === run.config.profileId && occupied(item),
      )
    : undefined;
  const verifiedEmpty =
    run?.status === "completed" &&
    run.progress.pages > 0 &&
    run.progress.records === 0 &&
    !!run.config.collection.empty &&
    run.result.stopReason === "source_exhausted" &&
    run.result.completeness === "complete-within-scope";
  const live = !!run && runPhase[run.status] === "active";
  const canResume = run?.status === "waiting-human" || run?.status === "paused";
  const terminal = !!run && runPhase[run.status] === "terminal";
  const repeatLabel = run?.config.capture
    ? "Repeat and archive evidence"
    : "Repeat original configuration";
  const fields = run
    ? [...run.config.collection.fields, ...(run.config.collection.detail?.fields ?? [])]
    : [];
  return (
    <section className="task-run" aria-label="Run details" aria-busy={busy}>
      {(error || loadError) && (
        <p className="form-error" role="alert">
          {error || loadError}{" "}
          <button className="button quiet" onClick={refresh}>
            Retry loading
          </button>
        </p>
      )}
      {!run ? (
        <p role="status">Loading run…</p>
      ) : (
        <>
          <div className="task-heading">
            <div>
              <h3>{run.name}</h3>
              <p>
                <span className={`run-status status-${run.status}`}>{statusLabel(run.status)}</span>{" "}
                · {new Date(run.createdAt).toLocaleString()} · Task revision {run.taskRevision}
              </p>
            </div>
            <button className="button quiet" onClick={refresh} aria-label="Refresh run">
              <RefreshCw size={16} />
            </button>
          </div>
          <div className="run-progress" aria-label="Run progress">
            <span>
              <strong>{run.progress.records}</strong> records
            </span>
            <span>
              <strong>{run.progress.pages}</strong> pages
            </span>
            <span>
              <strong>{run.progress.conflicts}</strong> conflicts
            </span>
            <span>
              <strong>{run.progress.missing}</strong> missing values
            </span>
            {run.progress.stage && run.progress.stage !== run.status && (
              <span>{statusLabel(run.progress.stage)}</span>
            )}
          </div>
          <RunArchive key={run.id} run={run} />
          {queued && (
            <div className="task-notice" role="status">
              {blockedBy ? (
                <>
                  <span>
                    This profile is open in another session. The run will wait until the profile is
                    free.
                  </span>
                  {blockedBy.status === "running" && !blockedBy.cleanupPending && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onOpenSession(blockedBy.id, blockedBy.profileId)}
                    >
                      Review session
                    </button>
                  )}
                </>
              ) : state.capacity?.unavailable ? (
                "This run is waiting for a valid session limit in Settings."
              ) : state.settings.maxSessions > 0 &&
                state.sessions.filter(occupied).length >= state.settings.maxSessions ? (
                "All browser slots are in use. This run is waiting for an available slot."
              ) : (
                "Waiting for a browser session. You can leave this page while the run is queued."
              )}
            </div>
          )}
          <p className="task-hint">
            {run.result.completeness !== "unknown" && (
              <strong
                className={run.result.completeness === "partial" ? "badge warning" : undefined}
              >
                {statusLabel(run.result.completeness)}
                {run.result.stopReason ? ` · ${statusLabel(run.result.stopReason)}` : ""}
              </strong>
            )}{" "}
            Active {(run.clocks.activeMs / 1000).toFixed(1)}s · Human wait{" "}
            {(run.clocks.humanWaitMs / 1000).toFixed(1)}s.
          </p>
          {run.lastError && run.lastError !== run.attention?.message && (
            <p className="task-notice">{run.lastError}</p>
          )}
          {run.cleanupPending && (
            <p className="task-notice">
              Browser cleanup is pending. Its session slot remains reserved until closure is
              confirmed.
            </p>
          )}
          {!!run.result.issues?.length && (
            <details>
              <summary>Result limitations ({run.result.issues.length})</summary>
              <ul>
                {run.result.issues.map((issue, index) => (
                  <li key={index}>{issue}</li>
                ))}
              </ul>
            </details>
          )}
          <div className="task-actions">
            {session?.status === "running" && (
              <button
                className="button secondary"
                onClick={() => onOpenSession(session.id, session.profileId)}
              >
                <ArrowUpRight size={14} />
                Open browser
              </button>
            )}
            {live && run.status !== "cancelling" && (
              <button
                className="button secondary"
                disabled={busy || run.status === "pausing"}
                onClick={() => void mutate({ type: "run.pause", runId })}
              >
                <Pause size={14} />
                {stillWorking ? "Still working" : "Pause"}
              </button>
            )}
            {!terminal && (
              <button
                className="button secondary"
                disabled={busy || run.status === "cancelling"}
                onClick={() => void mutate({ type: "run.cancel", runId })}
              >
                <Square size={14} />
                {stillWorking ? "Still working" : "Cancel run"}
              </button>
            )}
            {terminal && (
              <button
                className="button secondary"
                disabled={busy}
                onClick={async () => {
                  const result = await mutate({
                    type: "run.repeat",
                    runId,
                    ...(run.config.capture ? { captureRevision: run.taskRevision } : {}),
                  });
                  if (result?.data.run) onRepeat(result.data.run);
                }}
              >
                <Play size={14} />
                {stillWorking ? "Still working" : repeatLabel}
              </button>
            )}
          </div>
          {canResume && (
            <div className="run-attention">
              <h4>{run.attention?.message ?? "Run paused"}</h4>
              <p>
                {run.attention
                  ? `Respond by ${new Date(run.attention.deadline).toLocaleString()}. `
                  : ""}
                Review the browser and saved results before resuming. Button-based pagination may
                restart from the source and deduplicate records.
              </p>
              <label>
                Recovery note
                <textarea
                  rows={2}
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="For example: signed in and confirmed the search filters"
                />
              </label>
              <button
                className="button primary"
                disabled={busy}
                onClick={async () => {
                  const result = await mutate({
                    type: "run.resume",
                    runId,
                    input: { expectedEpoch: run.epoch, attentionId: run.attention?.id, note },
                  });
                  if (result) setNote("");
                }}
              >
                {stillWorking ? "Still working" : "Resume run"}
              </button>
            </div>
          )}
          <div
            className="task-tabs"
            role="tablist"
            aria-label="Run output"
            onKeyDown={(event) =>
              moveTab(event, ["records", "events", "compare"], tab, setTab, "run-tab-", true)
            }
          >
            {(["records", "events", "compare"] as const).map((value) => (
              <button
                key={value}
                id={`run-tab-${value}`}
                role="tab"
                aria-controls="run-output"
                aria-selected={tab === value}
                tabIndex={tab === value ? 0 : -1}
                onClick={() => setTab(value)}
              >
                {value === "compare"
                  ? "Compare with baseline"
                  : value === "records"
                    ? "Records"
                    : "Activity"}
              </button>
            ))}
          </div>
          <div id="run-output" role="tabpanel" aria-labelledby={`run-tab-${tab}`}>
            {tab === "records" && (
              <>
                {records?.total ? (
                  <p className="task-hint">
                    {records.total} saved {records.total === 1 ? "record" : "records"} · showing{" "}
                    {records.items.length}. Values retain their source text.
                  </p>
                ) : (
                  !records && (
                    <p role="status" className="task-hint">
                      Loading records…
                    </p>
                  )
                )}
                {verifiedEmpty && records?.total === 0 ? (
                  <p className="task-empty">The source reported no matches.</p>
                ) : queued && records?.total === 0 ? (
                  <p className="task-empty">
                    Records will appear here when the run starts collecting.
                  </p>
                ) : (
                  records && (
                    <RecordTable
                      profileId={run.identity.profileId}
                      records={records.items}
                      fields={fields.map((field) => ({
                        name: field.name,
                        label: field.label ?? field.name,
                      }))}
                    />
                  )
                )}
                <PageButtons
                  hasPrevious={!!recordCursor}
                  next={records?.nextCursor}
                  onFirst={() => {
                    setRecords(null);
                    setRecordCursor(undefined);
                  }}
                  onNext={(cursor) => {
                    setRecords(null);
                    setRecordCursor(cursor);
                  }}
                />
              </>
            )}
            {tab === "events" && (
              <>
                <ol className="run-events">
                  {events?.items.map((event) => (
                    <li key={event.sequence}>
                      <time>{new Date(event.at).toLocaleTimeString()}</time>
                      <div>
                        <strong>{statusLabel(event.kind)}</strong>
                        <p>{event.message}</p>
                      </div>
                    </li>
                  ))}
                </ol>
                {events?.total === 0 && <p>No events recorded yet.</p>}
                <PageButtons
                  hasPrevious={!!eventCursor}
                  next={events?.nextCursor}
                  onFirst={() => {
                    setEvents(null);
                    setEventCursor(undefined);
                  }}
                  onNext={(cursor) => {
                    setEvents(null);
                    setEventCursor(cursor);
                  }}
                />
              </>
            )}
            {tab === "compare" &&
              (comparison ? (
                <>
                  <p className={comparison.compatible ? "task-hint" : "task-notice"}>
                    {comparison.reason || "Compared with the accepted baseline."}
                  </p>
                  {comparison.compatible && (
                    <div className="run-progress">
                      {Object.entries(comparison.counts).map(([kind, count]) => (
                        <span key={kind}>
                          <strong>{count}</strong> {statusLabel(kind)}
                        </span>
                      ))}
                    </div>
                  )}
                  <ul className="run-changes">
                    {comparison.changes.map((change, index) => (
                      <li key={`${change.key}-${index}`}>
                        <strong>{statusLabel(change.kind)}</strong>
                        <ChangeSummary change={change} />
                        <details>
                          <summary>Inspect values</summary>
                          <code>Record key · {change.key}</code>
                          <pre>
                            {JSON.stringify(
                              { before: change.before?.fields, after: change.after?.fields },
                              null,
                              2,
                            )}
                          </pre>
                        </details>
                      </li>
                    ))}
                  </ul>
                  <PageButtons
                    hasPrevious={!!compareCursor}
                    next={comparison.nextCursor}
                    onFirst={() => {
                      setComparison(null);
                      setCompareCursor(undefined);
                    }}
                    onNext={(cursor) => {
                      setComparison(null);
                      setCompareCursor(cursor);
                    }}
                  />
                </>
              ) : (
                <p>Loading comparison…</p>
              ))}
          </div>
          <div className="run-delivery">
            <h4>{terminal ? "Review and export" : "Export saved progress"}</h4>
            <p className="task-hint">
              {terminal
                ? "Accept a reviewed result as this task’s comparison baseline."
                : "Export a snapshot of the records saved so far; the run can still add records."}{" "}
              Partial runs never establish that an unseen record was removed.
            </p>
            {terminal &&
              (baselineRunId === run.id ? (
                <div className="button-row">
                  <span>Accepted as the current baseline.</span>
                  <button
                    type="button"
                    className="button small secondary"
                    disabled={busy}
                    onClick={async () => {
                      const result = await runCommand({ type: "run.unaccept", runId });
                      if (result?.data.run) onUnaccepted?.();
                    }}
                  >
                    Unaccept baseline
                  </button>
                </div>
              ) : (
                <>
                  {run.result.completeness !== "complete-within-scope" && (
                    <label className="task-checkbox">
                      <input
                        type="checkbox"
                        checked={partial}
                        onChange={(e) => setPartial(e.target.checked)}
                      />
                      I reviewed the limitations and accept this partial result.
                    </label>
                  )}
                  <div className="button-row">
                    <button
                      className="button secondary"
                      disabled={
                        busy || (run.result.completeness !== "complete-within-scope" && !partial)
                      }
                      onClick={async () => {
                        const result = await mutate({
                          type: "run.accept",
                          runId,
                          input: {
                            expectedResultRevision: run.result.revision,
                            acknowledgePartial: partial,
                          },
                        });
                        if (result?.data.run) onAccepted(result.data.run.id);
                      }}
                    >
                      Accept as baseline
                    </button>
                    {!confirmDeleteRun ? (
                      <button
                        type="button"
                        className="button quiet"
                        disabled={busy || run.cleanupPending}
                        onClick={() => setConfirmDeleteRun(true)}
                      >
                        <Trash2 size={14} /> Delete run
                      </button>
                    ) : (
                      <>
                        <button
                          type="button"
                          className="button small secondary"
                          onClick={() => setConfirmDeleteRun(false)}
                        >
                          Keep run
                        </button>
                        <button
                          type="button"
                          className="button small danger"
                          disabled={busy}
                          onClick={async () => {
                            const result = await runCommand(
                              { type: "run.delete", runId },
                              { success: "Run deleted." },
                            );
                            if (result) {
                              setConfirmDeleteRun(false);
                              onDeleted?.(runId);
                            }
                          }}
                        >
                          Confirm delete run
                        </button>
                      </>
                    )}
                  </div>
                </>
              ))}
            <div className="task-actions">
              {run.config.formats.map((format) => (
                <button
                  key={format}
                  className="button secondary"
                  disabled={busy}
                  onClick={async () => {
                    const result = await mutate({
                      type: "run.export",
                      runId,
                      format,
                    });
                    if (result?.data.artifact) {
                      download(
                        `/api/artifacts/${encodeURIComponent(result.data.artifact.id)}/file`,
                        result.data.artifact.name,
                      );
                    }
                  }}
                >
                  <Download size={14} />
                  {stillWorking ? "Still working" : `Export ${format.toUpperCase()}`}
                </button>
              ))}
            </div>
            {run.result.artifactIds
              .filter((id) => id !== run.result.archive?.artifactId)
              .map((id) => {
                const artifact = state.artifacts.find((item) => item.id === id);
                return (
                  <a
                    className="run-artifact"
                    key={id}
                    href={`/api/artifacts/${encodeURIComponent(id)}/file`}
                    download
                  >
                    {artifact?.name ?? "Download saved export"}
                  </a>
                );
              })}
          </div>
          <details className="run-identity">
            <summary>Run identity and configuration</summary>
            <p>
              Profile{" "}
              {state.profiles.find((profile) => profile.id === run.config.profileId)?.name ??
                "Deleted profile"}{" "}
              <ProfileStatusBadge state={state} profileId={run.config.profileId} /> ·{" "}
              {run.identity.engine || "Engine pending"} {run.identity.engineVersion} ·{" "}
              {run.identity.locale} · {run.identity.timezone}
              {run.identity.pageLoadingDigest && " · Custom page loading"}
            </p>
            <p className="task-hint">Run ID: {run.id}</p>
            <pre>{JSON.stringify(run.config, null, 2)}</pre>
          </details>
        </>
      )}
    </section>
  );
}

function ChangeSummary({ change }: { change: RunChange }) {
  const { before, after } = change;
  const fields = Object.keys(after?.fields ?? before?.fields ?? {});
  if (!fields.length) return <code>{change.key}</code>;
  const changed = fields.filter(
    (name) => before?.fields[name]?.value !== after?.fields[name]?.value,
  );
  const shown = Array.from(new Set([...changed, ...fields])).slice(0, 4);
  return (
    <dl className="comparison-values">
      {shown.map((name) => {
        const previous = before?.fields[name]?.value;
        const current = after?.fields[name]?.value;
        return (
          <div key={name}>
            <dt>{name}</dt>
            <dd>
              {before && after && previous !== current && (
                <>
                  <span className="muted">{previous ?? "Missing"}</span> →{" "}
                </>
              )}
              {(after ? current : previous) ?? "Missing"}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

function RecordTable({
  profileId,
  records,
  fields,
}: {
  profileId: string;
  records: CapturedRecord[];
  fields: { name: string; label: string }[];
}) {
  if (!records.length)
    return (
      <p className="task-empty">
        No records saved on this page. Check the run status and limitations above.
      </p>
    );
  return (
    <div className="run-table-scroll" tabIndex={0} role="region" aria-label="Collected records">
      <table className="run-table">
        <thead>
          <tr>
            <th scope="col">Source</th>
            {fields.map((field) => (
              <th scope="col" key={field.name}>
                {field.label}
              </th>
            ))}
            <th scope="col">Quality</th>
          </tr>
        </thead>
        <tbody>
          {records.map((record) => (
            <tr key={record.id}>
              <td>
                <SourceReference
                  profileId={profileId}
                  url={record.sourceUrl}
                  sequence={record.pageSequence}
                />
                <small>{new Date(record.capturedAt).toLocaleString()}</small>
              </td>
              {fields.map((field) => {
                const value = record.fields[field.name];
                return (
                  <td key={field.name}>
                    {value?.value !== null && value?.value !== undefined ? (
                      <span className="exact-value">{value.value}</span>
                    ) : (
                      <span className="missing-value">
                        Missing: {value?.missingReason || "not captured"}
                      </span>
                    )}
                    {value?.truncated && <small>Truncated at capture limit</small>}
                  </td>
                );
              })}
              <td>{record.conflict ? "Key conflict" : record.keyStatus}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
function SourceReference({
  profileId,
  url,
  sequence,
}: {
  profileId: string;
  url: string;
  sequence: number;
}) {
  return (
    <div className="record-source">
      <OpenInProfile profileId={profileId} url={url} />
      <details>
        <summary>Page {sequence} source</summary>
        <p>{url}</p>
      </details>
    </div>
  );
}
