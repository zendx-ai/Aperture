import { PendingLabel } from "./pending-label";
import { memo, useEffect, useState } from "react";
import { ChevronDown, Download, Layers3, Search, Trash2 } from "lucide-react";
import type { CollectionRecord, CollectionSummary, WorkspaceState } from "../shared/types";
import { usePagedCommand } from "./use-paged-command";
import { query, useClient, type Execute } from "./client";
import { ProfileLink } from "./open-in-profile";
import { download, pageLabel } from "./common";
import { color, date, Empty, profileName, safeUrl } from "./library.common";

const recordSegments = new Intl.Segmenter(undefined, { granularity: "grapheme" });
function recordPreview(text: string) {
  let preview = "";
  let count = 0;
  for (const { segment } of recordSegments.segment(text)) {
    if (count++ === 240) break;
    preview += segment;
  }
  return preview;
}

export function CollectionsPage({
  initialId = null,
  state,
  onBrowse,
}: {
  initialId?: string | null;
  state: WorkspaceState;
  onBrowse: () => void;
}) {
  const { refresh } = useClient();
  const [search, setSearch] = useState("");
  const [selectedCollectionId, setSelectedCollectionId] = useState<string | null>(initialId);
  const collections = state.collections
    .filter((item) => `${item.name} ${item.query}`.toLowerCase().includes(search.toLowerCase()))
    .toSorted((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  const implicitCollection = state.collections.reduce<CollectionSummary | undefined>(
    (latest, item) => (!latest || item.updatedAt > latest.updatedAt ? item : latest),
    undefined,
  );
  // A group capture receipt can arrive before the coalesced state read.
  // Never substitute another collection for an explicit operator choice.
  useEffect(() => {
    if (!selectedCollectionId && implicitCollection) setSelectedCollectionId(implicitCollection.id);
  }, [implicitCollection, selectedCollectionId]);
  const selectedCollection = selectedCollectionId
    ? state.collections.find((item) => item.id === selectedCollectionId)
    : implicitCollection;
  if (!state.collections.length && !selectedCollectionId) {
    return (
      <Empty icon={Layers3} title="No collections yet" onBrowse={onBrowse}>
        Start a session and open Collect in the browser inspector to save records from a page.
      </Empty>
    );
  }
  return (
    <div className="collections-layout">
      <section className="collection-catalogue" aria-label="Saved collections">
        <div className="pane-heading">
          <h2>
            Saved collections <span className="count">{state.collections.length}</span>
          </h2>
        </div>
        <label className="search-field">
          <Search size={15} />
          <input
            aria-label="Search collections"
            placeholder="Search collections"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
        </label>
        <div className="collection-list">
          {collections.map((item) => (
            <button
              key={item.id}
              className={`collection-select ${selectedCollection?.id === item.id ? "selected" : ""}`}
              onClick={() => setSelectedCollectionId(item.id)}
              data-menu-scope={item.name}
              data-menu-action="Open collection"
              data-copy-id={item.id}
            >
              <Layers3 size={17} />
              <span>
                <strong>{item.name}</strong>
                <small>
                  {item.recordCount} records · {date(item.updatedAt)}
                </small>
                <span className={`badge ${color(item.completeness)}`}>{item.completeness}</span>
              </span>
            </button>
          ))}
          {!collections.length && (
            <div className="list-empty">
              <Layers3 size={24} />
              <p>{search ? "No matching collections" : "Research lives here"}</p>
              <span>
                {search
                  ? "Try another name or research note."
                  : "Use Collect in a browser session to save your first set of records."}
              </span>
            </div>
          )}
        </div>
      </section>
      <section className="collection-detail" aria-label="Collection records">
        {!selectedCollection && selectedCollectionId ? (
          <div className="center-state" role="status">
            <p>This collection hasn’t appeared in the list yet. It may have been removed.</p>
            <button type="button" className="button secondary" onClick={() => void refresh()}>
              Refresh collections
            </button>
          </div>
        ) : !selectedCollection ? (
          <Empty icon={Layers3} title="Choose a collection" onBrowse={onBrowse}>
            Choose a saved collection to see its records and sources.
          </Empty>
        ) : (
          <CollectionDetail
            key={selectedCollection.id}
            collection={selectedCollection}
            profileName={profileName(state, selectedCollection.profileId)}
            profileStatus={(() => {
              if (!selectedCollection.profileId) return null;
              const owner = state.profiles.find((p) => p.id === selectedCollection.profileId);
              return !owner ? "deleted" : owner.trashedAt ? "trashed" : null;
            })()}
            onDeleted={() => setSelectedCollectionId(null)}
          />
        )}
      </section>
    </div>
  );
}
function CollectionDetail({
  collection,
  profileName,
  profileStatus,
  onDeleted,
}: {
  collection: CollectionSummary;
  profileName: string;
  profileStatus: "trashed" | "deleted" | null;
  onDeleted: () => void;
}) {
  const { execute, pendingTarget } = useClient();
  const busy = pendingTarget({ collectionId: collection.id });
  const profilePending = pendingTarget({ profileId: collection.profileId });
  const {
    items: records,
    nextCursor,
    loading,
    loadError,
    loadMore,
    retry,
  } = usePagedCommand(
    async (input, signal) => {
      const result = await query(
        { type: "collection.records", collectionId: collection.id, input, omitState: true },
        signal,
      );
      if (!result.data.collectionRecords)
        throw new Error("The service returned no collection records.");
      return result.data.collectionRecords;
    },
    JSON.stringify(collection),
    "Records could not be loaded. Retry loading.",
  );
  const [deleteCollection, setDeleteCollection] = useState(false);
  async function exportCollection(
    collection: CollectionSummary,
    format: "json" | "csv" | "markdown",
  ) {
    const result = await execute({
      type: "collection.export",
      collectionId: collection.id,
      format,
    });
    if (result?.data.artifact) {
      download(
        `/api/artifacts/${encodeURIComponent(result.data.artifact.id)}/file`,
        result.data.artifact.name,
        true,
      );
    }
  }

  return (
    <>
      <div
        data-menu-scope={collection.name}
        data-copy-id={collection.id}
        className="library-heading"
      >
        <div>
          <h2>{collection.name}</h2>
          <p>
            {profileName}{" "}
            {profileStatus === "trashed" && <span className="status-chip warning">In Trash</span>}
            {profileStatus === "deleted" && (
              <span className="status-chip">Deleted profile</span>
            )}{" "}
            <span className="subtle-divider">·</span> Updated {date(collection.updatedAt)}
          </p>
        </div>
        <div className="button-row">
          <details className="export-menu">
            <summary data-menu-action="Export collection" className="button secondary">
              <Download size={14} />
              Export
              <ChevronDown size={13} />
            </summary>
            <div className="export-options">
              {(["json", "csv", "markdown"] as const).map((format) => (
                <button
                  key={format}
                  disabled={busy}
                  onClick={() => void exportCollection(collection, format)}
                >
                  <PendingLabel type="collection.export" target={{ collectionId: collection.id }}>
                    {format === "markdown" ? "Markdown" : format.toUpperCase()}
                  </PendingLabel>
                  <Download size={13} />
                </button>
              ))}
            </div>
          </details>
          <button
            className="icon-button"
            data-menu-action="Delete collection"
            data-menu-danger=""
            aria-label="Delete collection"
            title="Delete collection"
            disabled={busy}
            onClick={() => setDeleteCollection(true)}
          >
            <Trash2 size={16} />
          </button>
        </div>
      </div>
      {deleteCollection && (
        <div className="inline-confirmation">
          <span>Delete this collection and its saved records?</span>
          <div className="button-row">
            <button className="button small secondary" onClick={() => setDeleteCollection(false)}>
              Keep
            </button>
            <button
              className="button small danger"
              disabled={busy}
              onClick={async () => {
                if (
                  await execute(
                    { type: "collection.delete", collectionId: collection.id },
                    { success: "Collection deleted." },
                  )
                ) {
                  setDeleteCollection(false);
                  onDeleted();
                }
              }}
            >
              Delete collection
            </button>
          </div>
        </div>
      )}
      <div className="collection-boundary">
        <span className={`badge ${color(collection.completeness)}`}>{collection.completeness}</span>
        <p>{collection.terminationReason}</p>
        <span>
          {collection.recordCount} records
          {collection.expectedCount !== null ? ` · ${collection.expectedCount} expected` : ""}
        </span>
      </div>
      {collection.query && (
        <div className="collection-query">
          <Search size={15} />
          <span>Initial query: {collection.query}</span>
        </div>
      )}
      {loadError && (
        <p className="inline-error" role="alert">
          {loadError}{" "}
          <button className="text-button" onClick={retry}>
            Retry loading
          </button>
        </p>
      )}
      {collection.recordCount ? (
        <>
          <div className="records-table-wrap">
            <table className="records-table">
              <thead>
                <tr>
                  <th scope="col">Record</th>
                  <th scope="col">Source</th>
                  <th scope="col">Captured</th>
                </tr>
              </thead>
              <tbody>
                {records.map((record, index) => (
                  <CollectionRow
                    key={record.id}
                    {...record}
                    index={index}
                    profileId={collection.profileId}
                    execute={execute}
                    profilePending={profilePending}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </>
      ) : (
        <div className="compact-empty">
          <p>
            {collection.omittedByReadLimit
              ? "No records saved within the text and node limits."
              : "No records matched this collection."}
          </p>
          <span>
            Its query and capture boundary are still retained. Adjust the selector in the browser to
            collect again.
          </span>
        </div>
      )}
      {(nextCursor || loading || records.length > 0) && (
        <div className="load-more">
          {nextCursor && (
            <button className="button secondary" disabled={loading} onClick={loadMore}>
              Load more
            </button>
          )}
          <span role="status">
            {loading && !records.length
              ? "Loading records…"
              : `${records.length} of ${collection.recordCount} shown`}
          </span>
        </div>
      )}
    </>
  );
}

// Pass scalar record fields so a paginated refresh can reuse unchanged rows
// even when the response contains newly decoded objects.
const CollectionRow = memo(function CollectionRow({
  index,
  profileId,
  execute,
  profilePending,
  ...record
}: CollectionRecord & {
  index: number;
  profileId: string;
  execute: Execute;
  profilePending: boolean;
}) {
  return (
    <tr>
      <td>
        <div className="record-content">
          <span className="record-index">{index + 1}</span>
          <div>
            {record.text.length > 280 ? (
              <details className="record-expanded">
                <summary>
                  {recordPreview(record.text)}… <span>Read more</span>
                </summary>
                <p>{record.text}</p>
              </details>
            ) : (
              <p>{record.text}</p>
            )}
            <small className="record-parent">
              {record.query === null
                ? "Query not recorded (legacy)"
                : `Query: ${record.query || "(empty)"}`}
            </small>
            {record.truncated && <small className="badge warning">Text clipped</small>}
            {record.parentId && <small className="record-parent">Reply to {record.parentId}</small>}
          </div>
        </div>
      </td>
      <td>
        <span className="source-link" title={record.sourceUrl}>
          {pageLabel(record.sourceUrl)}
        </span>
        {safeUrl(record.sourceUrl) && (
          <ProfileLink
            profileId={profileId}
            execute={execute}
            pending={profilePending}
            url={record.sourceUrl}
          />
        )}
        {safeUrl(record.href) && record.href && (
          <div className="record-item-link">
            <small>Item link</small>
            <ProfileLink
              profileId={profileId}
              execute={execute}
              pending={profilePending}
              url={record.href}
            />
          </div>
        )}
      </td>
      <td>
        <time dateTime={record.capturedAt}>{date(record.capturedAt)}</time>
      </td>
    </tr>
  );
});
