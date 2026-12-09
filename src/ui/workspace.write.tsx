import { PendingLabel } from "./pending-label";
import { useClient } from "./client";
import { ProposalCard } from "./proposal";
import { useState, type FormEvent } from "react";
import { ShieldCheck } from "lucide-react";
import type { Verification, WorkspaceState } from "../shared/types";
import type { Selection } from "./workspace.types";
import { InspectorEmpty } from "./workspace.inspector.empty";

export function WritePanel({
  state,
  selection,
  onPreview,
}: {
  state: WorkspaceState;
  selection: Selection;
  onPreview: () => void;
}) {
  const { profile, session, live, human } = selection;
  const { execute, notify, pendingTarget } = useClient();
  const busy = pendingTarget({ sessionId: session?.id });
  const [proposalTitle, setProposalTitle] = useState("");
  const [proposalSelector, setProposalSelector] = useState("");
  const [verifySelector, setVerifySelector] = useState("");
  const [verifyText, setVerifyText] = useState("");
  const [verifyUrl, setVerifyUrl] = useState("");
  const [proposalError, setProposalError] = useState("");
  const proposals = state.proposals
    .filter(
      (item) =>
        session &&
        (item.sessionId === session.id ||
          (item.profileId === session.profileId && item.status === "uncertain")),
    )
    .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
  async function prepareProposal(event: FormEvent) {
    event.preventDefault();
    if (!session) return;
    if (!verifySelector.trim() && !verifyText.trim() && !verifyUrl.trim()) {
      setProposalError("Add a selector, text or address fragment that will confirm the outcome.");
      return;
    }
    setProposalError("");
    const checks = {
      ...(verifyText.trim() ? { text: verifyText.trim() } : {}),
      ...(verifyUrl.trim() ? { urlIncludes: verifyUrl.trim() } : {}),
      timeoutMs: 5000,
    };
    const verification: Verification = verifySelector.trim()
      ? { ...checks, selector: verifySelector.trim() }
      : checks;
    const body = {
      type: "proposal.create" as const,
      sessionId: session.id,
      title: proposalTitle.trim(),
      action: { type: "click" as const, selector: proposalSelector.trim() },
      verification,
    };
    const result = await execute(body);
    if (result) {
      setProposalTitle("");
      onPreview();
      notify(
        result.data.proposal?.status === "pending"
          ? "Operation prepared for review."
          : "Operation recorded. Review its outcome below.",
      );
    }
  }
  if (!live || !session) return <InspectorEmpty tab="write" />;
  return (
    <>
      <form
        className="inspector-section tool-form"
        onSubmit={(event) => void prepareProposal(event)}
      >
        <h3>Prepare an operation</h3>
        <p className="muted">Declare the click and the evidence that will confirm its result.</p>
        {profile?.allowUnattendedWrites && (
          <div className="inline-notice">
            Agents may dispatch unattended declared writes on this profile. Operations prepared here
            still require approval.
          </div>
        )}
        {proposalError && (
          <div className="inline-error" role="alert">
            {proposalError}
          </div>
        )}
        <label className="field">
          Operation title
          <input
            value={proposalTitle}
            onChange={(event) => setProposalTitle(event.target.value)}
            required
            placeholder="e.g. Publish the reviewed draft"
          />
        </label>
        <label className="field">
          Click target
          <input
            value={proposalSelector}
            onChange={(event) => setProposalSelector(event.target.value)}
            required
            placeholder="CSS selector of the submit button"
            spellCheck={false}
          />
        </label>
        <div className="verification-fields">
          <h4>Confirm the outcome</h4>
          <label className="field">
            Element appears
            <input
              value={verifySelector}
              onChange={(event) => setVerifySelector(event.target.value)}
              placeholder="CSS selector · optional"
              spellCheck={false}
            />
          </label>
          <label className="field">
            Confirmation text
            <input
              value={verifyText}
              onChange={(event) => setVerifyText(event.target.value)}
              placeholder="Confirmation text · optional"
            />
            <span className="field-help">
              With an element selector, this text must appear inside that element. Otherwise, it is
              checked on the page.
            </span>
          </label>
          <label className="field">
            Address contains
            <input
              value={verifyUrl}
              onChange={(event) => setVerifyUrl(event.target.value)}
              placeholder="/published · optional"
              spellCheck={false}
            />
          </label>
        </div>
        <button className="button primary full-width" disabled={busy || !human}>
          <ShieldCheck size={14} />
          <PendingLabel type="proposal.create" target={{ sessionId: session?.id }}>
            Prepare operation
          </PendingLabel>
        </button>
        {!human && <p className="field-help">Take control to prepare a browser operation.</p>}
      </form>
      <div className="inspector-section">
        <h3>
          Session operations <span className="count">{proposals.length}</span>
        </h3>
        {proposals.length ? (
          proposals.map((proposal) => (
            <ProposalCard
              key={proposal.id}
              proposal={proposal}
              execute={execute}
              busy={busy}
              view="summary"
              human={human}
            />
          ))
        ) : (
          <p className="muted">Prepared operations appear here with their actual outcome.</p>
        )}
      </div>
    </>
  );
}
