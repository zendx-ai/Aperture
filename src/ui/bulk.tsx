import { useEffect, useState } from "react";
import { CheckSquare, Layers, Play, RefreshCw, Square, Trash2, X } from "lucide-react";
import type { BulkActionKind, BulkOperation, WorkspaceState } from "../shared/types";
import type { UploadResult } from "../shared/connection.types";
import { query, useClient } from "./client";
import { errorMessage } from "./common";
import { profileName } from "./library.common";
import { requestJson } from "./request";

const actionLabels: Record<BulkActionKind, string> = {
  addTags: "Add tags",
  removeTags: "Remove tags",
  setGroup: "Set group",
  assignProxies: "Assign proxies",
  start: "Start sessions",
  stop: "Stop sessions",
  cookieExport: "Export cookies",
  cookieImport: "Import cookies",
  trash: "Move to Trash",
};

export function BulkToolbar({
  state,
  selectedIds,
  hiddenIds,
  onKeepVisible,
  onClearSelection,
  onSelectProfileIds,
}: {
  state: WorkspaceState;
  selectedIds: string[];
  hiddenIds: string[];
  onKeepVisible: () => void;
  onClearSelection: () => void;
  onSelectProfileIds: (ids: string[]) => void;
}) {
  const { execute, refresh, notify, profileLabels } = useClient();
  const [action, setAction] = useState<BulkActionKind>("addTags");
  const [tagsText, setTagsText] = useState("");
  const [groupId, setGroupId] = useState<string>("");
  const [proxyMode, setProxyMode] = useState<"assign" | "clear">("assign");
  const [selectedProxyIds, setSelectedProxyIds] = useState<string[]>([]);
  const [cookieFormat, setCookieFormat] = useState<"json" | "netscape">("json");
  const [cookieMode, setCookieMode] = useState<"merge" | "replace">("merge");
  const [cookieFile, setCookieFile] = useState<File | null>(null);
  const [trashTargets, setTrashTargets] = useState<string[] | null>(null);
  const confirmTrash =
    trashTargets?.length === selectedIds.length &&
    trashTargets.every((id, index) => selectedIds[index] === id);
  useEffect(() => {
    if (trashTargets && !confirmTrash) setTrashTargets(null);
  }, [trashTargets, confirmTrash]);
  const [submitting, setSubmitting] = useState(false);
  const [activeOp, setActiveOp] = useState<BulkOperation | null>(null);

  const pollId = activeOp && activeOp.counts.pending > 0 ? activeOp.id : null;
  useEffect(() => {
    if (!pollId) return;
    let active = true;
    let timerId: number | undefined;
    const poll = async () => {
      try {
        const res = await query({ type: "bulk.get", operationId: pollId });
        if (!active) return;
        const next = res.data.bulk;
        if (next) {
          setActiveOp(next);
          if (next.counts.pending === 0) {
            void refresh();
            return;
          }
        }
      } catch {
        // Retry sequentially on transient error while active.
      }
      if (active) {
        timerId = window.setTimeout(() => void poll(), 350);
      }
    };
    timerId = window.setTimeout(() => void poll(), 350);
    return () => {
      active = false;
      if (timerId !== undefined) window.clearTimeout(timerId);
    };
  }, [pollId, refresh]);

  const syncedOp = activeOp
    ? state.bulkOperations.find((item) => item.id === activeOp.id)
    : undefined;
  const displayedOp =
    activeOp && syncedOp
      ? syncedOp.updatedAt > activeOp.updatedAt || syncedOp.counts.pending < activeOp.counts.pending
        ? syncedOp
        : activeOp
      : activeOp;

  async function runBulk(overrideAction?: BulkActionKind, overrideIds?: string[]) {
    const targetAction = overrideAction ?? action;
    const targetIds = overrideIds ?? selectedIds;
    if (!targetIds.length || submitting) return;

    setSubmitting(true);
    setTrashTargets(null);
    try {
      let params: Record<string, unknown> = {};
      if (targetAction === "addTags" || targetAction === "removeTags") {
        const tags = tagsText
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean);
        params = { tags };
      } else if (targetAction === "setGroup") {
        params = { groupId: groupId || null };
      } else if (targetAction === "assignProxies") {
        params = { proxyIds: proxyMode === "clear" ? [] : selectedProxyIds };
      } else if (targetAction === "cookieExport") {
        params = { format: cookieFormat };
      } else if (targetAction === "cookieImport") {
        if (!cookieFile) return;
        const form = new FormData();
        form.set("file", cookieFile);
        const uploaded = await requestJson<UploadResult>(
          "/api/uploads",
          { method: "POST", body: form },
          { fallback: "The cookie file could not be uploaded." },
        );
        params = { format: cookieFormat, mode: cookieMode, fileId: uploaded.fileId };
      }

      const result = await execute(
        {
          type: "profile.bulk",
          input: { action: targetAction, profileIds: targetIds, params },
        },
        {
          success: `${actionLabels[targetAction]} started for ${targetIds.length} ${targetIds.length === 1 ? "profile" : "profiles"}.`,
        },
      );
      if (result?.data.bulk) {
        setActiveOp(result.data.bulk);
      }
    } catch (err) {
      notify(errorMessage(err, "Bulk action failed."), "error");
    } finally {
      setSubmitting(false);
    }
  }

  function toggleProxy(id: string) {
    setSelectedProxyIds((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  }

  const failedIds =
    displayedOp?.items.filter((item) => item.status === "failed").map((item) => item.key) ?? [];

  return (
    <section className="bulk-panel" aria-label="Bulk profile actions">
      <div className="bulk-panel-header">
        <span className="bulk-count">
          <CheckSquare size={13} />
          <strong>{selectedIds.length}</strong> selected
        </span>
        <button
          type="button"
          className="text-button"
          onClick={onClearSelection}
          aria-label="Clear selection"
        >
          <X size={13} /> Clear
        </button>
      </div>

      {hiddenIds.length > 0 && (
        <div className="filter-warning" role="status">
          <span>
            {hiddenIds.length} hidden by filters.{" "}
            {hiddenIds.length === 1 ? (
              <>
                Actions include{" "}
                <strong>
                  <bdi>
                    {profileLabels.get(hiddenIds[0])?.title ?? profileName(state, hiddenIds[0])}
                  </bdi>
                </strong>
                .
              </>
            ) : (
              <>Actions include all {selectedIds.length} selected profiles.</>
            )}
          </span>{" "}
          <button type="button" className="text-button" onClick={onKeepVisible}>
            Deselect hidden
          </button>
        </div>
      )}
      <div className="bulk-controls">
        <label className="field compact-field">
          Bulk action
          <select
            aria-label="Bulk action"
            value={action}
            onChange={(e) => {
              setAction(e.target.value as BulkActionKind);
              setTrashTargets(null);
            }}
          >
            {Object.entries(actionLabels).map(([key, label]) => (
              <option key={key} value={key}>
                {label}
              </option>
            ))}
          </select>
        </label>

        {(action === "addTags" || action === "removeTags") && (
          <label className="field compact-field">
            Tags (comma-separated)
            <input
              aria-label="Bulk tags"
              placeholder="e.g. us-east, warmup"
              value={tagsText}
              onChange={(e) => setTagsText(e.target.value)}
            />
          </label>
        )}

        {action === "setGroup" && (
          <label className="field compact-field">
            Group
            <select
              aria-label="Bulk group"
              value={groupId}
              onChange={(e) => setGroupId(e.target.value)}
            >
              <option value="">Ungrouped</option>
              {state.groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </select>
          </label>
        )}

        {action === "assignProxies" && (
          <div className="bulk-proxy-picker">
            <div className="segmented-control small" aria-label="Proxy assignment mode">
              <button
                type="button"
                className={proxyMode === "assign" ? "active" : ""}
                onClick={() => setProxyMode("assign")}
              >
                Round-robin / single
              </button>
              <button
                type="button"
                className={proxyMode === "clear" ? "active" : ""}
                onClick={() => setProxyMode("clear")}
              >
                Clear proxy
              </button>
            </div>
            {proxyMode === "assign" && (
              <div className="bulk-proxy-list" role="group" aria-label="Select proxies">
                {state.proxies.length === 0 ? (
                  <p className="muted">No saved proxies available.</p>
                ) : (
                  state.proxies.map((proxy) => (
                    <label key={proxy.id} className="bulk-check-item">
                      <input
                        type="checkbox"
                        checked={selectedProxyIds.includes(proxy.id)}
                        onChange={() => toggleProxy(proxy.id)}
                      />
                      <span>
                        {proxy.name} ({proxy.scheme}://{proxy.host}:{proxy.port})
                      </span>
                    </label>
                  ))
                )}
              </div>
            )}
          </div>
        )}

        {(action === "cookieExport" || action === "cookieImport") && (
          <div className="transfer-form">
            <label className="field compact-field">
              Cookie format
              <select
                aria-label="Bulk cookie format"
                value={cookieFormat}
                onChange={(e) => setCookieFormat(e.target.value as "json" | "netscape")}
              >
                <option value="json">JSON</option>
                <option value="netscape">Netscape</option>
              </select>
            </label>
            {action === "cookieImport" && (
              <>
                <label className="field compact-field">
                  Import mode
                  <select
                    aria-label="Bulk cookie mode"
                    value={cookieMode}
                    onChange={(e) => setCookieMode(e.target.value as "merge" | "replace")}
                  >
                    <option value="merge">Merge</option>
                    <option value="replace">Replace</option>
                  </select>
                </label>
                <label className="field compact-field">
                  Cookie file
                  <input
                    aria-label="Bulk cookie file"
                    type="file"
                    accept=".json,.txt"
                    onChange={(e) => setCookieFile(e.target.files?.[0] ?? null)}
                  />
                </label>
              </>
            )}
          </div>
        )}

        <div className="button-row">
          {action === "trash" ? (
            confirmTrash ? (
              <>
                <button
                  type="button"
                  className="button small secondary"
                  onClick={() => setTrashTargets(null)}
                >
                  Keep active
                </button>
                <button
                  type="button"
                  className="button small danger"
                  disabled={submitting}
                  onClick={() => void runBulk("trash")}
                >
                  <Trash2 size={13} /> Confirm Move to Trash
                </button>
              </>
            ) : (
              <button
                type="button"
                className="button small danger"
                disabled={submitting || !selectedIds.length}
                onClick={() => setTrashTargets(selectedIds)}
              >
                <Trash2 size={13} /> Move selected to Trash
              </button>
            )
          ) : (
            <button
              type="button"
              className="button small primary"
              disabled={
                submitting ||
                !selectedIds.length ||
                (action === "assignProxies" &&
                  proxyMode === "assign" &&
                  selectedProxyIds.length === 0) ||
                (action === "cookieImport" && !cookieFile)
              }
              onClick={() => void runBulk()}
            >
              {action === "start" ? (
                <Play size={13} />
              ) : action === "stop" ? (
                <Square size={13} />
              ) : (
                <Layers size={13} />
              )}
              Apply ({selectedIds.length})
            </button>
          )}
        </div>
      </div>

      {displayedOp && (
        <div className="bulk-status-card" role="status">
          <div className="bulk-status-line">
            <span>
              <strong>{actionLabels[displayedOp.action]}</strong> · {displayedOp.status}
            </span>
            <span className="tabular">
              {displayedOp.counts.succeeded}/{displayedOp.counts.total} ok
              {displayedOp.counts.failed > 0 ? ` · ${displayedOp.counts.failed} failed` : ""}
              {displayedOp.counts.skipped > 0 ? ` · ${displayedOp.counts.skipped} skipped` : ""}
              {displayedOp.counts.pending > 0 ? ` · ${displayedOp.counts.pending} pending` : ""}
            </span>
          </div>
          {failedIds.length > 0 && displayedOp.counts.pending === 0 && (
            <div className="bulk-failures">
              <ul>
                {displayedOp.items
                  .filter((item) => item.status === "failed")
                  .slice(0, 6)
                  .map((item) => (
                    <li key={`${item.index}-${item.key}`}>
                      <strong>{profileName(state, item.key)}</strong>: {item.message || item.code}
                    </li>
                  ))}
              </ul>
              <button
                type="button"
                className="button small secondary"
                disabled={submitting}
                onClick={() => {
                  onSelectProfileIds(failedIds);
                  void runBulk(displayedOp.action, failedIds);
                }}
              >
                <RefreshCw size={12} /> Retry {failedIds.length} failed
              </button>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
