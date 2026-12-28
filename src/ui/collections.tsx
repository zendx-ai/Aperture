import { PendingLabel } from "./pending-label";
import { memo, useEffect, useRef, useState } from "react";
import { ChevronDown, Download, Layers3, ListChecks, Search, Trash2 } from "lucide-react";
import type { CollectionRecord, CollectionSummary, WorkspaceState } from "../shared/types";
import { usePagedCommand } from "./use-paged-command";
import { query, useClient, type Execute } from "./client";
import { ProfileLink } from "./open-in-profile";
import { download } from "./common";
import { color, date, Empty, profileName, safeUrl } from "./library.common";
import "./collections.css";

const coverageLabels = {
  partial: "Limited coverage",
  complete: "Complete",
  unknown: "Coverage unknown",
};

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
  onArtifacts,
  onTasks,
}: {
  initialId?: string | null;
  state: WorkspaceState;
  onBrowse: () => void;
  onArtifacts: () => void;
  onTasks: () => void;
}) {
  const { refresh } = useClient();
  const [search, setSearch] = useState("");
  const searchInput = useRef<HTMLInputElement>(null);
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
  const selectionHidden =
    selectedCollection && !collections.some((item) => item.id === selectedCollection.id);
  if (!state.collections.length && !selectedCollectionId) {
    return (
      <Empty icon={Layers3} title="No collections yet" onBrowse={onBrowse}>
        Start a browser session and choose Collect to save records from one page. For repeated
        collections and run results,{" "}
        <button type="button" className="text-button" onClick={onTasks}>
          open Tasks
        </button>
        .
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
            ref={searchInput}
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
              aria-current={selectedCollection?.id === item.id ? "true" : undefined}
              onClick={() => setSelectedCollectionId(item.id)}
              data-menu-scope={item.name}
              data-menu-action="Open collection"
              data-copy-id={item.id}
            >
              <Layers3 size={17} />
              <span>
                <strong>{item.name}</strong>
                <small>
                  {item.recordCount} {item.recordCount === 1 ? "record" : "records"} ·{" "}
                  {date(item.updatedAt)}
                </small>
                <span className={`badge ${color(item.completeness)}`}>
                  {coverageLabels[item.completeness]}
                </span>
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
        <button className="text-button collection-tasks" type="button" onClick={onTasks}>
          <ListChecks size={14} /> View task runs
        </button>
      </section>
      <section className="collection-detail" aria-label="Collection records">
        {selectionHidden && (
          <div className="collection-filter-notice">
            <p role="status">The open collection is hidden by this search.</p>
            <button
              type="button"
              className="text-button"
              onClick={() => {
                setSearch("");
                searchInput.current?.focus();
              }}
            >
              Clear search
            </button>
          </div>
        )}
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
            onArtifacts={onArtifacts}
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
  onArtifacts,
}: {
  collection: CollectionSummary;
  profileName: string;
  profileStatus: "trashed" | "deleted" | null;
  onDeleted: () => void;
  onArtifacts: () => void;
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
  const exportMenu = useRef<HTMLDetailsElement>(null);
  const exportTrigger = useRef<HTMLElement>(null);
  const [exportFeedback, setExportFeedback] = useState<
    { error: string } | { name: string; downloadRequested: boolean; csv: boolean } | null
  >(null);

  async function exportCollection(format: "json" | "csv" | "markdown") {
    if (busy) return;
    setExportFeedback(null);
    const result = await execute(
      { type: "collection.export", collectionId: collection.id, format },
      { onError: (message) => setExportFeedback({ error: message }) },
    );
    if (!result) return;
    const artifact = result.data.artifact;
    if (!artifact?.id || !artifact.name) {
      setExportFeedback({ error: "The service did not confirm a saved export." });
      return;
    }
    const menu = exportMenu.current;
    if (menu?.open) {
      if (menu.contains(document.activeElement)) exportTrigger.current?.focus();
      menu.open = false;
    }
    let downloadRequested = false;
    try {
      download(`/api/artifacts/${encodeURIComponent(artifact.id)}/file`, artifact.name, true);
      downloadRequested = true;
    } catch {
      // The saved artifact remains available if requesting the download fails.
    }
    setExportFeedback({ name: artifact.name, downloadRequested, csv: format === "csv" });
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
            {profileStatus === "deleted" ? (
              <span className="status-chip">Original profile unavailable</span>
            ) : (
              profileName
            )}{" "}
            {profileStatus === "trashed" && <span className="status-chip warning">In Trash</span>}{" "}
            <span className="subtle-divider">·</span> Updated {date(collection.updatedAt)}
          </p>
        </div>
        <div className="button-row">
          <details
            ref={exportMenu}
            className="export-menu"
            onKeyDown={(event) => {
              if (event.key !== "Escape" || !event.currentTarget.open) return;
              event.preventDefault();
              event.currentTarget.open = false;
              exportTrigger.current?.focus();
            }}
          >
            <summary
              ref={exportTrigger}
              data-menu-action="Export collection"
              className="button secondary"
            >
              <Download size={14} />
              Export
              <ChevronDown size={13} />
            </summary>
            <div className="export-options">
              {(["json", "csv", "markdown"] as const).map((format) => (
                <button
                  key={format}
                  type="button"
                  aria-disabled={busy}
                  onClick={() => void exportCollection(format)}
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
      <div className="collection-export-feedback">
        <p role="status">
          {exportFeedback &&
            ("error" in exportFeedback ? (
              exportFeedback.error
            ) : (
              <>
                <strong>{exportFeedback.name}</strong> saved in Artifacts.{" "}
                {exportFeedback.downloadRequested
                  ? "Browser download requested."
                  : "Browser download could not be requested."}
                {exportFeedback.csv &&
                  " The UTF-8 CSV includes text, links, sources and capture times."}
              </>
            ))}
        </p>
        {exportFeedback && (
          <button type="button" className="text-button" onClick={onArtifacts}>
            View Artifacts
          </button>
        )}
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
        <div className="collection-coverage">
          <strong>
            {collection.recordCount} saved {collection.recordCount === 1 ? "record" : "records"}
          </strong>
          {collection.expectedCount !== null && <span>{collection.expectedCount} estimated</span>}
          <span className={`badge ${color(collection.completeness)}`}>
            {coverageLabels[collection.completeness]}
          </span>
        </div>
        <p>{collection.terminationReason}</p>
      </div>
      {collection.query && (
        <div className="collection-query">
          <span>Initial query · {collection.query}</span>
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
                    profileId={profileStatus ? null : collection.profileId}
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
  profileId: string | null;
  execute: Execute;
  profilePending: boolean;
}) {
  const source = safeUrl(record.sourceUrl);
  const item = safeUrl(record.href);
  const sameLink = source !== null && source === item;
  const sourceLabel = sameLink ? "Source page and item link" : "Source page";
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
        <div
          className="record-address"
          role="group"
          aria-label={`${sourceLabel} for record ${index + 1}`}
        >
          <span className="record-address-label">{sourceLabel}</span>
          <span className="record-url" title={record.sourceUrl}>
            {record.sourceUrl}
          </span>
          {source && (
            <ProfileLink
              profileId={profileId}
              execute={execute}
              pending={profilePending}
              url={record.sourceUrl}
            />
          )}
        </div>
        {record.href && !sameLink && (
          <div
            className="record-address"
            role="group"
            aria-label={`Item link for record ${index + 1}`}
          >
            <span className="record-address-label">Item link</span>
            <span className="record-url" title={record.href}>
              {record.href}
            </span>
            {item && (
              <ProfileLink
                profileId={profileId}
                execute={execute}
                pending={profilePending}
                url={record.href}
              />
            )}
          </div>
        )}
      </td>
      <td>
        <time dateTime={record.capturedAt}>{date(record.capturedAt)}</time>
      </td>
    </tr>
  );
});
