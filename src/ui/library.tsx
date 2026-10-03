import { useEffect, useState, type FormEvent } from "react";
import {
  ArrowRight,
  ArrowUpRight,
  Camera,
  Check,
  ChevronDown,
  Clock3,
  Download,
  ExternalLink,
  FileText,
  Film,
  FolderOpen,
  Layers3,
  Plus,
  RotateCw,
  Search,
  ShieldCheck,
  Trash2,
  X,
} from "lucide-react";
import type { Artifact, Collection, WorkspaceState } from "../shared/types";
import { PROFILE_NAME_MAX_LENGTH } from "../shared/limits";
import type { Execute, View } from "./app";

interface Props {
  view: Exclude<View, "browser" | "connections" | "settings">;
  state: WorkspaceState;
  execute: Execute;
  busy: boolean;
  onSelectProfile: (id: string) => void;
  onBrowse: () => void;
}
function date(value: string) {
  return new Date(value).toLocaleString([], {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
function bytes(value: number) {
  return value < 1024
    ? `${value} B`
    : value < 1048576
      ? `${(value / 1024).toFixed(1)} KB`
      : `${(value / 1048576).toFixed(1)} MB`;
}
function safeUrl(value: string | null) {
  if (!value) return null;
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:" ? url.href : null;
  } catch {
    return null;
  }
}
function sourceLabel(value: string) {
  try {
    return new URL(value).hostname || value;
  } catch {
    return value;
  }
}
function color(status: string) {
  return ["confirmed", "succeeded", "complete"].includes(status)
    ? "positive"
    : ["failed", "crashed"].includes(status)
      ? "negative"
      : ["uncertain", "partial", "pending", "waiting", "unknown"].includes(status)
        ? "warning"
        : "neutral";
}

function Empty({
  icon: Icon,
  title,
  children,
  onBrowse,
}: {
  icon: typeof Layers3;
  title: string;
  children: string;
  onBrowse: () => void;
}) {
  return (
    <div className="library-empty">
      <Icon size={34} strokeWidth={1.4} />
      <h2>{title}</h2>
      <p>{children}</p>
      <button className="button secondary" onClick={onBrowse}>
        Open browser workspace <ArrowRight size={14} />
      </button>
    </div>
  );
}

export function Library({ view, state, execute, busy, onSelectProfile, onBrowse }: Props) {
  const [search, setSearch] = useState("");
  const [selectedCollectionId, setSelectedCollectionId] = useState<string | null>(null);
  const [recordLimit, setRecordLimit] = useState(50);
  const [deleteCollectionId, setDeleteCollectionId] = useState<string | null>(null);
  const [selectedArtifact, setSelectedArtifact] = useState<Artifact | null>(null);
  const [artifactFilter, setArtifactFilter] = useState("all");
  const [activityFilter, setActivityFilter] = useState("all");
  const [checkpointProfileId, setCheckpointProfileId] = useState("");
  const [restoreId, setRestoreId] = useState<string | null>(null);
  const [restoreName, setRestoreName] = useState("");
  useEffect(() => {
    setSearch("");
    setSelectedArtifact(null);
  }, [view]);
  useEffect(() => {
    setRecordLimit(50);
    setDeleteCollectionId(null);
  }, [selectedCollectionId]);
  const collections = state.collections
    .filter((item) =>
      `${item.name} ${item.query} ${item.records.map((record) => record.query ?? "").join(" ")}`
        .toLowerCase()
        .includes(search.toLowerCase()),
    )
    .slice()
    .sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
  const selectedCollection =
    collections.find((item) => item.id === selectedCollectionId) ?? collections[0];
  const profileName = (id: string | null) =>
    state.profiles.find((item) => item.id === id)?.name ||
    (id ? `Profile ${id.slice(0, 8)}` : "Workspace");

  async function exportCollection(collection: Collection, format: "json" | "csv" | "markdown") {
    const result = await execute({
      type: "collection.export",
      collectionId: collection.id,
      format,
    });
    if (result?.data.artifact) {
      const anchor = document.createElement("a");
      anchor.href = `/api/artifacts/${encodeURIComponent(result.data.artifact.id)}/file`;
      anchor.download = result.data.artifact.name;
      document.body.append(anchor);
      anchor.click();
      anchor.remove();
    }
  }

  if (view === "collections")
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
              >
                <Layers3 size={17} />
                <span>
                  <strong>{item.name}</strong>
                  <small>
                    {item.records.length} records · {date(item.updatedAt)}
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
          {!selectedCollection ? (
            <Empty icon={Layers3} title="Keep the source with the insight" onBrowse={onBrowse}>
              Collect records from a page, review what was captured and export the result with its
              boundaries intact.
            </Empty>
          ) : (
            <>
              <div className="library-heading">
                <div>
                  <h2>{selectedCollection.name}</h2>
                  <p>
                    {profileName(selectedCollection.profileId)}{" "}
                    <span className="subtle-divider">·</span> Updated{" "}
                    {date(selectedCollection.updatedAt)}
                  </p>
                </div>
                <div className="button-row">
                  <details className="export-menu">
                    <summary className="button secondary">
                      <Download size={14} />
                      Export
                      <ChevronDown size={13} />
                    </summary>
                    <div className="export-options">
                      {(["json", "csv", "markdown"] as const).map((format) => (
                        <button
                          key={format}
                          disabled={busy}
                          onClick={() => void exportCollection(selectedCollection, format)}
                        >
                          {format === "markdown" ? "Markdown" : format.toUpperCase()}
                          <Download size={13} />
                        </button>
                      ))}
                    </div>
                  </details>
                  <button
                    className="icon-button"
                    aria-label="Delete collection"
                    title="Delete collection"
                    disabled={busy}
                    onClick={() => setDeleteCollectionId(selectedCollection.id)}
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
              </div>
              {deleteCollectionId === selectedCollection.id && (
                <div className="inline-confirmation">
                  <span>Delete this collection and its saved records?</span>
                  <div className="button-row">
                    <button
                      className="button small secondary"
                      onClick={() => setDeleteCollectionId(null)}
                    >
                      Keep
                    </button>
                    <button
                      className="button small danger"
                      disabled={busy}
                      onClick={async () => {
                        if (
                          await execute(
                            { type: "collection.delete", collectionId: selectedCollection.id },
                            "Collection deleted.",
                          )
                        ) {
                          setDeleteCollectionId(null);
                          setSelectedCollectionId(null);
                        }
                      }}
                    >
                      Delete collection
                    </button>
                  </div>
                </div>
              )}
              <div className="collection-boundary">
                <span className={`badge ${color(selectedCollection.completeness)}`}>
                  {selectedCollection.completeness}
                </span>
                <p>{selectedCollection.terminationReason}</p>
                <span>
                  {selectedCollection.records.length} records
                  {selectedCollection.expectedCount !== null
                    ? ` · ${selectedCollection.expectedCount} expected`
                    : ""}
                </span>
              </div>
              {selectedCollection.query && (
                <div className="collection-query">
                  <Search size={15} />
                  <span>Initial query: {selectedCollection.query}</span>
                </div>
              )}
              {selectedCollection.records.length ? (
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
                        {selectedCollection.records.slice(0, recordLimit).map((record, index) => (
                          <tr key={record.id}>
                            <td>
                              <div className="record-content">
                                <span className="record-index">{index + 1}</span>
                                <div>
                                  {record.text.length > 280 ? (
                                    <details className="record-expanded">
                                      <summary>
                                        {record.text.slice(0, 240)}… <span>Read more</span>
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
                                  {record.parentId && (
                                    <small className="record-parent">
                                      Reply to {record.parentId}
                                    </small>
                                  )}
                                </div>
                              </div>
                            </td>
                            <td>
                              {safeUrl(record.sourceUrl) ? (
                                <a
                                  className="source-link"
                                  href={safeUrl(record.sourceUrl)!}
                                  target="_blank"
                                  rel="noreferrer noopener"
                                  title={record.sourceUrl}
                                >
                                  {sourceLabel(record.sourceUrl)}
                                  <ArrowUpRight size={12} />
                                </a>
                              ) : (
                                <span className="muted break-word">{record.sourceUrl}</span>
                              )}
                              {safeUrl(record.href) && (
                                <a
                                  className="record-item-link"
                                  href={safeUrl(record.href)!}
                                  target="_blank"
                                  rel="noreferrer noopener"
                                >
                                  Open item <ExternalLink size={11} />
                                </a>
                              )}
                            </td>
                            <td>
                              <time dateTime={record.capturedAt}>{date(record.capturedAt)}</time>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                  {selectedCollection.records.length > recordLimit && (
                    <div className="load-more">
                      <button
                        className="button secondary"
                        onClick={() => setRecordLimit((limit) => limit + 50)}
                      >
                        Show next {Math.min(50, selectedCollection.records.length - recordLimit)}{" "}
                        records
                      </button>
                      <span>
                        {recordLimit} of {selectedCollection.records.length} shown
                      </span>
                    </div>
                  )}
                </>
              ) : (
                <div className="compact-empty">
                  <p>No records matched this collection.</p>
                  <span>
                    Its query and capture boundary are still retained. Adjust the selector in the
                    browser to collect again.
                  </span>
                </div>
              )}
            </>
          )}
        </section>
      </div>
    );

  if (view === "operations") {
    const proposals = state.proposals
      .filter((item) => activityFilter === "all" || ["pending", "uncertain"].includes(item.status))
      .slice()
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
    const operations = state.operations
      .filter(
        (item) =>
          activityFilter === "all" || ["failed", "uncertain", "waiting"].includes(item.status),
      )
      .slice()
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
    return (
      <div className="library-page activity-page">
        <div className="library-toolbar">
          <div className="segmented-control" aria-label="Activity filter">
            <button
              className={activityFilter === "all" ? "active" : ""}
              onClick={() => setActivityFilter("all")}
            >
              All activity
            </button>
            <button
              className={activityFilter === "attention" ? "active" : ""}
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
                  {proposals.map((proposal) => {
                    const current = state.sessions.find((item) => item.id === proposal.sessionId);
                    const available = current?.status === "running" && !current.cleanupPending;
                    const verificationAvailable = state.sessions.some(
                      (session) =>
                        session.profileId === proposal.profileId &&
                        session.status === "running" &&
                        !session.cleanupPending,
                    );
                    return (
                      <article className="review-row" key={proposal.id}>
                        <div className="review-icon">
                          <ShieldCheck size={18} />
                        </div>
                        <div className="review-body">
                          <div className="section-heading">
                            <h3>{proposal.title}</h3>
                            <span className={`badge ${color(proposal.status)}`}>
                              {proposal.status}
                            </span>
                          </div>
                          <p className="review-context">
                            {profileName(proposal.profileId)} · {date(proposal.createdAt)}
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
                          {proposal.evidence && (
                            <p className="evidence-text">{proposal.evidence}</p>
                          )}
                          {proposal.error && <p className="error-text">{proposal.error}</p>}
                          {proposal.status === "failed" && (
                            <p className="field-help">
                              Open the profile, fix the reported cause, then use Write to prepare a
                              new operation.
                            </p>
                          )}
                          {proposal.status === "uncertain" && (
                            <p className="field-help">
                              The outcome is unconfirmed. Inspect or verify it before considering
                              another submission.
                            </p>
                          )}
                          <div className="button-row">
                            {proposal.status === "pending" && (
                              <>
                                <button
                                  className="button small primary"
                                  disabled={busy || !available || current.control !== "human"}
                                  title={
                                    current?.control !== "human"
                                      ? "Open the session and take control before approving"
                                      : "Approve and dispatch the declared action"
                                  }
                                  onClick={() =>
                                    void execute({
                                      type: "proposal.approve",
                                      proposalId: proposal.id,
                                    })
                                  }
                                >
                                  <Check size={13} />
                                  Approve
                                </button>
                                <button
                                  className="button small secondary"
                                  disabled={busy}
                                  onClick={() =>
                                    void execute({
                                      type: "proposal.reject",
                                      proposalId: proposal.id,
                                    })
                                  }
                                >
                                  Reject
                                </button>
                              </>
                            )}
                            {proposal.status === "uncertain" && (
                              <button
                                className="button small secondary"
                                disabled={busy || !verificationAvailable}
                                onClick={() =>
                                  void execute({ type: "proposal.verify", proposalId: proposal.id })
                                }
                              >
                                <Search size={13} />
                                Verify outcome
                              </button>
                            )}
                            <button
                              className="button small quiet"
                              onClick={() => onSelectProfile(proposal.profileId)}
                            >
                              Open profile <ArrowUpRight size={13} />
                            </button>
                          </div>
                        </div>
                      </article>
                    );
                  })}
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
                            {profileName(operation.profileId)} · {operation.actor}
                          </small>
                        </span>
                        <span className={`badge ${color(operation.status)}`}>
                          {operation.status}
                        </span>
                        <time dateTime={operation.createdAt}>{date(operation.createdAt)}</time>
                        <ChevronDown size={13} />
                      </summary>
                      <div className="timeline-detail">
                        <dl className="detail-list">
                          <div>
                            <dt>Operation</dt>
                            <dd className="mono">{operation.type}</dd>
                          </div>
                          <div>
                            <dt>Started</dt>
                            <dd>{date(operation.createdAt)}</dd>
                          </div>
                          {operation.completedAt && (
                            <div>
                              <dt>Completed</dt>
                              <dd>{date(operation.completedAt)}</dd>
                            </div>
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

  if (view === "artifacts") {
    const artifacts = state.artifacts
      .filter(
        (item) =>
          (artifactFilter === "all" || item.kind === artifactFilter) &&
          item.name.toLowerCase().includes(search.toLowerCase()),
      )
      .slice()
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
    return (
      <div className="library-page">
        <div className="library-toolbar">
          <label className="search-field toolbar-search">
            <Search size={15} />
            <input
              aria-label="Search artifacts"
              placeholder="Search files"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </label>
          <select
            aria-label="Artifact type"
            value={artifactFilter}
            onChange={(event) => setArtifactFilter(event.target.value)}
          >
            <option value="all">All files</option>
            <option value="screenshot">Screenshots</option>
            <option value="recording">Recordings</option>
            <option value="json">JSON</option>
            <option value="csv">CSV</option>
            <option value="markdown">Markdown</option>
          </select>
          <span className="muted toolbar-count">{artifacts.length} files</span>
        </div>
        {!state.artifacts.length ? (
          <Empty icon={FolderOpen} title="Evidence you can come back to" onBrowse={onBrowse}>
            Capture a screenshot, record a session or export a collection. The actual files stay
            available here.
          </Empty>
        ) : !artifacts.length ? (
          <div className="compact-empty">
            <p>No matching files.</p>
            <span>Try a different name or file type.</span>
          </div>
        ) : (
          <div className="artifacts-table-wrap">
            <table className="artifact-table">
              <thead>
                <tr>
                  <th scope="col">File</th>
                  <th scope="col">Profile</th>
                  <th scope="col">Created</th>
                  <th scope="col">Size</th>
                  <th scope="col">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {artifacts.map((artifact) => (
                  <tr key={artifact.id}>
                    <td>
                      <div className="file-name">
                        {artifact.kind === "screenshot" ? (
                          <Camera size={19} />
                        ) : artifact.kind === "recording" ? (
                          <Film size={19} />
                        ) : (
                          <FileText size={19} />
                        )}
                        <span>
                          <strong>{artifact.name}</strong>
                          <small>
                            {artifact.kind === "json" || artifact.kind === "csv"
                              ? artifact.kind.toUpperCase()
                              : artifact.kind}
                          </small>
                        </span>
                      </div>
                    </td>
                    <td>{profileName(artifact.profileId)}</td>
                    <td>
                      <time dateTime={artifact.createdAt}>{date(artifact.createdAt)}</time>
                    </td>
                    <td className="tabular">{bytes(artifact.bytes)}</td>
                    <td>
                      <div className="button-row">
                        {(artifact.kind === "screenshot" || artifact.kind === "recording") && (
                          <button
                            className="button small quiet"
                            onClick={() =>
                              setSelectedArtifact(
                                selectedArtifact?.id === artifact.id ? null : artifact,
                              )
                            }
                          >
                            {selectedArtifact?.id === artifact.id ? "Close preview" : "Preview"}
                          </button>
                        )}
                        <a
                          className="icon-button"
                          href={`/api/artifacts/${encodeURIComponent(artifact.id)}/file`}
                          download={artifact.name}
                          aria-label={`Download ${artifact.name}`}
                        >
                          <Download size={16} />
                        </a>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {selectedArtifact && (
          <section className="artifact-preview">
            <div className="section-heading">
              <h2>{selectedArtifact.name}</h2>
              <button
                className="icon-button"
                aria-label="Close artifact preview"
                onClick={() => setSelectedArtifact(null)}
              >
                <X size={17} />
              </button>
            </div>
            {selectedArtifact.kind === "screenshot" ? (
              <img
                src={`/api/artifacts/${encodeURIComponent(selectedArtifact.id)}/file`}
                alt={selectedArtifact.name}
              />
            ) : (
              <video
                controls
                preload="metadata"
                src={`/api/artifacts/${encodeURIComponent(selectedArtifact.id)}/file`}
              >
                Your browser cannot play this recording. Use its download button.
              </video>
            )}
          </section>
        )}
      </div>
    );
  }

  const checkpointProfileReserved = (id: string) =>
    state.sessions.some(
      (session) =>
        session.profileId === id &&
        (session.status === "running" || session.status === "starting" || session.cleanupPending),
    );
  async function saveCheckpoint(event: FormEvent) {
    event.preventDefault();
    if (checkpointProfileId && !checkpointProfileReserved(checkpointProfileId))
      await execute(
        { type: "checkpoint.create", profileId: checkpointProfileId },
        "Checkpoint saved.",
      );
  }
  return (
    <div className="library-page checkpoint-page">
      <div className="checkpoint-intro">
        <div>
          <h2>A restore point, with clear boundaries</h2>
          <p>
            Checkpoints preserve the state listed in their manifest. Restoring creates a new
            profile; some websites may still require you to sign in again.
          </p>
        </div>
        <RotateCw size={29} strokeWidth={1.3} />
      </div>
      <form className="checkpoint-create" onSubmit={(event) => void saveCheckpoint(event)}>
        <label className="field">
          Save a checkpoint of
          <select
            value={checkpointProfileId}
            required
            onChange={(event) => setCheckpointProfileId(event.target.value)}
          >
            <option value="">Choose a saved profile</option>
            {state.profiles
              .filter((profile) => profile.mode !== "quick")
              .map((profile) => (
                <option
                  key={profile.id}
                  value={profile.id}
                  disabled={checkpointProfileReserved(profile.id)}
                >
                  {profile.name}
                  {checkpointProfileReserved(profile.id) ? " · stop session first" : ""}
                </option>
              ))}
          </select>
        </label>
        <button
          className="button primary"
          disabled={busy || !checkpointProfileId || checkpointProfileReserved(checkpointProfileId)}
          title={
            checkpointProfileReserved(checkpointProfileId)
              ? "Stop this session before saving a checkpoint"
              : "Save supported profile state"
          }
        >
          <Plus size={15} />
          Save checkpoint
        </button>
      </form>
      {!state.checkpoints.length ? (
        <div className="compact-empty">
          <RotateCw size={26} />
          <p>No checkpoints saved yet</p>
          <span>Choose a saved profile above to preserve the supported state.</span>
        </div>
      ) : (
        <div className="checkpoint-list">
          {state.checkpoints
            .slice()
            .sort((a, b) => b.createdAt.localeCompare(a.createdAt))
            .map((checkpoint) => (
              <article className="checkpoint-row" key={checkpoint.id}>
                <div className="checkpoint-title">
                  <div>
                    <h3>{checkpoint.profileName}</h3>
                    <p>
                      {date(checkpoint.createdAt)} · {bytes(checkpoint.bytes)} ·{" "}
                      {checkpoint.engine === "fingerprint"
                        ? "Fingerprint engine"
                        : "Native Chromium"}
                    </p>
                  </div>
                  <button
                    className="button secondary small"
                    disabled={busy}
                    onClick={() => {
                      setRestoreId(restoreId === checkpoint.id ? null : checkpoint.id);
                      setRestoreName(
                        `${checkpoint.profileName.slice(0, PROFILE_NAME_MAX_LENGTH - " restored".length)} restored`,
                      );
                    }}
                  >
                    <RotateCw size={13} />
                    Restore as new profile
                  </button>
                </div>
                <div className="checkpoint-coverage">
                  <div>
                    <h4>Included</h4>
                    <ul>
                      {checkpoint.coverage.map((item) => (
                        <li key={item}>{item}</li>
                      ))}
                    </ul>
                  </div>
                  <div>
                    <h4>Outside this checkpoint</h4>
                    <ul>
                      {checkpoint.exclusions.map((item) => (
                        <li key={item}>{item}</li>
                      ))}
                    </ul>
                  </div>
                </div>
                <div className="checkpoint-integrity">
                  <LockIcon />
                  <span>Integrity</span>
                  <code title={checkpoint.integrity}>{checkpoint.integrity.slice(0, 24)}…</code>
                </div>
                {restoreId === checkpoint.id && (
                  <form
                    className="restore-form"
                    onSubmit={async (event) => {
                      event.preventDefault();
                      const result = await execute(
                        {
                          type: "checkpoint.restore",
                          checkpointId: checkpoint.id,
                          name: restoreName.trim(),
                        },
                        "Checkpoint restored into a new profile.",
                      );
                      if (result?.data.profile) {
                        setRestoreId(null);
                        onSelectProfile(result.data.profile.id);
                      }
                    }}
                  >
                    <label className="field">
                      New profile name
                      <input
                        required
                        maxLength={PROFILE_NAME_MAX_LENGTH}
                        value={restoreName}
                        onChange={(event) => setRestoreName(event.target.value)}
                      />
                    </label>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button secondary"
                        onClick={() => setRestoreId(null)}
                      >
                        Cancel
                      </button>
                      <button className="button primary" disabled={busy}>
                        Restore checkpoint
                      </button>
                    </div>
                  </form>
                )}
              </article>
            ))}
        </div>
      )}
    </div>
  );
}

function LockIcon() {
  return <ShieldCheck size={13} />;
}
