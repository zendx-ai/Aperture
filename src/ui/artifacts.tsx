import { useLayoutEffect, useRef, useState } from "react";
import { Camera, Download, FileText, Film, FolderOpen, Search, Trash2, X } from "lucide-react";
import type { Artifact, WorkspaceState } from "../shared/types";
import { CaptureReplayPage } from "./capture-replay";
import { useClient } from "./client";
import { bytes } from "./common";
import { date, Empty, profileName, ProfileStatusBadge } from "./library.common";

function artifactFormat(artifact: Artifact) {
  const mimeType = artifact.mimeType.toLowerCase().split(";", 1)[0];
  const name = artifact.name.toLowerCase();
  if (mimeType === "application/json" || name.endsWith(".json")) return "json";
  if (mimeType === "text/csv" || name.endsWith(".csv")) return "csv";
  if (
    mimeType === "text/markdown" ||
    mimeType === "text/x-markdown" ||
    name.endsWith(".md") ||
    name.endsWith(".markdown")
  )
    return "markdown";
  return null;
}

function artifactLabel(artifact: Artifact) {
  if (artifact.kind === "response-evidence") return "Response evidence";
  if (artifact.kind === "run-result") return "Run export";
  if (artifact.kind === "json" || artifact.kind === "csv") return artifact.kind.toUpperCase();
  return artifact.kind;
}

export function ArtifactsPage({
  state,
  onBrowse,
}: {
  state: WorkspaceState;
  onBrowse: () => void;
}) {
  const { execute, pendingTarget } = useClient();
  const [search, setSearch] = useState("");
  const [selectedArtifact, setSelectedArtifact] = useState<Artifact | null>(null);
  const [artifactFilter, setArtifactFilter] = useState("all");
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [replay, setReplay] = useState<{ artifactId: string; open: boolean }>();
  const replayButton = useRef<HTMLButtonElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const replayArtifact = replay?.open
    ? state.artifacts.find(
        (artifact) => artifact.id === replay.artifactId && artifact.kind === "response-evidence",
      )
    : undefined;
  if (replay?.open && !replayArtifact) setReplay({ ...replay, open: false });

  useLayoutEffect(() => {
    if (replay && !replay.open) (replayButton.current ?? searchInput.current)?.focus();
  }, [replay]);

  if (replayArtifact) {
    return (
      <CaptureReplayPage
        key={replayArtifact.id}
        artifactId={replayArtifact.id}
        artifactName={replayArtifact.name}
        onClose={() => setReplay({ artifactId: replayArtifact.id, open: false })}
      />
    );
  }
  const runNames = new Map(state.runs.map((run) => [run.id, run.name]));
  const taskName = (item: Artifact) =>
    item.owner?.kind === "run" ? runNames.get(item.owner.id) : undefined;
  const query = search.trim().toLowerCase();
  const artifacts = state.artifacts
    .filter(
      (item) =>
        (artifactFilter === "all" ||
          item.kind === artifactFilter ||
          artifactFormat(item) === artifactFilter) &&
        (item.name.toLowerCase().includes(query) || taskName(item)?.toLowerCase().includes(query)),
    )
    .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt));
  return (
    <div className="library-page">
      <div className="library-toolbar">
        <label className="search-field toolbar-search">
          <Search size={15} />
          <input
            ref={searchInput}
            aria-label="Search artifacts"
            placeholder="Search files or recent runs"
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
          <option value="response-evidence">Response evidence</option>
          <option value="json">JSON</option>
          <option value="csv">CSV</option>
          <option value="markdown">Markdown</option>
        </select>
        <span className="muted toolbar-count">
          {artifacts.length} {artifacts.length === 1 ? "file" : "files"}
        </span>
      </div>
      {!state.artifacts.length ? (
        <Empty icon={FolderOpen} title="No files yet" onBrowse={onBrowse}>
          Capture a screenshot, record a session or export a collection to see your files here.
        </Empty>
      ) : !artifacts.length ? (
        <div className="compact-empty">
          <p>No matching files.</p>
          <button
            type="button"
            className="text-button"
            onClick={() => {
              setSearch("");
              setArtifactFilter("all");
            }}
          >
            Clear filters
          </button>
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
                <tr data-menu-scope={artifact.name} data-copy-id={artifact.id} key={artifact.id}>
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
                        {taskName(artifact) && <small>{taskName(artifact)}</small>}
                        <small>
                          {artifactLabel(artifact)}
                          {artifact.kind === "recording" &&
                            !!artifact.skippedFrames &&
                            ` · ${artifact.skippedFrames} frames skipped`}
                        </small>
                      </span>
                    </div>
                  </td>
                  <td>
                    {profileName(state, artifact.profileId)}{" "}
                    <ProfileStatusBadge state={state} profileId={artifact.profileId} />
                  </td>
                  <td>
                    <time dateTime={artifact.createdAt}>{date(artifact.createdAt)}</time>
                  </td>
                  <td className="tabular">{bytes(artifact.bytes)}</td>
                  <td>
                    <div className="button-row">
                      {artifact.kind === "response-evidence" && (
                        <button
                          ref={replay?.artifactId === artifact.id ? replayButton : undefined}
                          type="button"
                          className="button small secondary"
                          data-menu-action="Open offline"
                          onClick={() => setReplay({ artifactId: artifact.id, open: true })}
                        >
                          Open offline
                        </button>
                      )}
                      {(artifact.kind === "screenshot" || artifact.kind === "recording") && (
                        <button
                          data-menu-action={
                            selectedArtifact?.id === artifact.id ? "Close preview" : "Preview file"
                          }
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
                        data-menu-action="Download file"
                        aria-label={`Download ${artifact.name}`}
                      >
                        <Download size={16} />
                      </a>
                      {(!artifact.owner ||
                        artifact.owner.kind === "session" ||
                        artifact.owner.kind === "profile") &&
                        (confirmDeleteId === artifact.id ? (
                          <button
                            type="button"
                            className="button small danger"
                            disabled={pendingTarget({ artifactId: artifact.id })}
                            onClick={async () => {
                              if (
                                await execute(
                                  { type: "artifact.delete", artifactId: artifact.id },
                                  { success: "Artifact deleted." },
                                )
                              ) {
                                setConfirmDeleteId(null);
                                if (selectedArtifact?.id === artifact.id) setSelectedArtifact(null);
                              }
                            }}
                          >
                            Confirm delete
                          </button>
                        ) : (
                          <button
                            type="button"
                            className="icon-button"
                            aria-label={`Delete ${artifact.name}`}
                            data-menu-action="Delete artifact"
                            data-menu-danger=""
                            title="Delete artifact"
                            disabled={pendingTarget({ artifactId: artifact.id })}
                            onClick={() => setConfirmDeleteId(artifact.id)}
                          >
                            <Trash2 size={15} />
                          </button>
                        ))}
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
