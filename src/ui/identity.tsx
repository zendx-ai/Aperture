import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Shield } from "lucide-react";
import type {
  IdentityReport,
  ObservedValue,
  Profile,
  Session,
  StealthCheckStatus,
} from "../shared/types";
import { query } from "./client";
import { errorMessage, Row } from "./common";
import { date } from "./library.common";

const stealthStatusClass: Record<StealthCheckStatus, string> = {
  pass: "positive",
  warn: "warning",
  fail: "negative",
  info: "neutral",
};

function TraitMeta<T>({ item }: { item?: ObservedValue<T> }) {
  if (!item) return null;
  return (
    <small className="trait-meta">
      {item.source}
      {item.coverage ? ` · ${item.coverage}` : ""}
      {item.observedAt ? ` · ${date(item.observedAt)}` : ""}
      {item.context ? ` · ${item.context}` : ""}
    </small>
  );
}

export function WhatSitesSeePanel({
  profile,
  live,
  session,
}: {
  profile: Profile;
  live: boolean;
  session?: Session;
}) {
  const [report, setReport] = useState<IdentityReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const loadIdentity = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      try {
        const res = await query(
          { type: "profile.identity", profileId: profile.id, omitState: true },
          signal,
        );
        if (!signal?.aborted && res.data.identity) {
          setReport(res.data.identity);
        }
      } catch (err) {
        if (!signal?.aborted) {
          setError(errorMessage(err, "Identity report could not be loaded."));
        }
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [profile.id],
  );

  useEffect(() => {
    setReport(null);
    const controller = new AbortController();
    void loadIdentity(controller.signal);
    return () => controller.abort();
  }, [loadIdentity, live, session?.id]);

  return (
    <section className="inspector-section" aria-label="What sites see">
      <div className="section-heading">
        <h3>What sites see</h3>
        <button
          type="button"
          className="button quiet small"
          disabled={loading}
          onClick={() => void loadIdentity()}
          aria-label="Refresh identity signals"
        >
          <RefreshCw size={12} className={loading ? "spin" : ""} />
          {live ? "Refresh" : "Reload"}
        </button>
      </div>

      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}

      {report && (
        <div className="what-sites-see">
          <details open>
            <summary>Browser &amp; engine</summary>
            <dl className="detail-list">
              <Row label="Engine">{report.actualEngine || profile.engine}</Row>
              <Row label="Identity owner">
                {profile.engine === "persona-chromium"
                  ? "engine-native (Aperture sets only the language)"
                  : profile.engine === "android-device"
                    ? "hybrid (real Android hardware + optional locale/tz)"
                    : "controller-mediated"}
              </Row>
              {profile.persona && (
                <Row label="Persona policy">
                  <span>
                    {profile.persona.class} · {profile.persona.noise} noise · {profile.persona.gpu}{" "}
                    GPU
                  </span>
                </Row>
              )}
              <Row label="User-Agent" className="mono">
                <span>{report.userAgent.value}</span>
                <TraitMeta item={report.userAgent} />
              </Row>
              {report.clientHints && (
                <Row label="Client hints">
                  <span>{report.clientHints.value.brands.join(", ")}</span>
                  {report.clientHints.value.fullVersionList &&
                    report.clientHints.value.fullVersionList.length > 0 && (
                      <small className="mono">
                        Full: {report.clientHints.value.fullVersionList.join(", ")}
                      </small>
                    )}
                  <TraitMeta item={report.clientHints} />
                </Row>
              )}
            </dl>
          </details>

          <details open>
            <summary>Locale &amp; time</summary>
            <dl className="detail-list">
              <Row label="Language">
                <span>{report.language.value}</span>
                <TraitMeta item={report.language} />
              </Row>
              {report.languages && (
                <Row label="Navigator languages">
                  <span>{report.languages.value.join(", ")}</span>
                  <TraitMeta item={report.languages} />
                </Row>
              )}
              {report.acceptLanguage && (
                <Row label="Accept-Language">
                  <span>{report.acceptLanguage.value}</span>
                  <TraitMeta item={report.acceptLanguage} />
                </Row>
              )}
              <Row label="Timezone">
                <span>{report.timezone.value}</span>
                <TraitMeta item={report.timezone} />
              </Row>
            </dl>
          </details>

          <details open>
            <summary>Display</summary>
            <dl className="detail-list">
              {report.screen && (
                <Row label="Screen & DPR">
                  <span>{report.screen.value}</span>
                  <TraitMeta item={report.screen} />
                </Row>
              )}
              {report.geometry && (
                <Row label="Geometry">
                  <span>
                    Requested {report.geometry.requested.width}×{report.geometry.requested.height}
                    {" · "}Observed {report.geometry.observed.innerWidth}×
                    {report.geometry.observed.innerHeight} @
                    {report.geometry.observed.devicePixelRatio}x
                  </span>
                </Row>
              )}
              {report.coverage && (
                <Row label="Coverage">
                  <span>
                    {report.coverage.coverage}
                    {report.coverage.gaps.length > 0
                      ? ` (${report.coverage.gaps.length} gap${report.coverage.gaps.length === 1 ? "" : "s"})`
                      : ""}
                  </span>
                </Row>
              )}
            </dl>
          </details>

          <details>
            <summary>Network &amp; proxy</summary>
            <dl className="detail-list">
              <Row label="Proxy">
                {report.proxy ? (
                  <>
                    <span>{report.proxy.value}</span>
                    <TraitMeta item={report.proxy} />
                  </>
                ) : (
                  "Direct connection"
                )}
              </Row>
              {report.route && (
                <Row label="Route exit">
                  <span>
                    {report.route.exitIp} ({report.route.country})
                    {report.route.stale ? " · stale" : ""}
                  </span>
                  <small className="trait-meta">Checked {date(report.route.checkedAt)}</small>
                </Row>
              )}
            </dl>
          </details>

          <details>
            <summary>Graphics</summary>
            <dl className="detail-list">
              {report.webglVendor && (
                <Row label="WebGL vendor">
                  <span>{report.webglVendor.value || "Unavailable"}</span>
                  <TraitMeta item={report.webglVendor} />
                </Row>
              )}
              <Row label="WebGL renderer">
                <span>{report.webglRenderer.value || "Unavailable"}</span>
                <TraitMeta item={report.webglRenderer} />
              </Row>
              <Row label="Canvas mode">
                <span>{report.canvasMode.value}</span>
                <TraitMeta item={report.canvasMode} />
              </Row>
              {report.hardwareMode && (
                <Row label="Hardware policy">
                  <span>{report.hardwareMode.value}</span>
                  <TraitMeta item={report.hardwareMode} />
                </Row>
              )}
              {report.hardwareConcurrency && (
                <Row label="CPU threads">
                  <span>{report.hardwareConcurrency.value}</span>
                  <TraitMeta item={report.hardwareConcurrency} />
                </Row>
              )}
              {report.deviceMemory && (
                <Row label="Device memory">
                  <span>{report.deviceMemory.value} GiB</span>
                  <TraitMeta item={report.deviceMemory} />
                </Row>
              )}
              {report.hardwareCoherence && (
                <Row label="Coherence notes">
                  <span>{report.hardwareCoherence.value}</span>
                  <TraitMeta item={report.hardwareCoherence} />
                </Row>
              )}
            </dl>
          </details>

          <details>
            <summary>Automation &amp; privacy signals</summary>
            <dl className="detail-list">
              {report.webdriver !== undefined && (
                <Row label="webdriver">
                  <span>{String(report.webdriver.value)}</span>
                  <TraitMeta item={report.webdriver} />
                </Row>
              )}
              <Row label="Geolocation">
                <span>{report.geolocation.value}</span>
                <TraitMeta item={report.geolocation} />
              </Row>
              <Row label="WebRTC policy">
                <span>{report.webrtc.mode.value}</span>
                <TraitMeta item={report.webrtc.mode} />
              </Row>
              {report.webrtc.leakObserved && (
                <Row label="WebRTC leak">
                  <span>{String(report.webrtc.leakObserved.value)}</span>
                  <TraitMeta item={report.webrtc.leakObserved} />
                </Row>
              )}
            </dl>
          </details>

          {report.stealthAudit && report.stealthAudit.checks.length > 0 && (
            <details>
              <summary>Stealth surface ({report.stealthAudit.summary})</summary>
              <p className="muted extension-disclaimer">
                <Shield size={12} /> Local isolated-world observations. Pass and warning labels
                check consistency; they are not a detection score or a guarantee about a website.
              </p>
              <dl className="detail-list">
                {report.stealthAudit.checks.map((check) => (
                  <Row key={check.id} label={check.label}>
                    <span className={`badge ${stealthStatusClass[check.status]}`}>
                      {check.status}
                    </span>{" "}
                    <span>{check.observed}</span>
                    {check.detail && <small className="trait-meta">{check.detail}</small>}
                  </Row>
                ))}
              </dl>
            </details>
          )}

          <details>
            <summary>Installed extensions ({report.extensions.length})</summary>
            <p className="muted extension-disclaimer">
              <Shield size={12} /> {report.extensionsNote}
            </p>
            {!report.extensions.length ? (
              <p className="muted">No active installed extensions recorded in Preferences.</p>
            ) : (
              <ul className="extension-list">
                {report.extensions.map((ext) => (
                  <li key={ext.id}>
                    <strong>{ext.name}</strong>{" "}
                    <span className="muted">
                      v{ext.version || "?"} ·{" "}
                      {ext.enabled === true
                        ? "Enabled"
                        : ext.enabled === false
                          ? "Disabled"
                          : "Unknown state"}{" "}
                      · {ext.source}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </details>
        </div>
      )}
    </section>
  );
}
