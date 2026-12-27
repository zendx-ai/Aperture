import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { Bell } from "lucide-react";
import type { AttentionItem, ReconciliationOutcome, WorkspaceState } from "../shared/types";
import { query, useClient } from "./client";
import { errorMessage } from "./common";
import { date, Empty, profileName } from "./library.common";
import { ProposalCard } from "./proposal";

export function AttentionPage({
  state,
  onOpenSession,
  onBrowse,
  focusId,
  onFocusHandled,
}: {
  state: WorkspaceState;
  onOpenSession: (id: string, profileId: string) => void;
  onBrowse: () => void;
  focusId: string | null;
  onFocusHandled: () => void;
}) {
  const [items, setItems] = useState<AttentionItem[]>([]);
  const [limit, setLimit] = useState(100);
  const limitRef = useRef(100);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const [loadedFocusId, setLoadedFocusId] = useState<string | null>(null);
  const readVersion = useRef(0);
  const completedReadVersion = useRef(0);
  const attentionKey = `${state.attention?.count ?? 0}:${state.reconciliationCount}:${state.attention?.items.map((item) => `${item.id}:${item.revision}:${item.kind === "evaluations" ? item.count : ""}`).join(",") ?? ""}`;
  useEffect(() => {
    limitRef.current = Math.max(limitRef.current, limit);
    const targetLimit = limitRef.current;
    const requestVersion = ++readVersion.current;
    const controller = new AbortController();
    setLoading(true);
    void (async () => {
      try {
        const loaded: AttentionItem[] = [];
        let cursor = "";
        do {
          const result = await query(
            { type: "attention.list", cursor, limit: 100 },
            controller.signal,
          );
          const page = result.data.attention;
          if (!page) throw new Error("The service returned no attention inbox.");
          loaded.push(...page.items);
          cursor = page.nextCursor;
        } while (
          cursor &&
          (loaded.length < targetLimit ||
            (!!focusId && !loaded.some((item) => item.id === focusId)))
        );
        if (controller.signal.aborted) return;
        completedReadVersion.current = requestVersion;
        if (loaded.length > limitRef.current) limitRef.current = loaded.length;
        setItems(loaded);
        setLoadedFocusId(focusId);
        setMore(!!cursor);
        setError("");
      } catch (cause) {
        if (!controller.signal.aborted)
          setError(errorMessage(cause, "Attention could not be loaded. Retry loading."));
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
  }, [attentionKey, limit, retry, focusId]);
  useEffect(() => {
    if (
      completedReadVersion.current === readVersion.current &&
      focusId === loadedFocusId &&
      focusId &&
      !loading &&
      !error
    )
      onFocusHandled();
  }, [focusId, loadedFocusId, loading, error, onFocusHandled]);
  return (
    <div className="library-page activity-page">
      <div className="library-toolbar">
        <p className="muted">{state.attention?.count ?? 0} unresolved items</p>
      </div>
      {error && (
        <p className="inline-error" role="alert">
          {error}{" "}
          <button className="text-button" onClick={() => setRetry((n) => n + 1)}>
            Retry loading
          </button>
        </p>
      )}
      {loading && !items.length && <p role="status">Loading attention…</p>}
      {!loading && !error && !items.length && (
        <Empty icon={Bell} title="No attention needed" onBrowse={onBrowse}>
          When a session or run needs your help, you’ll see it here.
        </Empty>
      )}
      {focusId && !loading && !items.some((item) => item.id === focusId) && (
        <p role="status">This item no longer needs attention.</p>
      )}
      {[
        { kind: "run", label: "Waiting Runs" },
        { kind: "session", label: "Sessions" },
        { kind: "proposal", label: "Proposals to review" },
        { kind: "outcome", label: "Uncertain outcomes" },
        { kind: "evaluations", label: "Uncertain evaluations" },
      ].map(({ kind, label }) => {
        const group = items.filter((item) => item.kind === kind);
        return (
          group.length > 0 && (
            <section className="review-section" key={kind} aria-label={label}>
              <div className="section-heading">
                <h2>{label}</h2>
                <span className="count">{group.length}</span>
              </div>
              <div className="review-list">
                {group.map((item) => (
                  <AttentionRow
                    key={`${item.id}:${item.revision}`}
                    item={item}
                    state={state}
                    onOpenSession={onOpenSession}
                    focused={item.id === focusId}
                  />
                ))}
              </div>
            </section>
          )
        );
      })}
      {more && (
        <div className="load-more">
          <button
            className="button secondary"
            disabled={loading}
            onClick={() => setLimit((n) => n + 100)}
          >
            Load more attention
          </button>
        </div>
      )}
      {!!state.reconciliations?.length && (
        <section className="timeline-section" aria-label="Human reconciliations">
          <h2>Reconciled by a person</h2>
          <p className="muted">
            These decisions preserve the original evidence. They do not establish machine
            verification or authorize replay.
          </p>
          {state.reconciliations.map((record) => (
            <details className="timeline-item" key={record.id}>
              <summary>
                <span className="timeline-copy">
                  <strong>
                    {record.kind} {record.targetId}
                  </strong>
                  <small>
                    {record.actor} · {date(record.at)}
                  </small>
                </span>
                <span className="badge neutral">{record.outcome.replaceAll("_", " ")}</span>
              </summary>
              <div className="timeline-detail">
                <p>{record.reason}</p>
                <p className="field-help">Reconciled by a person</p>
              </div>
            </details>
          ))}
        </section>
      )}
    </div>
  );
}

function AttentionRow({
  item,
  state,
  onOpenSession,
  focused,
}: {
  item: AttentionItem;
  state: WorkspaceState;
  onOpenSession: (id: string, profileId: string) => void;
  focused: boolean;
}) {
  const { execute, pendingFor } = useClient();
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [review, setReview] = useState(false);
  const [outcome, setOutcome] = useState<ReconciliationOutcome>("unresolved");
  const outcomeHelp = useId();
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    if (focused) {
      ref.current?.scrollIntoView({ block: "center" });
      ref.current?.focus();
    }
  }, [focused]);
  const session = state.sessions.find((s) => s.id === item.sessionId);
  const proposal = state.proposals.find((p) => p.id === item.proposalId);
  const proposalId = item.proposalId;
  const busy = pendingFor(
    (c) =>
      ("sessionId" in c && c.sessionId === item.sessionId) ||
      ("runId" in c && c.runId === item.runId) ||
      ("proposalId" in c && c.proposalId === item.proposalId) ||
      ("id" in c && (c.id === item.operationId || c.id === item.proposalId || c.id === item.runId)),
  );
  const needsNote =
    item.actions.includes("run.resume") ||
    item.actions.includes("session.resume.agent") ||
    item.actions.includes("outcome.reconcile");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    try {
      if (item.actions.includes("run.resume") && item.runId) {
        const latest = (await query({ type: "run.get", runId: item.runId })).data.run;
        if (
          !latest?.attention ||
          latest.epoch !== item.runEpoch ||
          latest.attention.id !== item.attentionId
        )
          throw new Error(
            "The Run obstacle changed. Refresh Attention before writing a new recovery note.",
          );
        await execute(
          {
            type: "run.resume",
            runId: latest.id,
            input: {
              expectedEpoch: item.runEpoch,
              attentionId: item.attentionId,
              note: note.trim(),
            },
          },
          { onError: setError },
        );
      } else if (item.actions.includes("session.resume.agent") && item.sessionId) {
        await execute(
          { type: "session.resume", sessionId: item.sessionId, to: "agent", note: note.trim() },
          { onError: setError },
        );
      } else if (item.actions.includes("outcome.reconcile")) {
        const shared = { outcome, reason: note.trim() };
        if (item.kind === "evaluations") {
          if (!item.sessionId)
            throw new Error("Refresh Attention before reconciling these evaluations.");
          await execute(
            {
              type: "outcome.reconcile",
              kind: "evaluations",
              sessionId: item.sessionId,
              members: item.members.map(({ id, expectedRevision }) => ({ id, expectedRevision })),
              ...shared,
            },
            { onError: setError },
          );
        } else {
          const target: { kind: "operation" | "proposal" | "run"; id?: string } = item.proposalId
            ? { kind: "proposal", id: item.proposalId }
            : item.operationId
              ? { kind: "operation", id: item.operationId }
              : { kind: "run", id: item.runId };
          if (!target.id) throw new Error("Refresh Attention before reconciling this outcome.");
          await execute(
            {
              type: "outcome.reconcile",
              ...target,
              id: target.id,
              expectedRevision: item.revision,
              ...shared,
            },
            { onError: setError },
          );
        }
      } else if (item.actions.includes("session.resume") && item.sessionId) {
        await execute({ type: "session.resume", sessionId: item.sessionId }, { onError: setError });
      }
    } catch (cause) {
      setError(errorMessage(cause, "The item could not be resolved. Refresh Attention."));
    }
  }
  return (
    <article
      ref={ref}
      tabIndex={-1}
      className="review-card"
      aria-label={item.title || item.id}
      data-menu-scope={item.title || "Attention"}
      data-copy-id={item.id}
      data-attention-id={item.id}
    >
      <div className="section-heading">
        <h3>{item.title || "Uncertain outcome"}</h3>
        <time dateTime={item.createdAt}>{date(item.createdAt)}</time>
      </div>
      <p>{item.reason}</p>
      {item.kind === "evaluations" && (
        <details>
          <summary>{item.count} uncertain evaluations</summary>
          <ol>
            {item.members.map((member) => (
              <li key={member.id}>{member.id}</li>
            ))}
          </ol>
        </details>
      )}
      <form onSubmit={(event) => void submit(event)}>
        {needsNote && (
          <label className="field">
            {item.kind === "outcome" || item.kind === "evaluations"
              ? "Reconciliation reason"
              : item.runId
                ? "Run recovery note"
                : "Agent recovery note"}
            <textarea
              value={note}
              onChange={(event) => setNote(event.target.value)}
              required
              maxLength={2000}
              disabled={busy}
            />
          </label>
        )}
        {item.actions.includes("outcome.reconcile") && (
          <label className="field">
            Observed outcome
            <select
              aria-label="Observed outcome"
              aria-describedby={outcomeHelp}
              value={outcome}
              disabled={busy}
              onChange={(event) => {
                const value = event.target.value;
                if (
                  value === "applied" ||
                  value === "not_applied" ||
                  value === "partial" ||
                  value === "unresolved"
                )
                  setOutcome(value);
              }}
            >
              <option value="unresolved">Unresolved</option>
              <option value="applied">Applied</option>
              <option value="not_applied">Not applied</option>
              <option value="partial">Partial</option>
            </select>
            <span id={outcomeHelp} className="field-help">
              This records your decision and removes this item. Original uncertainty and partial Run
              results remain unchanged.
            </span>
          </label>
        )}
        <div className="button-row">
          {item.actions.includes("session.stop") && session && (
            <button
              type="button"
              className="button primary"
              disabled={busy}
              onClick={() =>
                void execute({ type: "session.stop", sessionId: session.id }, { onError: setError })
              }
            >
              Retry Stop
            </button>
          )}
          {(needsNote || item.actions.includes("session.resume")) && (
            <button className="button primary" disabled={busy || (needsNote && !note.trim())}>
              {busy
                ? "Working…"
                : item.actions.includes("run.resume")
                  ? "Resume run"
                  : item.actions.includes("session.resume.agent")
                    ? "Return to agent"
                    : item.actions.includes("outcome.reconcile")
                      ? "Reconcile"
                      : "Resume"}
            </button>
          )}
          {item.actions.includes("session.takeover") && session && (
            <button
              type="button"
              className="button secondary"
              disabled={busy}
              onClick={() =>
                void execute(
                  { type: "session.takeover", sessionId: session.id },
                  { onError: setError },
                )
              }
            >
              Take control
            </button>
          )}
          {item.actions.includes("session.dialog") && session && (
            <button
              type="button"
              className="button primary"
              onClick={() => onOpenSession(session.id, session.profileId)}
            >
              Answer dialog
            </button>
          )}
          {session && (
            <button
              type="button"
              className="text-button"
              data-menu-action="Open browser"
              onClick={() => onOpenSession(session.id, session.profileId)}
            >
              Open browser
            </button>
          )}
          {item.actions.includes("proposal.review") && (
            <button
              type="button"
              className="button primary"
              disabled={busy}
              data-menu-action="Review proposal"
              onClick={() => setReview((v) => !v)}
            >
              Review
            </button>
          )}
          {item.actions.includes("proposal.verify") && proposalId && (
            <button
              type="button"
              className="button secondary"
              disabled={busy}
              onClick={() =>
                void execute({ type: "proposal.verify", proposalId }, { onError: setError })
              }
            >
              Verify
            </button>
          )}
        </div>
      </form>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      {review && proposal && (
        <ProposalCard
          proposal={proposal}
          execute={execute}
          busy={busy}
          view="review"
          sessions={state.sessions}
          profileName={profileName(state, proposal.profileId)}
          onOpenProfile={() => {
            if (session) onOpenSession(session.id, session.profileId);
          }}
        />
      )}
    </article>
  );
}
