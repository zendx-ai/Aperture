import { useEffect, useRef, useState } from "react";
import { AlertTriangle, RotateCcw, Trash2 } from "lucide-react";
import type { Blocker, Profile, WorkspaceState } from "../shared/types";
import { query, useClient, type View } from "./client";
import { date, Empty } from "./library.common";
import { ApiError } from "./request";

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
      return { view: "windows", label: "Open Windows" };
    case "run":
      return { view: "tasks", label: "Open Tasks" };
    default:
      return null;
  }
}

type DeletionReview =
  | { status: "checking" | "ready" }
  | { status: "blocked"; message: string; blockers: Blocker[] };

function dependencyLabel(state: WorkspaceState, kind: string, id: string) {
  switch (kind) {
    case "artifact":
      return state.artifacts.find((a) => a.id === id)?.name;
    case "task":
      return state.tasks.find((t) => t.id === id)?.name;
    case "run":
    case "accepted_baseline":
      return state.runs.find((r) => r.id === id)?.name;
    case "checkpoint":
      return state.checkpoints.find((c) => c.id === id)?.profileName;
    case "collection":
      return state.collections.find((c) => c.id === id)?.name;
  }
  return undefined;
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
  const [review, setReview] = useState<
    (DeletionReview & { id: string; trashedAt: Profile["trashedAt"] }) | null
  >(null);
  const pendingReview = useRef<AbortController | null>(null);
  useEffect(() => () => pendingReview.current?.abort(), []);
  function dismiss() {
    pendingReview.current?.abort();
    setReview(null);
  }

  async function reviewPurge(profile: Profile) {
    pendingReview.current?.abort();
    const request = new AbortController();
    pendingReview.current = request;
    const target = { id: profile.id, trashedAt: profile.trashedAt };
    setReview({ ...target, status: "checking" });
    try {
      const { data } = await query(
        { type: "profile.cleanupPlan", profileId: profile.id, omitState: true },
        request.signal,
      );
      if (request.signal.aborted) return;
      const plan = data.cleanupPlan;
      if (!plan || plan.profileId !== profile.id || plan.profileState !== "trashed") {
        setReview({
          ...target,
          status: "blocked",
          message: "The profile changed. Refresh Trash before continuing.",
          blockers: [],
        });
        return;
      }
      if (plan.purge.status === "requires_process_check") {
        setReview({ ...target, status: "ready" });
        return;
      }
      const blockers = plan.purge.blockers.map(({ id, kind, action }) => ({
        id,
        kind,
        label: dependencyLabel(state, kind, id) ?? id,
        reason: action,
      }));
      setReview({
        ...target,
        status: "blocked",
        message: "Resolve these dependencies before deleting this profile.",
        blockers,
      });
    } catch {
      if (!request.signal.aborted)
        setReview({
          ...target,
          status: "blocked",
          message: "Could not check dependencies. Check your connection and try again.",
          blockers: [],
        });
    }
  }

  const trashed = state.profiles
    .filter((p) => !!p.trashedAt)
    .toSorted((a, b) => (b.trashedAt ?? "").localeCompare(a.trashedAt ?? ""));

  async function runPurge(profile: Profile) {
    if (
      review?.status !== "ready" ||
      review.id !== profile.id ||
      review.trashedAt !== profile.trashedAt
    )
      return;
    const target = review;
    await execute(
      {
        type: "profile.purge",
        profileId: profile.id,
      },
      {
        success: `Permanently deleted ${profile.name}.`,
        onError: (message, err) => {
          const blockers = err instanceof ApiError ? (err.blockers ?? []) : [];
          setReview((current) =>
            current === target ? { ...target, status: "blocked", message, blockers } : current,
          );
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
            const busy = pendingTarget({ profileId: profile.id });
            const current =
              review?.id === profile.id && review.trashedAt === profile.trashedAt ? review : null;
            const blockersForProfile = current?.status === "blocked" ? current : null;

            return (
              <article
                className="checkpoint-row"
                key={profile.id}
                data-menu-scope={profile.name}
                data-copy-id={profile.id}
              >
                <div className="checkpoint-title">
                  <div>
                    <h3>{profile.name}</h3>
                    <p>
                      Trashed {profile.trashedAt ? date(profile.trashedAt) : "recently"} ·{" "}
                      {state.engines.find((e) => e.id === profile.engine)?.name ?? profile.engine}
                      {profile.purging ? " · Deleting permanently…" : ""}
                    </p>
                  </div>
                  <div className="button-row">
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy || profile.purging}
                      data-menu-action="Restore"
                      onClick={async () => {
                        const res = await execute(
                          { type: "profile.restore", profileId: profile.id },
                          { success: `Restored ${profile.name} (unattended writes cleared).` },
                        );
                        if (res?.data.profile) {
                          dismiss();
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
                      data-menu-action="Delete permanently"
                      data-menu-danger=""
                      onClick={() => void reviewPurge(profile)}
                    >
                      <Trash2 size={13} /> Delete permanently
                    </button>
                  </div>
                </div>

                {current && (
                  <div
                    className="inline-confirmation"
                    role="region"
                    aria-label="Permanent deletion"
                  >
                    <div>
                      <strong>
                        {current.status === "ready"
                          ? "Permanently delete " + profile.name + "?"
                          : "Review deletion"}
                      </strong>
                      <p className="muted" role="status">
                        {current.status === "checking"
                          ? "Checking dependencies…"
                          : current.status === "blocked"
                            ? "The profile stays in Trash."
                            : "This removes the profile and its browser files. Aperture checks for open browsers again before deleting."}
                      </p>
                    </div>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={() => {
                          dismiss();
                        }}
                      >
                        Keep in Trash
                      </button>
                      {current.status === "ready" && (
                        <button
                          type="button"
                          className="button small danger"
                          disabled={busy || profile.purging}
                          onClick={() => void runPurge(profile)}
                        >
                          Confirm permanent delete
                        </button>
                      )}
                      {current.status === "blocked" && (
                        <button
                          type="button"
                          className="button small secondary"
                          disabled={busy || profile.purging}
                          onClick={() => void reviewPurge(profile)}
                        >
                          Check again
                        </button>
                      )}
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
                            <li key={`${b.kind}-${b.id}-${b.reason}`} data-copy-id={b.id}>
                              <span>
                                <strong>{b.kind.replaceAll("_", " ")}</strong> · {b.label || b.id} ·{" "}
                                {b.reason.replaceAll("_", " ")}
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
