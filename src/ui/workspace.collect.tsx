import { PendingLabel } from "./pending-label";
import { COMMAND_LIMITS } from "../shared/limits";
import { useClient } from "./client";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Layers3 } from "lucide-react";
import type { CollectionSummary, WorkspaceState } from "../shared/types";
import type { Selection } from "./workspace.types";
import { InspectorEmpty } from "./workspace.inspector.empty";

import { collectionPresets, collectionSelectors } from "./collection-presets";

export function CollectPanel({
  state,
  selection,
  openCollection,
}: {
  openCollection: (id: string) => void;
  state: WorkspaceState;
  selection: Selection;
}) {
  const { session, live, page, human } = selection;
  const { execute, pendingTarget } = useClient();
  const busy = pendingTarget({ sessionId: session?.id });
  const [collectSelector, setCollectSelector] = useState(collectionSelectors.articles);
  const [collectName, setCollectName] = useState("");
  const [collectQuery, setCollectQuery] = useState("");
  const [collectLimit, setCollectLimit] = useState("50");
  const [appendId, setAppendId] = useState("");
  const [expectedCount, setExpectedCount] = useState("");
  const [lastCapture, setLastCapture] = useState<{
    collection: CollectionSummary;
    added: number;
    duplicates: number;
    key: string;
  } | null>(null);
  const contextKey = JSON.stringify([
    session?.id,
    session?.generation,
    page?.id,
    page?.url,
    page?.revision,
  ]);
  const currentContext = useRef(contextKey);
  currentContext.current = contextKey;
  const canCollect = human && !!page && !session?.dialog;
  const destinations = state.collections.filter((item) => item.profileId === session?.profileId);
  const destination = destinations.find((item) => item.id === appendId);
  const lastCollection = lastCapture?.key === contextKey ? lastCapture.collection : null;
  const resultPanel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (lastCollection) resultPanel.current?.scrollIntoView({ block: "nearest" });
  }, [lastCollection]);
  const preset = collectionPresets.find((item) => item.selector === collectSelector);

  async function collect(event: FormEvent) {
    event.preventDefault();
    if (!session || !page || !canCollect || busy) return;
    const captureKey = contextKey;
    const result = await execute({
      type: "session.extract",
      sessionId: session.id,
      expectedTarget: {
        generation: session.generation,
        pageId: page.id,
        revision: page.revision ?? 0,
      },
      input: {
        selector: collectSelector,
        name: collectName.trim() || page?.title || "Page collection",
        query: collectQuery,
        limit: Number(collectLimit),
        ...(destination ? { collectionId: destination.id } : {}),
        ...(expectedCount ? { expectedCount: Number(expectedCount) } : {}),
      },
    });
    if (result?.data.collection && currentContext.current === captureKey) {
      setLastCapture({
        collection: result.data.collection,
        added: result.data.added ?? 0,
        duplicates: result.data.duplicates ?? 0,
        key: captureKey,
      });
    }
  }
  useEffect(() => {
    setLastCapture(null);
    setAppendId("");
    setExpectedCount("");
  }, [contextKey]);
  useEffect(() => {
    if (appendId && !destination) setAppendId("");
  }, [appendId, destination]);
  if (!live || !session) return <InspectorEmpty tab="collect" />;
  return (
    <>
      <form className="inspector-section tool-form" onSubmit={(event) => void collect(event)}>
        <h3>Collect from this page</h3>
        <p className="muted">
          Save visible matches, links and capture times to Collections. Reading rows with an agent
          alone does not save them.
        </p>
        {!canCollect && (
          <p className="inline-notice">
            {session.control === "external"
              ? "Disconnect external control and review the page before collecting."
              : session.dialog
                ? "Resolve the browser dialog before collecting."
                : "Take human control of this session before collecting."}
          </p>
        )}
        <div
          className="segmented-control collection-presets"
          role="group"
          aria-label="Collection presets"
        >
          {collectionPresets.map((item) => (
            <button
              key={item.name}
              type="button"
              className={item.selector === collectSelector ? "active" : undefined}
              aria-pressed={item.selector === collectSelector}
              disabled={busy || !canCollect}
              onClick={() => setCollectSelector(item.selector)}
            >
              {item.name}
            </button>
          ))}
        </div>
        <p className="field-help">
          {preset?.help ??
            "Custom CSS matches become records. Check a small sample before increasing the limit."}
        </p>
        <details className="collection-custom">
          <summary>{preset ? "Custom selector" : "Custom selector in use"}</summary>
          <label className="field">
            CSS selector
            <input
              value={collectSelector}
              onChange={(event) => setCollectSelector(event.target.value)}
              disabled={busy || !canCollect}
              spellCheck={false}
              placeholder="Leave blank for Auto"
            />
          </label>
        </details>
        <label className="field">
          Save to
          <select
            aria-label="Save to"
            disabled={busy || !canCollect}
            value={destination?.id ?? ""}
            onChange={(event) => setAppendId(event.target.value)}
          >
            <option value="">New collection</option>
            {destinations.map((item) => (
              <option key={item.id} value={item.id}>
                {item.name} · {item.recordCount} records
              </option>
            ))}
          </select>
        </label>
        {!destination && (
          <label className="field">
            Collection name
            <input
              disabled={busy || !canCollect}
              value={collectName}
              onChange={(event) => setCollectName(event.target.value)}
              placeholder={page?.title || "Page collection"}
            />
          </label>
        )}
        <label className="field">
          Query or research note
          <input
            disabled={busy || !canCollect}
            value={collectQuery}
            onChange={(event) => setCollectQuery(event.target.value)}
            placeholder="What were you looking for?"
          />
        </label>
        <div className="form-grid">
          <label className="field">
            Record limit
            <input
              type="number"
              min={1}
              max={COMMAND_LIMITS.extractionMaxRecords}
              disabled={busy || !canCollect}
              value={collectLimit}
              onChange={(event) => setCollectLimit(event.target.value)}
              required
            />
          </label>
          <label className="field">
            Expected count
            <input
              type="number"
              min={0}
              max={COMMAND_LIMITS.extractionMaxExpectedCount}
              disabled={busy || !canCollect}
              value={expectedCount}
              onChange={(event) => setExpectedCount(event.target.value)}
              placeholder="Optional"
            />
          </label>
        </div>
        <p className="field-help">
          Read up to {COMMAND_LIMITS.extractionMaxRecords} matches from this page. Frames and later
          pages are excluded. An expected count is an estimate.
        </p>
        <button className="button primary full-width" disabled={busy || !canCollect}>
          <Layers3 size={14} />
          <PendingLabel type="session.extract" target={{ sessionId: session?.id }}>
            {destination ? "Append records" : "Collect records"}
          </PendingLabel>
        </button>
      </form>
      {lastCollection && (
        <div ref={resultPanel} className="inspector-section collection-result">
          <div className="section-heading">
            <h3>{lastCollection.name}</h3>
          </div>
          <strong>
            {lastCollection.recordCount} saved{" "}
            {lastCollection.recordCount === 1 ? "record" : "records"}
          </strong>
          <p role="status">
            {lastCapture?.added} added · {lastCapture?.duplicates} duplicates skipped in this
            capture.
          </p>
          <p className="muted">
            This capture reads visible matches on this page only.
            {lastCollection.expectedCount !== null &&
              (lastCollection.expectedCount === lastCollection.recordCount
                ? " The saved count matches your estimate."
                : ` You expected ${lastCollection.expectedCount} records in this collection.`)}
          </p>
          {lastCollection.textClipped && (
            <p className="inline-notice">
              Text was clipped during collection. Similar long records may count as duplicates.
            </p>
          )}
          {lastCollection.omittedByReadLimit ? (
            <p className="inline-notice">
              Some matches in this collection exceeded the text or node limit before any text could
              be saved. Use a narrower CSS selector.
            </p>
          ) : (
            lastCapture?.added === 0 &&
            lastCapture.duplicates === 0 && (
              <p className="inline-notice">
                No visible matches were collected. Try Auto, another preset or a CSS selector after
                checking the page. Collection does not navigate to find more content.
              </p>
            )
          )}
          <details>
            <summary>Capture limits</summary>
            <p className="muted">{lastCollection.terminationReason}</p>
          </details>
          <button
            type="button"
            className="button secondary small"
            onClick={() => openCollection(lastCollection.id)}
          >
            Open collection
          </button>
        </div>
      )}
    </>
  );
}
