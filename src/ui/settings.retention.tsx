import { useEffect, useState, type FormEvent } from "react";
import type { WorkspaceState } from "../shared/types";
import type { RetentionPreview, RetentionPrune } from "../shared/wave4.types";
import { useClient } from "./client";

function windowSummary(label: string, count: number, oldest?: string, newest?: string) {
  if (count === 0) return `${label}: 0 eligible`;
  const range =
    oldest && newest ? (oldest === newest ? oldest : `${oldest} to ${newest}`) : "eligible";
  return `${label}: ${count} (${range})`;
}

export function RetentionSection({ state }: { state: WorkspaceState }) {
  const { execute, pendingFor } = useClient();
  const saved = state.settings.retention ?? {
    enabled: false,
    operationsDays: 90,
    runsDays: 180,
    artifactsDays: 90,
  };
  const [enabled, setEnabled] = useState(saved.enabled);
  const [operationsDays, setOperationsDays] = useState(saved.operationsDays);
  const [runsDays, setRunsDays] = useState(saved.runsDays);
  const [artifactsDays, setArtifactsDays] = useState(saved.artifactsDays);
  const [preview, setPreview] = useState<RetentionPreview | null>(null);
  const [pruned, setPruned] = useState<RetentionPrune | null>(null);

  useEffect(() => {
    setEnabled(saved.enabled);
    setOperationsDays(saved.operationsDays);
    setRunsDays(saved.runsDays);
    setArtifactsDays(saved.artifactsDays);
  }, [saved.enabled, saved.operationsDays, saved.runsDays, saved.artifactsDays]);

  const busy = pendingFor((command) => command.type.startsWith("retention."));
  const dirty =
    enabled !== saved.enabled ||
    operationsDays !== saved.operationsDays ||
    runsDays !== saved.runsDays ||
    artifactsDays !== saved.artifactsDays;

  async function saveRetention(event: FormEvent) {
    event.preventDefault();
    const res = await execute(
      {
        type: "retention.update",
        input: {
          enabled,
          operationsDays,
          runsDays,
          artifactsDays,
        },
      },
      { success: "Retention settings saved." },
    );
    if (res?.data.retention) {
      setPreview(null);
    }
  }

  async function loadPreview() {
    setPruned(null);
    const res = await execute({ type: "retention.preview" });
    if (res?.data.retentionPreview) {
      setPreview(res.data.retentionPreview);
    }
  }

  async function runPrune() {
    if (!preview) return;
    const res = await execute(
      {
        type: "retention.prune",
        previewId: preview.previewId,
      },
      { success: "Retention prune completed." },
    );
    if (res?.data.retentionPrune) {
      setPruned(res.data.retentionPrune);
      setPreview(null);
    }
  }

  return (
    <section className="settings-section" aria-label="Workspace retention">
      <div className="settings-description">
        <h3>Retention</h3>
        <p>
          Configure automatic daily cleanup of settled operations, terminal Runs, and standalone
          artifacts. Unresolved outcomes, accepted baselines, record bindings, and replay tombstones
          are always preserved.
        </p>
      </div>
      <div className="settings-controls">
        <form onSubmit={(event) => void saveRetention(event)}>
          <label className="field checkbox-field">
            <input
              type="checkbox"
              checked={enabled}
              onChange={(event) => setEnabled(event.target.checked)}
            />
            <span>Enable scheduled daily retention</span>
          </label>
          <div className="form-grid">
            <label className="field">
              Operations (days)
              <input
                type="number"
                min={1}
                max={3650}
                required
                value={operationsDays}
                onChange={(event) => setOperationsDays(Number(event.target.value))}
              />
            </label>
            <label className="field">
              Runs (days)
              <input
                type="number"
                min={1}
                max={3650}
                required
                value={runsDays}
                onChange={(event) => setRunsDays(Number(event.target.value))}
              />
            </label>
            <label className="field">
              Artifacts (days)
              <input
                type="number"
                min={1}
                max={3650}
                required
                value={artifactsDays}
                onChange={(event) => setArtifactsDays(Number(event.target.value))}
              />
            </label>
          </div>
          <div className="settings-save">
            <span>{dirty ? "Retention changes not saved yet." : "Retention settings saved."}</span>
            <div className="button-row">
              <button type="submit" className="button primary" disabled={busy || !dirty}>
                Save retention
              </button>
              <button
                type="button"
                className="button secondary"
                disabled={busy || dirty}
                onClick={() => void loadPreview()}
              >
                Preview prune
              </button>
              <button
                type="button"
                className="button danger"
                disabled={busy || !preview || dirty}
                onClick={() => void runPrune()}
              >
                Prune now
              </button>
            </div>
          </div>
        </form>
        {preview && (
          <div className="retention-summary" role="region" aria-label="Retention preview">
            <p className="muted">
              Cutoff {preview.cutoffAt} · Policy revision {preview.policyRevision}
            </p>
            <ul>
              <li>
                {windowSummary(
                  "Operations",
                  preview.operations.eligibleCount,
                  preview.operations.oldestAt,
                  preview.operations.newestAt,
                )}
              </li>
              <li>
                {windowSummary(
                  "Runs",
                  preview.runs.eligibleCount,
                  preview.runs.oldestAt,
                  preview.runs.newestAt,
                )}
              </li>
              <li>
                {windowSummary(
                  "Artifacts",
                  preview.artifacts.eligibleCount,
                  preview.artifacts.oldestAt,
                  preview.artifacts.newestAt,
                )}
              </li>
            </ul>
            {preview.protected.length > 0 && (
              <p className="muted">
                Protected:{" "}
                {preview.protected
                  .map((item) => `${item.kind} (${item.reason}): ${item.count}`)
                  .join(" · ")}
              </p>
            )}
          </div>
        )}
        {pruned && (
          <div className="retention-summary" role="status">
            <p>
              Deleted {pruned.deleted.operations} operations, {pruned.deleted.runs} Runs,{" "}
              {pruned.deleted.artifacts} artifacts (kept {pruned.tombstonesKept} replay tombstones).
            </p>
            {pruned.skipped && pruned.skipped.length > 0 && (
              <p className="muted">
                Skipped newly protected items:{" "}
                {pruned.skipped
                  .map((item) => `${item.kind}:${item.id} (${item.reason})`)
                  .join(", ")}
              </p>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
