import { sessionTime as time } from "./session-status";
import { useClient } from "./client";
import { Row, bytes } from "./common";
import { Copy, Hand, RotateCw, Settings2, Trash2 } from "lucide-react";
import type { Profile } from "../shared/types";
import { pacingLabel } from "./website-rules";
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
  const { execute, busy } = useClient();
  return (
    <>
      <div className="inspector-section">
        <h3>Identity</h3>
        {profile || session ? (
          <>
            <dl className="detail-list">
              <Row label="Engine">{engine?.name ?? session?.engine}</Row>
              {session?.engineFamily && <Row label="Engine family">{session.engineFamily}</Row>}
              {session?.qualification && <Row label="Qualification">{session.qualification}</Row>}
              {session?.keychainMode && <Row label="Keychain">{session.keychainMode}</Row>}
              <Row label="Status">
                <span className={`badge ${live ? "positive" : "neutral"}`}>
                  {session?.cleanupPending ? "Cleanup pending" : (session?.status ?? "Not started")}
                </span>
              </Row>
              {profile && (
                <>
                  <Row label="Mode" className="capitalize">
                    {profile.mode}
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
              Duplicate profile
            </button>
            <button
              className="button secondary"
              disabled={busy || reserved || profile.mode === "quick"}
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
              Save checkpoint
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
