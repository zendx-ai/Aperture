import { SessionHealthDetails } from "./runtime-read";
import { PendingLabel } from "./pending-label";
import { ExitObservation, useProxyInventory } from "./proxy-inventory";
import { sessionTime as time } from "./session-status";
import { useClient } from "./client";
import { Row, bytes } from "./common";
import { Copy, Hand, RotateCw, Settings2, Trash2 } from "lucide-react";
import type { Profile, Proxy } from "../shared/types";
import { pacingLabel } from "./website-rules";
import { qualificationName } from "./engine-capabilities";
import { WhatSitesSeePanel } from "./identity";
import { ProfileTransferSection } from "./transfer";
import type { Selection } from "./workspace.types";
import { describeLoading } from "./page-loading";
import { PageOverrideButton } from "./page-overrides";
import { PageFilesButton } from "./page-files";
import { ProfileAccounts } from "./profile-accounts";

export function DetailsPanel({
  selection,
  revealAccounts,
  proxies = [],
  onEdit,
  onDelete,
  onSelectProfile,
}: {
  selection: Selection;
  revealAccounts?: boolean;
  proxies?: Proxy[];
  onEdit: (profile: Profile) => void;
  onDelete: (profile: Profile) => void;
  onSelectProfile: (id: string) => void;
}) {
  const { profile, session, engine, live, engineVersion, reserved } = selection;
  const { execute, pendingTarget, state, profileLabels } = useClient();
  const profileLabel = profile ? (profileLabels.get(profile.id)?.title ?? profile.name) : undefined;
  const inventory = useProxyInventory(
    proxies,
    state?.proxyCount ?? proxies.length,
    profile?.proxyId ?? undefined,
  );
  const linkedProxy = profile?.proxyId
    ? inventory.proxies.find((item) => item.id === profile.proxyId)
    : undefined;
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
  return (
    <>
      {profile && !profile.disposable && !profile.trashedAt && !profile.purging && (
        <div className="inspector-section accounts-section">
          <ProfileAccounts key={profile.id} profile={profile} reveal={revealAccounts} />
        </div>
      )}
      {live && session && selection.page && session.control !== "external" && (
        <div className="inspector-section">
          <PageFilesButton
            key={session.id + "/" + session.generation}
            sessionId={session.id}
            pageId={selection.page.id}
            revision={selection.page.revision}
            disposable={!profile || !!profile.disposable}
          />
        </div>
      )}
      {profile?.pageLoading && (
        <div className="inspector-section">
          <h3>Page loading</h3>
          <dl className="detail-list">
            <Row label="Policy">{describeLoading(profile.pageLoading)}</Row>
            <Row label="Images">
              {
                { load: "Load", placeholder: "Placeholders", block: "Blocked" }[
                  profile.pageLoading.images ?? "load"
                ]
              }
            </Row>
            <Row label="Video and audio">{profile.pageLoading.blockMedia ? "Blocked" : "Load"}</Row>
            {!!profile.pageLoading.hide?.length && (
              <Row label="Hidden selectors">{profile.pageLoading.hide.length}</Row>
            )}
          </dl>
          {profile.pageLoading.overrideOrigin &&
            (session && live ? (
              <PageOverrideButton
                key={session.id + "/" + session.generation}
                sessionId={session.id}
                human={selection.human}
                activeCount={session.metrics.activeOverrides ?? 0}
                origin={profile.pageLoading.overrideOrigin}
              />
            ) : (
              <p className="field-help">
                Start this profile to preview overrides on {profile.pageLoading.overrideOrigin}.
              </p>
            ))}
        </div>
      )}
      <div className="inspector-section">
        <h3>Identity</h3>
        {profile || session ? (
          <>
            <dl className="detail-list">
              <Row label="Engine">{engine?.name ?? session?.engine}</Row>
              <Row label="Status">
                <span className={`badge ${live ? "positive" : "neutral"}`}>
                  {session?.cleanupPending ? "Cleanup pending" : (session?.status ?? "Not started")}
                </span>
              </Row>
              {session?.failureReason && <Row label="Failure">{session.failureReason}</Row>}
              {session?.engineFamily && <Row label="Engine family">{session.engineFamily}</Row>}
              {session?.qualification && (
                <Row label="Qualification">{qualificationName(session.qualification)}</Row>
              )}
              {session?.keychainMode && <Row label="Keychain">{session.keychainMode}</Row>}
              {session?.display && <Row label="Display">{session.display}</Row>}
              {session && (
                <Row label="Runtime discovery">
                  {session.runtimeEnabled ? "Enabled" : "Disabled"}
                  {session.runtimeEnabled && (
                    <small>
                      {session.runtimeEnabledReason === "console_capture"
                        ? "Console capture"
                        : "Page-world evaluation"}
                      . Websites may detect this until the session stops.
                    </small>
                  )}
                </Row>
              )}
              {session && (
                <Row label="Proxy at launch">
                  {session.proxyEnforced
                    ? "Assigned proxy enforced at launch"
                    : "Launch enforcement not recorded"}
                  <small>
                    {session.proxyPolicy === "required" ? "Proxy required. " : ""}
                    This records the launch check. The provider can change the route later.
                  </small>
                </Row>
              )}
              {session?.identity && (
                <Row label="Context identity">
                  {session.identity.coverage}
                  {session.identity.gaps.map((gap, index) => (
                    <small key={`${gap.at}-${index}`}>
                      {gap.context}: {gap.field}, {gap.reason.replaceAll("_", " ")}
                    </small>
                  ))}
                </Row>
              )}
              {session?.geometry && (
                <>
                  <Row label="Requested viewport">
                    {session.geometry.requested.width} × {session.geometry.requested.height} CSS px
                  </Row>
                  <Row label="Observed viewport">
                    {session.geometry.observed.innerWidth} × {session.geometry.observed.innerHeight}{" "}
                    CSS px
                    <small>
                      {session.geometry.verified
                        ? "Verified within 2 CSS px"
                        : `Unverified: ${session.geometry.reason?.replaceAll("_", " ") ?? "measurement unavailable"}`}
                    </small>
                  </Row>
                  <Row label="Observed screen">
                    {session.geometry.observed.screenWidth} ×{" "}
                    {session.geometry.observed.screenHeight}, DPR{" "}
                    {session.geometry.observed.devicePixelRatio}
                  </Row>
                  {session.geometry.virtualDisplay && (
                    <Row label="Virtual display">
                      {session.geometry.virtualDisplay.physical.width} ×{" "}
                      {session.geometry.virtualDisplay.physical.height} physical px, scale{" "}
                      {session.geometry.virtualDisplay.scaleFactor}
                      <small>
                        {session.geometry.virtualDisplay.source === "host"
                          ? "From the host main display"
                          : session.geometry.virtualDisplay.source === "xvfb"
                            ? "Virtual display (Xvfb)"
                            : "Default display; host data unavailable"}
                      </small>
                    </Row>
                  )}
                </>
              )}
              {profile && (
                <>
                  <Row label="Storage">
                    {profile.disposable ? "Quick session" : "Saved profile"}
                    {profile.disposable && (
                      <small>Choose Save as profile before adding website accounts.</small>
                    )}
                  </Row>
                  <Row label="Locale">
                    {profile.locale}
                    {profile.identitySources?.locale &&
                      profile.identitySources.locale !== "unknown" && (
                        <small>Source: {profile.identitySources.locale}</small>
                      )}
                  </Row>
                  <Row label="Timezone">
                    {profile.timezone}
                    {profile.identitySources?.timezone &&
                      profile.identitySources.timezone !== "unknown" && (
                        <small>Source: {profile.identitySources.timezone}</small>
                      )}
                  </Row>
                  <Row label="Proxy">
                    {linkedProxy ? (
                      <>
                        <strong>{linkedProxy.name}</strong>
                        <small>
                          {linkedProxy.scheme}://
                          {linkedProxy.host.includes(":")
                            ? `[${linkedProxy.host}]`
                            : linkedProxy.host}
                          :{linkedProxy.port} · Rev {linkedProxy.revision}
                        </small>
                        {linkedProxy.hasPassword && <small>Authenticated · password hidden</small>}
                        {profile.strictProxy && (
                          <small>
                            Strict country lock:{" "}
                            {linkedProxy.acceptedProxyCountry?.revision === linkedProxy.revision
                              ? linkedProxy.acceptedProxyCountry.country
                              : "unaccepted on current revision"}
                          </small>
                        )}
                      </>
                    ) : profile.proxyId ? (
                      inventory.loading ? (
                        "Loading connection…"
                      ) : (
                        <>
                          Connection unavailable.{" "}
                          {inventory.error && (
                            <button type="button" className="text-button" onClick={inventory.retry}>
                              Retry loading
                            </button>
                          )}
                        </>
                      )
                    ) : (
                      "Direct connection"
                    )}
                  </Row>
                  {profile.expectedProxyIp && (
                    <Row label="Required exit IP">
                      {profile.expectedProxyIp}
                      {linkedProxy && (
                        <ExitObservation proxy={linkedProxy} expected={profile.expectedProxyIp} />
                      )}
                    </Row>
                  )}
                  {session?.route && (
                    <Row label="Observed route">
                      {session.route.exitIp || "Unknown IP"}
                      {session.route.country ? ` · ${session.route.country}` : ""}
                      <small>
                        {session.route.stale ? "Stale after IP rotation · " : "Verified "}
                        {time(session.route.checkedAt)}
                      </small>
                    </Row>
                  )}
                  <Row label="Geolocation">
                    {profile.geolocation?.mode === "manual"
                      ? `Manual (${profile.geolocation.latitude}, ${profile.geolocation.longitude})`
                      : linkedProxy || profile.geolocation?.mode === "deny"
                        ? "Denied"
                        : "Browser default"}
                  </Row>
                  <Row label="Input default">
                    {pacingLabel(profile.interaction)}
                    {profile.behaviorMode === "human" ? " · Human persona" : ""}
                  </Row>
                  <Row label="Hardware profile">
                    {profile.engine === "fingerprint"
                      ? "Linux worker container preset"
                      : profile.hardwareMode === "same-class"
                        ? "Same-class coherence"
                        : "Native host"}
                  </Row>
                  {(profile.engine !== "chromium" ||
                    profile.hardwareMode === "same-class" ||
                    profile.behaviorMode === "human") && (
                    <Row label="Seed" className="mono">
                      {profile.seed}
                    </Row>
                  )}
                </>
              )}
              {(engineVersion || session?.status === "starting") && (
                <Row label="Browser" className="mono">
                  {engineVersion || "Starting…"}
                </Row>
              )}
            </dl>
            {profile?.notes && <p className="profile-notes">{profile.notes}</p>}
            {profile?.tags.length ? (
              <div className="tag-list">
                {profile.tags.map((tag) => (
                  <span className="badge neutral" key={tag}>
                    {tag}
                  </span>
                ))}
              </div>
            ) : null}
          </>
        ) : (
          <p className="muted">
            Select a profile to see the identity and configuration used for browser work.
          </p>
        )}
      </div>
      {session && (
        <SessionHealthDetails key={session.id + "/" + session.generation} sessionId={session.id} />
      )}
      {session && (
        <div className="inspector-section">
          <h3>{reserved ? "Session resources" : "Last session resources"}</h3>
          <dl className="detail-list">
            <Row label="Memory">
              {session.metrics.memoryMb === null
                ? "Unavailable"
                : `${session.metrics.memoryMb.toFixed(0)} MiB`}
              <small>{session.metrics.memorySource}</small>
            </Row>
            {session.metrics.physicalFootprintMb != null && (
              <Row label="Physical footprint">
                {session.metrics.physicalFootprintMb.toFixed(1)} MiB
                <small>macOS memory attributed to this browser and its helper processes.</small>
              </Row>
            )}
            <Row label="Response traffic">{bytes(session.metrics.responseBytes)}</Row>
            <Row label="Requests">
              {session.metrics.requests.toLocaleString()}
              <small>Entire session, across pages and tabs.</small>
            </Row>
            {!!session.metrics.blockedRequests && (
              <Row label="Blocked by rules">{session.metrics.blockedRequests.toLocaleString()}</Row>
            )}
            {!!session.metrics.placeholderImages && (
              <Row label="Image placeholders">
                {session.metrics.placeholderImages.toLocaleString()}
              </Row>
            )}
            {!!session.metrics.directStaticRequests && (
              <Row label="Direct static assets">
                {session.metrics.directStaticRequests.toLocaleString()}
                <small>Bypassed proxy (host IP visible to asset hosts).</small>
              </Row>
            )}
            {!!session.metrics.directStaticBytes && (
              <Row label="Direct static bytes">{bytes(session.metrics.directStaticBytes)}</Row>
            )}
            {!!session.metrics.directStaticErrors && (
              <Row label="Direct static errors">
                <span className="inline-error">
                  {session.metrics.directStaticErrors.toLocaleString()}
                </span>
              </Row>
            )}
            {!!session.metrics.loadingErrors && (
              <Row label="Loading rule errors">
                <span className="inline-error">
                  {session.metrics.loadingErrors.toLocaleString()}
                </span>
              </Row>
            )}
            <Row label="Failed requests">
              {session.metrics.failedRequests.toLocaleString()}
              {!!session.metrics.blockedRequests && (
                <small>Includes requests blocked by the profile.</small>
              )}
            </Row>
            <Row label="Actions">{session.metrics.actions.toLocaleString()}</Row>
            <Row label="Started">{time(session.startedAt)}</Row>
          </dl>
        </div>
      )}
      {profile && (
        <div className="inspector-section">
          <h3>Profile actions</h3>
          <p className="profile-actions-title">
            For <strong>{profileLabel}</strong>
          </p>
          <div
            className="stacked-actions"
            role="group"
            aria-label={`Profile actions for ${profileLabel}`}
          >
            <button
              className="button secondary"
              disabled={busy || reserved}
              onClick={() => onEdit(profile)}
            >
              <Settings2 size={14} />
              Edit profile
            </button>
            <button
              className="button secondary"
              disabled={busy || reserved}
              onClick={async () => {
                const result = await execute(
                  { type: "profile.duplicate", profileId: profile.id },
                  { success: "Profile duplicated." },
                );
                if (result?.data.profile) onSelectProfile(result.data.profile.id);
              }}
            >
              <Copy size={14} />
              <PendingLabel type="profile.duplicate" target={{ profileId: profile.id }}>
                Duplicate profile
              </PendingLabel>
            </button>
            <button
              className="button secondary"
              disabled={busy || reserved || profile.disposable}
              title={
                reserved
                  ? "Stop this session before saving a checkpoint"
                  : "Save supported profile state"
              }
              onClick={() =>
                void execute(
                  { type: "checkpoint.create", profileId: profile.id },
                  { success: "Checkpoint saved. Review its coverage in Checkpoints." },
                )
              }
            >
              <RotateCw size={14} />
              <PendingLabel type="checkpoint.create" target={{ profileId: profile.id }}>
                Save checkpoint
              </PendingLabel>
            </button>
            <button
              className="button quiet destructive-text"
              disabled={busy || reserved}
              onClick={() => onDelete(profile)}
              aria-description={profileLabel}
            >
              <Trash2 size={14} />
              Move to Trash
              <span className="profile-action-target" aria-hidden="true" title={profileLabel}>
                · {profileLabel}
              </span>
            </button>
          </div>
          {reserved && (
            <p className="field-help">
              Stop the session to edit, duplicate, save a checkpoint or move this profile to Trash.
            </p>
          )}
        </div>
      )}
      {profile && <WhatSitesSeePanel profile={profile} live={live} session={session} />}
      {profile && <ProfileTransferSection profile={profile} reserved={reserved} busy={busy} />}
      {live && session && (
        <div className="inspector-section">
          <h3>Manual handoff</h3>
          <p className="muted">
            Mark the session for attention when login or a site challenge needs a person.
          </p>
          <button
            className="button secondary"
            disabled={busy}
            onClick={() =>
              void execute({
                type: "session.attention",
                sessionId: session.id,
                reason: "Manual intervention requested from the workspace.",
              })
            }
          >
            <Hand size={14} />
            Request attention
          </button>
        </div>
      )}
    </>
  );
}
