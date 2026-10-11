import { sessionTime as time } from "./session-status";
import { controlLabel } from "./session-status";
import { useClient } from "./client";
import { occupied } from "./common";
import { useState } from "react";
import { ChevronRight, Globe2, LockKeyhole, LoaderCircle, Play, Plus, Search } from "lucide-react";
import type { Profile, WorkspaceState } from "../shared/types";
import { resolveProfileEngine } from "./profile-engine";

export function ProfilePane({
  state,
  selectedProfileId,
  selectedSessionId,
  onSelectProfile,
  onSelectSession,
  onCreate,
  onStart,
}: {
  state: WorkspaceState;
  selectedProfileId: string | null;
  selectedSessionId?: string;
  onSelectProfile: (id: string) => void;
  onSelectSession: (id: string, profileId: string) => void;
  onCreate: () => void;
  onStart: (profile: Profile) => Promise<void>;
}) {
  const { pendingTarget, pendingFor, stillWorkingTarget } = useClient();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("all");
  const filteredProfiles = state.profiles.filter((item) => {
    const matches = [item.name, item.notes, ...item.tags]
      .join(" ")
      .toLowerCase()
      .includes(search.toLowerCase());
    const running = state.sessions.some(
      (current) => current.profileId === item.id && occupied(current),
    );
    return (
      matches && (filter === "all" || (filter === "running" ? running : item.engine === filter))
    );
  });
  const orphanSessions = state.sessions.filter(
    (item) =>
      occupied(item) && !state.profiles.some((candidate) => candidate.id === item.profileId),
  );
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);
  return (
    <section className="profile-pane" aria-label="Profiles">
      <div className="pane-heading">
        <h2>
          Profiles <span className="count">{state.profiles.length}</span>
        </h2>
        <button className="icon-button" aria-label="Create profile" onClick={onCreate}>
          <Plus size={17} />
        </button>
      </div>
      <label className="search-field">
        <Search size={15} />
        <input
          aria-label="Search profiles"
          placeholder="Search profiles or tags"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      </label>
      <div className="profile-filter">
        <select
          aria-label="Filter profiles"
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        >
          <option value="all">All profiles</option>
          <option value="running">In use</option>
          <option value="chromium">Native Chromium</option>
          <option value="fingerprint">Fingerprint engine</option>
          <option value="native-fingerprint">Native Canvas privacy</option>
        </select>
        <span>{filteredProfiles.length} shown</span>
      </div>
      <div className="profile-list">
        {filteredProfiles.map((item) => {
          const runningSession = state.sessions.find(
            (current) => current.profileId === item.id && occupied(current),
          );
          const settledSession = state.sessions
            .filter((current) => current.profileId === item.id)
            .toSorted((a, b) => b.startedAt.localeCompare(a.startedAt))[0];
          return (
            <div
              key={item.id}
              className={`profile-row ${selectedProfileId === item.id ? "selected" : ""}`}
            >
              <button
                className="profile-select"
                onClick={() => onSelectProfile(item.id)}
                aria-pressed={selectedProfileId === item.id}
              >
                <span className="profile-glyph">
                  <Globe2 size={18} />
                </span>
                <span className="profile-copy">
                  <strong>{item.name}</strong>
                  <span>
                    {runningSession ? (
                      <>
                        <span
                          className={`status-dot ${runningSession.cleanupPending ? "error" : "live"}`}
                        />
                        {controlLabel(runningSession)}
                      </>
                    ) : (
                      `${state.engines.find((engine) => engine.id === item.engine)?.name ?? item.engine} · ${item.disposable ? "Quick session" : "Saved profile"}`
                    )}
                  </span>
                  {settledSession?.failureReason && !runningSession && (
                    <small className="empty-error">{settledSession.failureReason}</small>
                  )}
                  {item.tags.length > 0 && (
                    <span className="profile-tags">
                      {item.tags.slice(0, 2).join(" · ")}
                      {item.tags.length > 2 ? ` +${item.tags.length - 2}` : ""}
                    </span>
                  )}
                </span>
              </button>
              <button
                className="icon-button profile-launch"
                aria-label={
                  stillWorkingTarget({ profileId: item.id }, "session.start")
                    ? `Still working on ${item.name}`
                    : starting(item.id)
                      ? "Starting browser…"
                      : runningSession
                        ? `View ${item.name}`
                        : `Start ${item.name}`
                }
                title={
                  stillWorkingTarget({ profileId: item.id }, "session.start")
                    ? `Still working on ${item.name}`
                    : starting(item.id)
                      ? "Starting browser…"
                      : runningSession
                        ? "View session"
                        : "Start session"
                }
                disabled={
                  !runningSession &&
                  (pendingTarget({ profileId: item.id }) ||
                    !resolveProfileEngine(state.engines, item, state.profileEngines)?.available)
                }
                onClick={() =>
                  runningSession ? onSelectSession(runningSession.id, item.id) : void onStart(item)
                }
              >
                {starting(item.id) ? (
                  <LoaderCircle size={14} className="spin" />
                ) : runningSession ? (
                  <ChevronRight size={16} />
                ) : (
                  <Play size={14} />
                )}
              </button>
            </div>
          );
        })}
        {!filteredProfiles.length && (
          <div className="list-empty">
            <Globe2 size={24} />
            <p>{state.profiles.length ? "No matching profiles" : "Your identities start here"}</p>
            <span>
              {state.profiles.length
                ? "Try another name or filter."
                : "Save a profile to keep its configuration and website state together."}
            </span>
            {!state.profiles.length && (
              <button className="text-button" onClick={onCreate}>
                Create a profile <Plus size={13} />
              </button>
            )}
          </div>
        )}
        {orphanSessions.length > 0 && (
          <>
            <h3 className="list-subheading">Quick sessions</h3>
            {orphanSessions.map((item) => (
              <button
                key={item.id}
                className={`quick-session-row ${selectedSessionId === item.id ? "selected" : ""}`}
                onClick={() => onSelectSession(item.id, item.profileId)}
              >
                <span className="status-dot live" />
                <span>
                  {item.pages[0]?.title || "Quick session"}
                  <small>{time(item.startedAt)}</small>
                </span>
                <ChevronRight size={14} />
              </button>
            ))}
          </>
        )}
      </div>
      <div className="profile-pane-footer">
        <LockKeyhole size={13} />
        <span>Saved locally on this device</span>
      </div>
    </section>
  );
}
