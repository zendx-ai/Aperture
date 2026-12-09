import { useState } from "react";
import { AlertTriangle, RotateCcw, Trash2 } from "lucide-react";
import type { Blocker, Profile, WorkspaceState } from "../shared/types";
import { useClient, type View } from "./client";
import { date, Empty } from "./library.common";
import { ApiError } from "./request";

const SEVEN_DAYS_MS = 7 * 24 * 60 * 60 * 1000;

function purgeEligibleIso(trashedAt: string | null): string | null {
  if (!trashedAt) return null;
  const ms = Date.parse(trashedAt);
  if (Number.isNaN(ms)) return null;
  return new Date(ms + SEVEN_DAYS_MS).toISOString();
}

function blockerDestination(kind: string): { view: View; label: string } | null {
  switch (kind) {
    case "task":
    case "accepted_baseline":
      return { view: "tasks", label: "Open Tasks" };
    case "collection":
      return { view: "collections", label: "Open Collections" };
    case "checkpoint":
      return { view: "checkpoints", label: "Open Checkpoints" };
    case "artifact":
      return { view: "artifacts", label: "Open Artifacts" };
    case "operation":
    case "proposal":
      return { view: "attention", label: "Open Attention" };
    case "session":
    case "run":
      return { view: "tasks", label: "Open Tasks" };
    default:
      return null;
  }
}

export function TrashPage({
  state,
  onBrowse,
  onOpenView,
  onSelectProfile,
}: {
  state: WorkspaceState;
  onBrowse: () => void;
  onOpenView: (view: View) => void;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, pendingTarget } = useClient();
  const [confirmPurge, setConfirmPurge] = useState<Profile | null>(null);
  const [purgeBlockers, setPurgeBlockers] = useState<{
    profileId: string;
    message: string;
    blockers: Blocker[];
  } | null>(null);

  const trashed = state.profiles
    .filter((p) => !!p.trashedAt)
    .toSorted((a, b) => (b.trashedAt ?? "").localeCompare(a.trashedAt ?? ""));

  async function runPurge(profile: Profile) {
    setPurgeBlockers(null);
    await execute(
      {
        type: "profile.purge",
        profileId: profile.id,
      },
      {
        success: `Permanently deleted ${profile.name}.`,
        onError: (message, err) => {
          const blockers = err instanceof ApiError ? (err.blockers ?? []) : [];
          setPurgeBlockers({ profileId: profile.id, message, blockers });
        },
      },
    );
  }

  return (
    <div className="library-page">
      <div className="library-toolbar">
        <p className="muted">
          Trashed profiles keep their browser files safely out of active views. Restoring clears
          unattended agent write permission automatically.
        </p>
        <span className="toolbar-count muted">{trashed.length} in Trash</span>
      </div>

      {!trashed.length ? (
        <Empty icon={Trash2} title="Trash is empty" onBrowse={onBrowse}>
          Moving a profile to Trash makes removal reversible until you delete it permanently.
        </Empty>
      ) : (
        <div className="card-list">
          {trashed.map((profile) => {
            const eligible = purgeEligibleIso(profile.trashedAt);
            const busy = pendingTarget({ profileId: profile.id });
            const isConfirming = confirmPurge?.id === profile.id;
            const blockersForProfile =
              purgeBlockers?.profileId === profile.id ? purgeBlockers : null;

            return (
              <article className="checkpoint-row" key={profile.id}>
                <div className="checkpoint-title">
                  <div>
                    <h3>{profile.name}</h3>
                    <p>
                      Trashed {profile.trashedAt ? date(profile.trashedAt) : "recently"} ·{" "}
                      {eligible ? `Eligible for permanent deletion ${date(eligible)}` : ""} ·{" "}
                      {profile.engine}
                      {profile.purging ? " · Deleting permanently…" : ""}
                    </p>
                  </div>
                  <div className="button-row">
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy || profile.purging}
                      onClick={async () => {
                        const res = await execute(
                          { type: "profile.restore", profileId: profile.id },
                          { success: `Restored ${profile.name} (unattended writes cleared).` },
                        );
                        if (res?.data.profile) {
                          setConfirmPurge(null);
                          setPurgeBlockers(null);
                          onSelectProfile(res.data.profile.id);
                        }
                      }}
                    >
                      <RotateCcw size={13} /> Restore
                    </button>
                    <button
                      type="button"
                      className="button danger small"
                      disabled={busy || profile.purging}
                      onClick={() => {
                        setPurgeBlockers(null);
                        setConfirmPurge(isConfirming ? null : profile);
                      }}
                    >
                      <Trash2 size={13} /> Delete permanently
                    </button>
                  </div>
                </div>

                {isConfirming && (
                  <div
                    className="inline-confirmation"
                    role="region"
                    aria-label="Permanent deletion"
                  >
                    <div>
                      <strong>Permanently delete {profile.name}?</strong>
                      <p className="muted">
                        Removes the saved browser directory and profile record once no Tasks, Runs,
                        Collections, Checkpoints, or Artifacts depend on it.
                      </p>
                    </div>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={() => {
                          setConfirmPurge(null);
                          setPurgeBlockers(null);
                        }}
                      >
                        Keep in Trash
                      </button>
                      <button
                        type="button"
                        className="button small danger"
                        disabled={busy}
                        onClick={() => void runPurge(profile)}
                      >
                        Confirm permanent delete
                      </button>
                    </div>
                  </div>
                )}

                {blockersForProfile && (
                  <div className="inline-error" role="alert">
                    <div className="button-row">
                      <AlertTriangle size={14} />
                      <strong>{blockersForProfile.message}</strong>
                    </div>
                    {blockersForProfile.blockers.length > 0 && (
                      <ul className="blocker-list">
                        {blockersForProfile.blockers.map((b) => {
                          const dest = blockerDestination(b.kind);
                          return (
                            <li key={`${b.kind}-${b.id}`}>
                              <span>
                                <strong>{b.kind.replace("_", " ")}</strong>: {b.label || b.id} (
                                {b.reason})
                              </span>
                              {dest && (
                                <button
                                  type="button"
                                  className="text-button"
                                  onClick={() => onOpenView(dest.view)}
                                >
                                  {dest.label}
                                </button>
                              )}
                            </li>
                          );
                        })}
                      </ul>
                    )}
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
}
