import { useCommand } from "./client";
import { occupied } from "./common";
import { useState } from "react";
import type { WorkspaceState } from "../shared/types";

export function EnginePolicy({ state }: { state: WorkspaceState }) {
  const profiles = state.profiles.filter(
    (profile) =>
      profile.engine === "chromium" &&
      !profile.disposable &&
      !profile.trashedAt &&
      !state.sessions.some((session) => session.profileId === profile.id && occupied(session)),
  );
  const [profileId, setProfileId] = useState("");
  const [family, setFamily] = useState<"regular" | "testing">("regular");
  const [keychain, setKeychain] = useState<"system" | "legacy-mock">("system");
  const [acknowledged, setAcknowledged] = useState(false);
  const {
    run: runCommand,
    busy,
    stillWorking,
    error,
  } = useCommand(
    (command) => command.type === "profile.enginePolicy" && command.profileId === profileId,
  );

  return (
    <section className="settings-section">
      <div className="settings-description">
        <h3>Browser compatibility recovery</h3>
        <p>
          Use this when an existing profile stops with an engine-policy review error. Stop the
          profile first.
        </p>
        <p className="field-help">
          Aperture creates a checkpoint before recording your choice. Changing the browser family or
          keychain can make saved website logins unavailable; a checkpoint does not convert
          credentials. Legacy mock-keychain mode retains old compatibility and is not a secure
          credential vault.
        </p>
      </div>
      <form
        className="settings-controls"
        onSubmit={async (event) => {
          event.preventDefault();
          const result = await runCommand(
            {
              type: "profile.enginePolicy",
              profileId,
              input: { family, keychain, acknowledged: true },
            },
            {
              success: "Browser policy saved. The previous state is checkpointed.",
            },
          );
          if (result) setAcknowledged(false);
        }}
      >
        <label className="field">
          Stopped profile
          <select
            required
            value={profileId}
            onChange={(event) => {
              setProfileId(event.target.value);
              setAcknowledged(false);
            }}
          >
            <option value="">Choose a native Chrome profile</option>
            {profiles.map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.name}
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          Browser family
          <select
            value={family}
            onChange={(event) => {
              setFamily(event.target.value as typeof family);
              setAcknowledged(false);
            }}
          >
            <option value="regular">Installed regular Chrome</option>
            <option value="testing">Chrome for Testing (testing only)</option>
          </select>
        </label>
        <label className="field">
          Credential compatibility
          <select
            value={keychain}
            onChange={(event) => {
              setKeychain(event.target.value as typeof keychain);
              setAcknowledged(false);
            }}
          >
            <option value="system">System keychain</option>
            <option value="legacy-mock">Legacy mock keychain</option>
          </select>
        </label>
        <label className="checkbox-field align-start">
          <input
            type="checkbox"
            checked={acknowledged}
            onChange={(event) => setAcknowledged(event.target.checked)}
          />
          I reviewed the previous browser setup and understand that saved logins may need recovery.
        </label>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
        <button
          className="button secondary"
          disabled={busy || !acknowledged || !profiles.some((profile) => profile.id === profileId)}
        >
          {stillWorking ? "Still working" : busy ? "Checkpointing…" : "Checkpoint and apply policy"}
        </button>
      </form>
    </section>
  );
}
