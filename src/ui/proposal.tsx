import { PendingLabel } from "./pending-label";
import { ArrowUpRight, Check, Search, ShieldCheck } from "lucide-react";
import type { Proposal, Session } from "../shared/types";
import type { Execute } from "./client";
import { color, date } from "./library.common";

type ProposalCardProps = {
  proposal: Proposal;
  execute: Execute;
  busy: boolean;
} & (
  | { view: "summary"; human: boolean }
  | { view: "review"; sessions: Session[]; profileName: string; onOpenProfile: () => void }
);

export function ProposalCard({ proposal, execute, busy, ...view }: ProposalCardProps) {
  const current =
    view.view === "review"
      ? view.sessions.find((session) => session.id === proposal.sessionId)
      : undefined;
  const canApprove =
    view.view === "summary"
      ? view.human
      : current?.status === "running" && !current.cleanupPending && current.control === "human";
  const canVerify =
    view.view === "summary" ||
    view.sessions.some(
      (session) =>
        session.profileId === proposal.profileId &&
        session.status === "running" &&
        !session.cleanupPending,
    );
  const content = (
    <>
      <div className="section-heading">
        {view.view === "summary" ? <strong>{proposal.title}</strong> : <h3>{proposal.title}</h3>}
        <span
          className={`badge ${view.view === "review" ? color(proposal.status) : proposal.status === "confirmed" ? "positive" : proposal.status === "failed" ? "negative" : "warning"}`}
        >
          {proposal.status}
        </span>
      </div>
      {view.view === "review" ? (
        <>
          <p className="review-context">
            {view.profileName} · {date(proposal.createdAt)}
          </p>
          <p className="review-destination">{proposal.destination}</p>
          <details className="review-intent">
            <summary>Action &amp; verification</summary>
            <pre>
              {JSON.stringify(
                { action: proposal.action, verification: proposal.verification },
                null,
                2,
              )}
            </pre>
          </details>
        </>
      ) : (
        <>
          <p className="muted break-word">{proposal.destination}</p>
          <code className="proposal-target">
            {proposal.action.type === "click"
              ? proposal.action.selector || proposal.action.ref
              : proposal.action.type}
          </code>
        </>
      )}
      {proposal.evidence && <p className="evidence-text">{proposal.evidence}</p>}
      {proposal.error && <p className="error-text">{proposal.error}</p>}
      {proposal.status === "failed" && (
        <p className="field-help">
          {view.view === "summary"
            ? "Fix the reported cause, then prepare a new operation above."
            : "Open the profile, fix the reported cause, then use Write to prepare a new operation."}
        </p>
      )}
      {view.view === "review" && proposal.status === "uncertain" && (
        <p className="field-help">
          The outcome is unconfirmed. Inspect or verify it before considering another submission.
        </p>
      )}
      <div className="button-row">
        {proposal.status === "pending" && (
          <>
            <button
              className="button small primary"
              disabled={busy || !canApprove}
              title={
                view.view === "summary"
                  ? undefined
                  : current?.control !== "human"
                    ? "Open the session and take control before approving"
                    : "Approve and dispatch the declared action"
              }
              onClick={() => void execute({ type: "proposal.approve", proposalId: proposal.id })}
            >
              <Check size={13} />
              <PendingLabel type="proposal.approve" target={{ proposalId: proposal.id }}>
                Approve
              </PendingLabel>
            </button>
            <button
              className="button small secondary"
              disabled={busy}
              onClick={() => void execute({ type: "proposal.reject", proposalId: proposal.id })}
            >
              <PendingLabel type="proposal.reject" target={{ proposalId: proposal.id }}>
                Reject
              </PendingLabel>
            </button>
          </>
        )}
        {proposal.status === "uncertain" && (
          <button
            className="button small secondary"
            disabled={busy || !canVerify}
            onClick={() => void execute({ type: "proposal.verify", proposalId: proposal.id })}
          >
            <Search size={13} />
            <PendingLabel type="proposal.verify" target={{ proposalId: proposal.id }}>
              Verify outcome
            </PendingLabel>
          </button>
        )}
        {view.view === "review" && (
          <button className="button small quiet" onClick={view.onOpenProfile}>
            Open profile <ArrowUpRight size={13} />
          </button>
        )}
      </div>
    </>
  );
  return view.view === "summary" ? (
    <div className="proposal-summary">{content}</div>
  ) : (
    <article className="review-row">
      <div className="review-icon">
        <ShieldCheck size={18} />
      </div>
      <div className="review-body">{content}</div>
    </article>
  );
}
