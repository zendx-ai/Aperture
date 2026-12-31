import { useEffect, useRef, useState } from "react";
import type { CommandResult, Session } from "../shared/types";
import type { PublicCacheStats, SessionHealth } from "../shared/runtime-read.types";
import { Row, bytes, errorMessage } from "./common";
import { query } from "./client";
import { sessionTime } from "./session-status";
import "./runtime-read.css";

type ReadCommand = { type: "cache.stats" } | { type: "session.health"; sessionId: string };

function useManualRead<T>() {
  const [value, setValue] = useState<T | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);

  async function refresh(command: ReadCommand, select: (result: CommandResult) => T | undefined) {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setLoading(true);
    setError("");
    setValue(null);
    try {
      const result = await query({ ...command, omitState: true }, controller.signal);
      if (controller.signal.aborted || active.current !== controller) return;
      const snapshot = select(result);
      if (!snapshot) throw new Error("The requested snapshot was unavailable.");
      setValue(snapshot);
    } catch (cause) {
      if (!controller.signal.aborted && active.current === controller)
        setError(errorMessage(cause, "Could not read the current snapshot."));
    } finally {
      if (!controller.signal.aborted && active.current === controller) setLoading(false);
    }
  }
  return { value, loading, error, refresh };
}

// Use the existing state snapshot so opening Settings adds no browser polls.
export function RunningResources({ sessions }: { sessions: Session[] }) {
  const active = sessions.filter(
    (session) => session.status === "running" && !session.cleanupPending,
  );
  if (!active.length) return null;
  let footprint = 0,
    measured = 0,
    rss = 0,
    sampled = 0,
    traffic = 0,
    requests = 0;
  for (const { metrics, engine } of active) {
    if (metrics.physicalFootprintMb != null) {
      footprint += metrics.physicalFootprintMb;
      measured++;
    }
    if (metrics.memoryMb != null && engine !== "fingerprint") {
      rss += metrics.memoryMb;
      sampled++;
    }
    traffic += metrics.responseBytes;
    requests += metrics.requests;
  }
  return (
    <details className="resource-snapshot">
      <summary>Running browsers · {active.length}</summary>
      <dl className="detail-list">
        {measured > 0 && (
          <Row label="Physical footprint">
            {footprint.toFixed(1)} MiB
            <small>
              macOS measured {measured} of {active.length} active{" "}
              {active.length === 1 ? "browser" : "browsers"}.
            </small>
          </Row>
        )}
        {sampled > 0 && (
          <Row label="Native browser RSS">
            {rss.toFixed(1)} MiB
            <small>
              {sampled} of {active.length} sampled. Shared pages can count more than once.
            </small>
          </Row>
        )}
        {measured === 0 && sampled === 0 && <Row label="Native browser memory">Unavailable</Row>}
        <Row label="Response traffic">
          {bytes(traffic)} · {requests.toLocaleString()} {requests === 1 ? "request" : "requests"}
        </Row>
      </dl>
      <p className="field-help">
        See Browser → Details for individual samples and container memory.
      </p>
    </details>
  );
}

export function PublicCacheDetails() {
  const { value, loading, error, refresh } = useManualRead<PublicCacheStats>();
  return (
    <section className="settings-section" aria-label="Public read cache">
      <div className="settings-description">
        <h3>Public read cache</h3>
        <p>
          Public caching is opt-in via <code>session.fetch</code>. Entries and statistics live only
          while the service runs.
        </p>
      </div>
      <div className="settings-controls">
        <details className="resource-snapshot">
          <summary>Public read cache details</summary>
          <p className="field-help">Refresh to read the latest workspace totals.</p>
          <button
            type="button"
            className="button secondary"
            disabled={loading}
            onClick={() =>
              void refresh({ type: "cache.stats" }, (result) => result.data.cacheStats)
            }
          >
            {loading ? "Refreshing cache statistics…" : "Refresh cache statistics"}
          </button>
          <div aria-live="polite" aria-busy={loading}>
            {error && <p className="inline-error">{error}</p>}
            {value && (
              <dl className="detail-list">
                <Row label="Fresh hit rate">
                  {(value.hitRate * 100).toFixed(1)}% · {value.hits.toLocaleString()} of{" "}
                  {value.requests.toLocaleString()} {value.requests === 1 ? "request" : "requests"}
                </Row>
                <Row label="Entries">{value.entries.toLocaleString()} / 128-entry cap</Row>
                <Row label="Stored bytes">{bytes(value.storedBytes)} / 8 MiB limit</Row>
                <Row label="Estimated savings">
                  {bytes(value.savedBytes)}
                  <small>Encoded body bytes avoided when the previous size was known.</small>
                </Row>
                <Row label="Unknown savings">
                  {value.unknownSavings.toLocaleString()}{" "}
                  {value.unknownSavings === 1 ? "response" : "responses"}
                </Row>
                <Row label="Misses">{value.misses.toLocaleString()}</Row>
                <Row label="Bypassed">{value.bypassed.toLocaleString()}</Row>
                <Row label="Revalidated">{value.revalidated.toLocaleString()}</Row>
                <Row label="Stale">{value.stale.toLocaleString()}</Row>
                <Row label="Coalesced">{value.coalesced.toLocaleString()}</Row>
                <Row label="In flight">{value.inFlight.toLocaleString()}</Row>
                <Row label="Errors">{value.errors.toLocaleString()}</Row>
                <Row label="Evictions">{value.evictions.toLocaleString()}</Row>
              </dl>
            )}
          </div>
        </details>
      </div>
    </section>
  );
}

export function SessionHealthDetails({ sessionId }: { sessionId: string }) {
  const { value, loading, error, refresh } = useManualRead<SessionHealth>();
  return (
    <div className="inspector-section session-health-report">
      <h3>Session health</h3>
      <p className="field-help">
        Check whether the browser is responding. This leaves the session open.
      </p>
      <button
        type="button"
        className="button secondary"
        disabled={loading}
        onClick={() =>
          void refresh({ type: "session.health", sessionId }, (result) =>
            result.data.health?.sessionId === sessionId ? result.data.health : undefined,
          )
        }
      >
        {loading ? "Checking session health…" : "Check session health"}
      </button>
      <div aria-live="polite" aria-busy={loading}>
        {error && <p className="inline-error">{error}</p>}
        {value && (
          <dl className="detail-list">
            <Row label="Status">{value.status}</Row>
            <Row label="Healthy">{value.healthy ? "Yes" : "No"}</Row>
            <Row label="Runtime reachable">{value.runtimeReachable ? "Yes" : "No"}</Row>
            <Row label="Recommendation">{value.recommendation.replaceAll("_", " ")}</Row>
            {value.reason && <Row label="Reason">{value.reason}</Row>}
            <Row label="Checked at">
              <time dateTime={value.checkedAt} title={value.checkedAt}>
                {sessionTime(value.checkedAt)}
              </time>
            </Row>
          </dl>
        )}
      </div>
    </div>
  );
}
