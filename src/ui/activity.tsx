import { useState } from "react";
import { ChevronDown, Clock3 } from "lucide-react";
import type { WorkspaceState } from "../shared/types";
import { useClient } from "./client";
import { Row } from "./common";
import { color, date, Empty, profileName } from "./library.common";
import { ProposalCard } from "./proposal";

export function ActivityPage({
  state,
  onBrowse,
  onSelectProfile,
}: {
  state: WorkspaceState;
  onBrowse: () => void;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, busy } = useClient();
  const [activityFilter, setActivityFilter] = useState("all");
  const proposals = state.proposals
    .filter((item) => activityFilter === "all" || ["pending", "uncertain"].includes(item.status))
    .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
  const operations = state.operations
    .filter(
      (item) =>
        activityFilter === "all" || ["failed", "uncertain", "waiting"].includes(item.status),
    )
    .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
  return (
    <div className="library-page activity-page">
      <div className="library-toolbar">
        <div className="segmented-control" aria-label="Activity filter">
          <button
            className={activityFilter === "all" ? "active" : ""}
            aria-pressed={activityFilter === "all"}
            onClick={() => setActivityFilter("all")}
          >
            All activity
          </button>
          <button
            className={activityFilter === "attention" ? "active" : ""}
            aria-pressed={activityFilter === "attention"}
            onClick={() => setActivityFilter("attention")}
          >
            Needs attention
          </button>
        </div>
        <span className="muted">{state.operations.length} recorded operations</span>
      </div>
      {!state.operations.length && !state.proposals.length ? (
        <Empty icon={Clock3} title="A clear record of what happened" onBrowse={onBrowse}>
          Browser work and declared operations appear here with their actual outcome. Start a
          session to begin.
        </Empty>
      ) : (
        <>
          <section className="review-section">
            <div className="section-heading">
              <h2>Declared operations</h2>
              <span className="count">{proposals.length}</span>
            </div>
            {!proposals.length ? (
              <p className="muted">
                {activityFilter === "attention"
                  ? "No declared operations are waiting for attention."
                  : "Use Write in the browser inspector to prepare an operation."}
              </p>
            ) : (
              <div className="review-list">
                {proposals.map((proposal) => (
                  <ProposalCard
                    key={proposal.id}
                    proposal={proposal}
                    execute={execute}
                    busy={busy}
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
                {operations.map((operation) => (
                  <details className="timeline-item" key={operation.id}>
                    <summary>
                      <span className={`timeline-marker ${color(operation.status)}`} />
                      <span className="timeline-copy">
                        <strong>{operation.summary}</strong>
                        <small>
                          {profileName(state, operation.profileId)} · {operation.actor}
                        </small>
                      </span>
                      <span className={`badge ${color(operation.status)}`}>{operation.status}</span>
                      <time dateTime={operation.createdAt}>{date(operation.createdAt)}</time>
                      <ChevronDown size={13} />
                    </summary>
                    <div className="timeline-detail">
                      <dl className="detail-list">
                        <Row label="Operation" className="mono">
                          {operation.type}
                        </Row>
                        <Row label="Started">{date(operation.createdAt)}</Row>
                        {operation.completedAt && (
                          <Row label="Completed">{date(operation.completedAt)}</Row>
                        )}
                      </dl>
                      {operation.detail && <pre>{operation.detail}</pre>}
                    </div>
                  </details>
                ))}
              </div>
            )}
          </section>
        </>
      )}
    </div>
  );
}
