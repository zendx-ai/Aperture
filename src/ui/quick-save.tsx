import { PendingLabel } from "./pending-label";
import { useState, type FormEvent } from "react";
import type { Profile } from "../shared/types";
import { PROFILE_NAME_MAX_LENGTH } from "../shared/limits";
import { useClient } from "./client";

export function QuickSave({ profile }: { profile: Profile }) {
  const { execute, pendingTarget } = useClient();
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const busy = pendingTarget({ profileId: profile.id });

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!name.trim() || busy) return;
    setError("");
    await execute(
      { type: "profile.keep", profileId: profile.id, name: name.trim() },
      { success: "Profile saved. Stopping now keeps its browser data.", onError: setError },
    );
  }

  return (
    <div className="attention-banner quick-save">
      <span>Stopping deletes this Quick session’s browser data.</span>
      {editing ? (
        <form onSubmit={(event) => void save(event)}>
          <label className="field">
            Saved profile name
            <input
              autoFocus
              value={name}
              required
              maxLength={PROFILE_NAME_MAX_LENGTH}
              onChange={(event) => setName(event.target.value)}
              disabled={busy}
            />
          </label>
          <div className="button-row">
            <button className="button small primary" disabled={busy || !name.trim()}>
              <PendingLabel type="profile.keep" target={{ profileId: profile.id }}>
                {busy ? "Saving…" : "Save profile"}
              </PendingLabel>
            </button>
            <button type="button" className="button small quiet" onClick={() => setEditing(false)}>
              Cancel
            </button>
          </div>
          {error && <p role="alert">{error}</p>}
        </form>
      ) : (
        <button className="button small secondary" onClick={() => setEditing(true)} disabled={busy}>
          <PendingLabel type="profile.keep" target={{ profileId: profile.id }}>
            Save as profile
          </PendingLabel>
        </button>
      )}
    </div>
  );
}
