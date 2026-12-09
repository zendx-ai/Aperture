import { PendingLabel } from "./pending-label";
import { sessionTime as time } from "./session-status";
import { useClient } from "./client";
import { Row, bytes } from "./common";
import { Copy, Hand, RotateCw, Settings2, Trash2 } from "lucide-react";
import type { Profile } from "../shared/types";
import { pacingLabel } from "./website-rules";
import { qualificationName } from "./engine-capabilities";
import type { Selection } from "./workspace.types";

export function DetailsPanel({
  selection,
  onEdit,
  onDelete,
  onSelectProfile,
}: {
  selection: Selection;
  onEdit: (profile: Profile) => void;
  onDelete: (profile: Profile) => void;
  onSelectProfile: (id: string) => void;
}) {
  const { profile, session, engine, live, engineVersion, reserved } = selection;
  const { execute, pendingTarget } = useClient();
  const busy = pendingTarget({ sessionId: session?.id, profileId: profile?.id });
  return (
    <>
      <div className="inspector-section">
        <h3>Identity</h3>
        {profile || session ? (
          <>
            <dl className="detail-list">
              <Row label="Engine">{engine?.name ?? session?.engine}</Row>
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
                            ? "Container Xvfb display"
                            : "Default display; host data unavailable"}
                      </small>
                    </Row>
                  )}
                </>
              )}
              <Row label="Status">
                <span className={`badge ${live ? "positive" : "neutral"}`}>
                  {session?.cleanupPending ? "Cleanup pending" : (session?.status ?? "Not started")}
                </span>
              </Row>
              {session?.failureReason && <Row label="Failure">{session.failureReason}</Row>}
              {profile && (
                <>
                  <Row label="Storage">
                    {profile.disposable ? "Quick session" : "Saved profile"}
                  </Row>
                  <Row label="Locale">{profile.locale}</Row>
                  <Row label="Timezone">{profile.timezone}</Row>
                  <Row label="Proxy">
                    {profile.proxy ? (
                      <>
                        <span>{profile.proxy.server}</span>
                        {profile.proxy.hasPassword && (
                          <small>Authenticated · password hidden</small>
                        )}
                      </>
                    ) : (
                      "Direct connection"
                    )}
                  </Row>
                  <Row label="Input default">{pacingLabel(profile.interaction)}</Row>
                  {profile.engine !== "chromium" && (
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
        <div className="inspector-section">
          <h3>Session resources</h3>
          <dl className="detail-list">
            <Row label="Memory">
              {session.metrics.memoryMb === null
                ? "Unavailable"
                : `${session.metrics.memoryMb.toFixed(0)} MB`}
              <small>{session.metrics.memorySource}</small>
            </Row>
            <Row label="Response traffic">{bytes(session.metrics.responseBytes)}</Row>
            <Row label="Requests">{session.metrics.requests.toLocaleString()}</Row>
            <Row label="Failed requests">{session.metrics.failedRequests.toLocaleString()}</Row>
            <Row label="Actions">{session.metrics.actions.toLocaleString()}</Row>
            <Row label="Started">{time(session.startedAt)}</Row>
          </dl>
        </div>
      )}
      {profile && (
        <div className="inspector-section">
          <h3>Profile actions</h3>
          <div className="stacked-actions">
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
            >
              <Trash2 size={14} />
              Delete profile
            </button>
          </div>
          {reserved && (
            <p className="field-help">
              Stop the session to edit, duplicate or checkpoint this identity.
            </p>
          )}
        </div>
      )}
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
