import { PendingLabel } from "./pending-label";
import { COMMAND_LIMITS } from "../shared/limits";
import { useClient } from "./client";
import { useEffect, useState, type FormEvent } from "react";
import { Layers3 } from "lucide-react";
import type { CollectionSummary, WorkspaceState } from "../shared/types";
import type { Selection } from "./workspace.types";
import { InspectorEmpty } from "./workspace.inspector.empty";

export function CollectPanel({
  state,
  selection,
}: {
  state: WorkspaceState;
  selection: Selection;
}) {
  const { session, live, page } = selection;
  const { execute, notify, pendingTarget } = useClient();
  const busy = pendingTarget({ sessionId: session?.id });
  const [collectSelector, setCollectSelector] = useState("article");
  const [collectName, setCollectName] = useState("");
  const [collectQuery, setCollectQuery] = useState("");
  const [collectLimit, setCollectLimit] = useState(50);
  const [appendId, setAppendId] = useState("");
  const [expectedCount, setExpectedCount] = useState("");
  const [lastCollection, setLastCollection] = useState<CollectionSummary | null>(null);
  async function collect(event: FormEvent) {
    event.preventDefault();
    if (!session) return;
    const result = await execute({
      type: "session.extract",
      sessionId: session.id,
      input: {
        selector: collectSelector,
        name: collectName.trim() || page?.title || "Page collection",
        query: collectQuery,
        limit: collectLimit,
        ...(appendId ? { collectionId: appendId } : {}),
        ...(expectedCount ? { expectedCount: Number(expectedCount) } : {}),
      },
    });
    if (result?.data.collection) {
      setLastCollection(result.data.collection);
      notify(`${result.data.collection.recordCount} records in “${result.data.collection.name}”.`);
    }
  }
  useEffect(() => {
    setLastCollection(null);
  }, [session?.id]);
  if (!live || !session) return <InspectorEmpty tab="collect" />;
  return (
    <>
      <form className="inspector-section tool-form" onSubmit={(event) => void collect(event)}>
        <h3>Collect from this page</h3>
        <p className="muted">Save matching records with their source and capture time.</p>
        <label className="field">
          CSS selector
          <input
            value={collectSelector}
            onChange={(event) => setCollectSelector(event.target.value)}
            required
            spellCheck={false}
            placeholder="article, .result"
          />
        </label>
        <label className="field">
          Save to
          <select value={appendId} onChange={(event) => setAppendId(event.target.value)}>
            <option value="">New collection</option>
            {state.collections.map((item) => (
              <option key={item.id} value={item.id}>
                {item.name} · {item.recordCount} records
              </option>
            ))}
          </select>
        </label>
        {!appendId && (
          <label className="field">
            Collection name
            <input
              value={collectName}
              onChange={(event) => setCollectName(event.target.value)}
              placeholder={page?.title || "Page collection"}
            />
          </label>
        )}
        <label className="field">
          Query or research note
          <input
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
              value={collectLimit}
              onChange={(event) => setCollectLimit(Number(event.target.value))}
              required
            />
          </label>
          <label className="field">
            Expected count
            <input
              type="number"
              min={0}
              value={expectedCount}
              onChange={(event) => setExpectedCount(event.target.value)}
              placeholder="Optional"
            />
          </label>
        </div>
        <div className="inline-notice">
          Visible matches have a boundary. Unloaded or inaccessible records may be missing.
        </div>
        <button className="button primary full-width" disabled={busy}>
          <Layers3 size={14} />
          <PendingLabel type="session.extract" target={{ sessionId: session?.id }}>
            {appendId ? "Append records" : "Collect records"}
          </PendingLabel>
        </button>
      </form>
      {lastCollection && (
        <div className="inspector-section collection-result">
          <div className="section-heading">
            <h3>{lastCollection.name}</h3>
            <span className="badge warning">{lastCollection.completeness}</span>
          </div>
          <strong>{lastCollection.recordCount} saved records</strong>
          <p className="muted">{lastCollection.terminationReason}</p>
          <p className="field-help">
            Open Collections to inspect records and export JSON, CSV or Markdown.
          </p>
        </div>
      )}
    </>
  );
}
