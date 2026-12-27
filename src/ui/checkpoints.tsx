import { PendingLabel } from "./pending-label";
import { useState, type FormEvent } from "react";
import { Plus, RotateCw, ShieldCheck, Trash2 } from "lucide-react";
import type { WorkspaceState } from "../shared/types";
import { PROFILE_NAME_MAX_LENGTH } from "../shared/limits";
import { useClient } from "./client";
import { bytes, occupied } from "./common";
import { date, ProfileStatusBadge } from "./library.common";

function defaultRestoreName(name: string) {
  const suffix = " restored";
  let prefix = "";
  for (const character of name) {
    if (prefix.length + character.length + suffix.length > PROFILE_NAME_MAX_LENGTH) break;
    prefix += character;
  }
  return prefix.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "") + suffix;
}

export function CheckpointsPage({
  state,
  onSelectProfile,
}: {
  state: WorkspaceState;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, pendingTarget } = useClient();
  const [checkpointProfileId, setCheckpointProfileId] = useState("");
  const [restoreId, setRestoreId] = useState<string | null>(null);
  const [restoreName, setRestoreName] = useState("");
  const [deleteId, setDeleteId] = useState<string | null>(null);
  const checkpointProfileReserved = (id: string) =>
    state.sessions.some((session) => session.profileId === id && occupied(session));
  async function saveCheckpoint(event: FormEvent) {
    event.preventDefault();
    if (checkpointProfileId && !checkpointProfileReserved(checkpointProfileId))
      await execute(
        { type: "checkpoint.create", profileId: checkpointProfileId },
        { success: "Checkpoint saved." },
      );
  }
  return (
    <div className="library-page checkpoint-page">
      <div className="checkpoint-intro">
        <div>
          <h2>Save a checkpoint</h2>
          <p>
            Stop the profile’s session before saving. Restoring creates a separate profile. You may
            need to sign in again.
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
              .filter((profile) => !profile.disposable && !profile.trashedAt)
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
          disabled={
            pendingTarget({ profileId: checkpointProfileId }) ||
            !checkpointProfileId ||
            checkpointProfileReserved(checkpointProfileId)
          }
          title={
            checkpointProfileReserved(checkpointProfileId)
              ? "Stop this session before saving a checkpoint"
              : "Save supported profile state"
          }
        >
          <Plus size={15} />
          <PendingLabel type="checkpoint.create" target={{ profileId: checkpointProfileId }}>
            Save checkpoint
          </PendingLabel>
        </button>
      </form>
      {!state.checkpoints.length ? (
        <div className="compact-empty">
          <RotateCw size={26} />
          <p>No checkpoints saved yet</p>
          <span>
            {state.profiles.some((profile) => !profile.disposable && !profile.trashedAt)
              ? "Choose a stopped profile above to save its browser data."
              : "Create a saved profile with New profile before making your first checkpoint."}
          </span>
        </div>
      ) : (
        <div className="checkpoint-list">
          {state.checkpoints
            .toSorted((a, b) => b.createdAt.localeCompare(a.createdAt))
            .map((checkpoint) => (
              <article
                className="checkpoint-row"
                key={checkpoint.id}
                data-menu-scope={checkpoint.profileName}
                data-copy-id={checkpoint.id}
              >
                <div className="checkpoint-title">
                  <div>
                    <h3>
                      {checkpoint.profileName}{" "}
                      <ProfileStatusBadge state={state} profileId={checkpoint.profileId} />
                    </h3>
                    <p>
                      {date(checkpoint.createdAt)} · {bytes(checkpoint.bytes)} ·{" "}
                      {state.engines.find((engine) => engine.id === checkpoint.engine)?.name ??
                        checkpoint.engine}
                    </p>
                  </div>
                  <div className="button-row">
                    <button
                      className="button secondary small"
                      disabled={pendingTarget({ checkpointId: checkpoint.id })}
                      onClick={() => {
                        if (restoreId === checkpoint.id) return;
                        setRestoreId(checkpoint.id);
                        setRestoreName(defaultRestoreName(checkpoint.profileName));
                        setDeleteId(null);
                      }}
                      data-menu-action="Restore as new profile"
                    >
                      <RotateCw size={13} />
                      Restore as new profile
                    </button>
                    <button
                      className="button quiet small"
                      aria-label={`Delete checkpoint ${checkpoint.id}`}
                      data-menu-action="Delete checkpoint"
                      data-menu-danger=""
                      disabled={pendingTarget({ checkpointId: checkpoint.id })}
                      onClick={() => {
                        setDeleteId(checkpoint.id);
                        setRestoreId(null);
                      }}
                    >
                      <Trash2 size={13} />
                      Delete
                    </button>
                  </div>
                </div>
                {deleteId === checkpoint.id && (
                  <div className="inline-confirmation">
                    <span>Delete this checkpoint archive permanently?</span>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={() => setDeleteId(null)}
                      >
                        Keep
                      </button>
                      <button
                        type="button"
                        className="button small danger"
                        disabled={pendingTarget({ checkpointId: checkpoint.id })}
                        onClick={async () => {
                          if (
                            await execute(
                              { type: "checkpoint.delete", checkpointId: checkpoint.id },
                              { success: "Checkpoint deleted." },
                            )
                          ) {
                            setDeleteId(null);
                          }
                        }}
                      >
                        Confirm delete checkpoint
                      </button>
                    </div>
                  </div>
                )}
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
                  <ShieldCheck size={13} />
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
                        { success: "Checkpoint restored into a new profile." },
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
                      <button
                        className="button primary"
                        disabled={pendingTarget({ checkpointId: checkpoint.id })}
                      >
                        <PendingLabel
                          type="checkpoint.restore"
                          target={{ checkpointId: checkpoint.id }}
                        >
                          Restore checkpoint
                        </PendingLabel>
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
