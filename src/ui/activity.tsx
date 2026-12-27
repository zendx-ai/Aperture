import { ChevronDown, Clock3 } from "lucide-react";
import { memo } from "react";
import type { Operation, WorkspaceState } from "../shared/types";
import { query, useClient } from "./client";
import { Row } from "./common";
import { color, date, Empty, profileName } from "./library.common";
import { usePagedCommand } from "./use-paged-command";
import { ProposalCard } from "./proposal";

export function ActivityPage({
  state,
  onBrowse,
  onSelectProfile,
  onAttention,
}: {
  state: WorkspaceState;
  onBrowse: () => void;
  onSelectProfile: (id: string) => void;
  onAttention: () => void;
}) {
  const { execute, pendingTarget } = useClient();
  const {
    items: history,
    nextCursor,
    loading,
    loadError,
    loadMore,
    retry,
  } = usePagedCommand(
    async (input, signal) => {
      const result = await query({ type: "operation.list", input, omitState: true }, signal);
      if (!result.data.operations) throw new Error("The service returned no activity history.");
      return result.data.operations;
    },
    JSON.stringify([state.operations, state.operationCount]),
    "Activity could not be loaded. Retry loading.",
    state.operationCount,
  );
  const profiles = new Map(state.profiles.map((profile) => [profile.id, profile]));
  const proposals = state.proposals.toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
  const operations = [
    ...new Map([...history, ...state.operations].map((item) => [item.id, item])).values(),
  ].toSorted((a, b) => b.createdAt.localeCompare(a.createdAt) || b.id.localeCompare(a.id));
  return (
    <div className="library-page activity-page">
      <div className="library-toolbar">
        <div className="segmented-control" aria-label="Activity filter">
          <button type="button" className="active" aria-pressed={true} aria-disabled="true">
            All activity
          </button>
          <button data-view-action="Needs attention" onClick={onAttention}>
            Needs attention
          </button>
        </div>
        <span className="muted">{state.operationCount} recorded operations</span>
      </div>
      {loadError && (
        <p className="inline-error" role="alert">
          {loadError}{" "}
          <button className="text-button" onClick={retry}>
            Retry loading
          </button>
        </p>
      )}
      {!state.operationCount && !state.proposals.length ? (
        !loadError && (
          <Empty icon={Clock3} title="No activity yet" onBrowse={onBrowse}>
            Start a browser session to see actions here. You can also review proposed changes before
            they run.
          </Empty>
        )
      ) : (
        <>
          <section className="review-section">
            <div className="section-heading">
              <h2>Declared operations</h2>
              <span className="count">{proposals.length}</span>
            </div>
            {!proposals.length ? (
              <p className="muted">Use Write in the browser inspector to prepare an operation.</p>
            ) : (
              <div className="review-list">
                {proposals.map((proposal) => (
                  <ProposalCard
                    key={proposal.id}
                    proposal={proposal}
                    execute={execute}
                    busy={pendingTarget({ proposalId: proposal.id })}
                    view="review"
                    sessions={state.sessions}
                    profileName={profileName(state, proposal.profileId)}
                    onOpenProfile={() => onSelectProfile(proposal.profileId)}
                  />
                ))}
              </div>
            )}
          </section>
          <section className="timeline-section">
            <h2>Activity history</h2>
            {!operations.length ? (
              <p className="muted">No activity matches this filter.</p>
            ) : (
              <div className="timeline">
                {operations.map((operation) => {
                  const owner = operation.profileId ? profiles.get(operation.profileId) : undefined;
                  return (
                    <ActivityItem
                      id={operation.id}
                      key={operation.id}
                      summary={operation.summary}
                      actor={operation.actor}
                      type={operation.type}
                      detail={operation.detail}
                      createdAt={operation.createdAt}
                      completedAt={operation.completedAt}
                      operationStatus={operation.status}
                      profile={
                        owner?.name || (operation.profileId ? "Deleted profile" : "Workspace")
                      }
                      status={
                        owner?.trashedAt
                          ? "trashed"
                          : !owner && operation.profileId
                            ? "deleted"
                            : null
                      }
                    />
                  );
                })}
              </div>
            )}
            <div className="load-more">
              {nextCursor && (
                <button className="button secondary" disabled={loading} onClick={loadMore}>
                  Load more
                </button>
              )}
              <span role="status">
                {loading && !history.length
                  ? "Loading activity…"
                  : `${new Set([...history, ...state.operations].map((item) => item.id)).size} of ${state.operationCount} loaded`}
              </span>
            </div>
          </section>
        </>
      )}
    </div>
  );
}

const ActivityItem = memo(function ActivityItem({
  profile,
  status,
  operationStatus,
  ...operation
}: Pick<Operation, "id" | "actor" | "type" | "summary" | "createdAt" | "completedAt" | "detail"> & {
  profile: string;
  status: "trashed" | "deleted" | null;
  operationStatus: Operation["status"];
}) {
  return (
    <details
      data-menu-scope={operation.summary}
      data-copy-id={operation.id}
      className="timeline-item"
    >
      <summary data-menu-action="Toggle activity details">
        <span className={`timeline-marker ${color(operationStatus)}`} />
        <span className="timeline-copy">
          <strong>{operation.summary}</strong>
          <small>
            {profile}{" "}
            {status === "deleted" ? (
              <span className="status-chip">Deleted profile</span>
            ) : status === "trashed" ? (
              <span className="status-chip warning">In Trash</span>
            ) : null}{" "}
            · {operation.actor}
          </small>
        </span>
        <span className={`badge ${color(operationStatus)}`}>{operationStatus}</span>
        <time dateTime={operation.createdAt}>{date(operation.createdAt)}</time>
        <ChevronDown size={13} />
      </summary>
      <div className="timeline-detail">
        <dl className="detail-list">
          <Row label="Operation" className="mono">
            {operation.type}
          </Row>
          <Row label="Started">{date(operation.createdAt)}</Row>
          {operation.completedAt && <Row label="Completed">{date(operation.completedAt)}</Row>}
        </dl>
        {operation.detail && <pre>{operation.detail}</pre>}
      </div>
    </details>
  );
});
