import { sessionTime as time, controlLabel } from "./session-status";
import { useClient } from "./client";
import { occupied } from "./common";
import { useEffect, useMemo, useState } from "react";
import {
  ChevronRight,
  FolderPlus,
  Globe2,
  LoaderCircle,
  LockKeyhole,
  Pencil,
  Play,
  Plus,
  Search,
  SlidersHorizontal,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import type { Group, Profile, WorkspaceState } from "../shared/types";
import { resolveProfileEngine } from "./profile-engine";
import { BulkToolbar } from "./bulk";
import { WorkspaceImportDrawer } from "./transfer";
import { ProfileMenuTrigger, profileMenuTarget } from "./context-menu";
import { useAccountSearch } from "./account-search";

type SortKey = "name" | "lastUsedAt" | "createdAt" | "status";

interface ProfileViewPrefs {
  filter: string;
  groupFilter: string;
  tagFilter: string;
  sort: SortKey;
  showColumns: boolean;
}

const DEFAULT_PREFS: ProfileViewPrefs = {
  filter: "all",
  groupFilter: "all",
  tagFilter: "all",
  sort: "name",
  showColumns: false,
};

function prefsStorageKey(state: WorkspaceState) {
  const scope = state.workspaceId || window.location.host || "workspace";
  return `aperture.profile-view.v2.${scope}`;
}

function loadViewPrefs(key: string): ProfileViewPrefs {
  try {
    const raw = window.localStorage.getItem(key);
    if (!raw) return DEFAULT_PREFS;
    const parsed = JSON.parse(raw) as Partial<ProfileViewPrefs>;
    return {
      filter: typeof parsed.filter === "string" ? parsed.filter : "all",
      groupFilter: typeof parsed.groupFilter === "string" ? parsed.groupFilter : "all",
      tagFilter: typeof parsed.tagFilter === "string" ? parsed.tagFilter : "all",
      sort:
        parsed.sort === "lastUsedAt" || parsed.sort === "createdAt" || parsed.sort === "status"
          ? parsed.sort
          : "name",
      showColumns: Boolean(parsed.showColumns),
    };
  } catch {
    return DEFAULT_PREFS;
  }
}

export function ProfilePane({
  welcome,
  state,
  selectedProfileId,
  selectedSessionId,
  onSelectProfile,
  onSelectSession,
  onCreate,
  onStart,
}: {
  welcome: boolean;
  state: WorkspaceState;
  selectedProfileId: string | null;
  selectedSessionId?: string;
  onSelectProfile: (id: string) => void;
  onSelectSession: (id: string, profileId: string) => void;
  onCreate: () => void;
  onStart: (profile: Profile) => Promise<void>;
}) {
  const { execute, pendingTarget, pendingFor, stillWorkingTarget, profileLabels } = useClient();
  const storageKey = prefsStorageKey(state);
  const [search, setSearch] = useState("");
  const accounts = useAccountSearch(search);
  const [prefs, setPrefs] = useState<ProfileViewPrefs>(() => loadViewPrefs(storageKey));
  const [groupsOpen, setGroupsOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [newGroupName, setNewGroupName] = useState("");
  const [newGroupColor, setNewGroupColor] = useState(() =>
    getComputedStyle(document.documentElement).getPropertyValue("--profile-default").trim(),
  );
  const [editingGroup, setEditingGroup] = useState<Group | null>(null);
  const [editGroupName, setEditGroupName] = useState("");
  const [selectedIds, setSelectedIds] = useState<string[]>([]);

  useEffect(() => {
    try {
      window.localStorage.setItem(storageKey, JSON.stringify(prefs));
    } catch {
      // Storage quota or privacy mode is non-fatal.
    }
  }, [storageKey, prefs]);

  const activeProfiles = useMemo(
    () => state.profiles.filter((item) => !item.trashedAt),
    [state.profiles],
  );

  // Drop selected IDs that are no longer active (e.g., moved to Trash).
  const activeIdSet = useMemo(() => new Set(activeProfiles.map((p) => p.id)), [activeProfiles]);
  const validSelectedIds = useMemo(
    () => selectedIds.filter((id) => activeIdSet.has(id)),
    [selectedIds, activeIdSet],
  );
  useEffect(() => {
    if (validSelectedIds.length !== selectedIds.length) setSelectedIds(validSelectedIds);
  }, [selectedIds, validSelectedIds]);

  const allTags = useMemo(() => {
    const tags = new Set<string>();
    for (const p of activeProfiles) {
      for (const t of p.tags) tags.add(t);
    }
    return [...tags].sort((a, b) => a.localeCompare(b));
  }, [activeProfiles]);

  const hasFilters =
    !!search || prefs.filter !== "all" || prefs.groupFilter !== "all" || prefs.tagFilter !== "all";
  function clearFilters() {
    setSearch("");
    setPrefs((prev) => ({ ...DEFAULT_PREFS, sort: prev.sort, showColumns: prev.showColumns }));
  }

  const filteredProfiles = useMemo(() => {
    const query = search.trim().toLowerCase();
    const list = activeProfiles.filter((item) => {
      const matchesSearch = [item.name, item.notes, ...item.tags]
        .join(" ")
        .toLowerCase()
        .includes(query);
      if (!matchesSearch && !accounts.platforms.has(item.id)) return false;
      const running = state.sessions.some(
        (current) => current.profileId === item.id && occupied(current),
      );
      if (prefs.filter === "running" && !running) return false;
      if (prefs.filter !== "all" && prefs.filter !== "running" && item.engine !== prefs.filter)
        return false;
      if (prefs.groupFilter === "ungrouped" && item.groupId) return false;
      if (
        prefs.groupFilter !== "all" &&
        prefs.groupFilter !== "ungrouped" &&
        item.groupId !== prefs.groupFilter
      )
        return false;
      if (prefs.tagFilter !== "all" && !item.tags.includes(prefs.tagFilter)) return false;
      return true;
    });

    return [...list].sort((a, b) => {
      if (prefs.sort === "lastUsedAt") {
        return (
          (b.lastUsedAt ?? "").localeCompare(a.lastUsedAt ?? "") || a.name.localeCompare(b.name)
        );
      }
      if (prefs.sort === "createdAt") {
        return b.createdAt.localeCompare(a.createdAt) || a.name.localeCompare(b.name);
      }
      if (prefs.sort === "status") {
        const aRun = state.sessions.some((s) => s.profileId === a.id && occupied(s)) ? 1 : 0;
        const bRun = state.sessions.some((s) => s.profileId === b.id && occupied(s)) ? 1 : 0;
        return bRun - aRun || a.name.localeCompare(b.name);
      }
      return a.name.localeCompare(b.name);
    });
  }, [activeProfiles, state.sessions, search, prefs, accounts.platforms]);

  const visible = new Set(filteredProfiles.map((profile) => profile.id));
  const hiddenSelection = validSelectedIds.filter((id) => !visible.has(id));
  const hiddenProfile =
    hasFilters && selectedProfileId && !visible.has(selectedProfileId)
      ? activeProfiles.find((profile) => profile.id === selectedProfileId)
      : undefined;
  const orphanSessions = state.sessions.filter(
    (item) =>
      occupied(item) && !state.profiles.some((candidate) => candidate.id === item.profileId),
  );
  const starting = (profileId: string) =>
    pendingFor((command) => command.type === "session.start" && command.profileId === profileId);

  function toggleSelect(id: string) {
    setSelectedIds((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  }

  return (
    <section className={welcome ? "welcome-tools" : "profile-pane"} aria-label="Profiles">
      <div className="pane-heading">
        {!welcome && (
          <h2>
            Profiles <span className="count">{activeProfiles.length}</span>
          </h2>
        )}
        <div className="button-row">
          <button
            type="button"
            className={welcome ? "button quiet" : "icon-button"}
            aria-label={
              welcome ? "Import profiles from an archive or CSV" : "Import archive or CSV"
            }
            aria-expanded={importOpen}
            title="Import encrypted archive or CSV"
            onClick={() => {
              setImportOpen((open) => !open);
              setGroupsOpen(false);
            }}
          >
            <Upload size={15} />
            {welcome && "Import profiles"}
          </button>
          <button
            type="button"
            className={welcome ? "button quiet" : "icon-button"}
            aria-label="Manage groups"
            aria-expanded={groupsOpen}
            title="Manage groups"
            onClick={() => {
              setGroupsOpen((open) => !open);
              setImportOpen(false);
            }}
          >
            <FolderPlus size={16} />
            {welcome && "Manage groups"}
          </button>
          {!welcome && (
            <>
              <button
                type="button"
                className="icon-button"
                aria-label="Profile view columns"
                aria-pressed={prefs.showColumns}
                title="Toggle metadata columns"
                onClick={() => setPrefs((prev) => ({ ...prev, showColumns: !prev.showColumns }))}
              >
                <SlidersHorizontal size={15} />
              </button>
              <button
                className="icon-button"
                aria-label="Create profile"
                title="Create profile"
                onClick={onCreate}
              >
                <Plus size={17} />
              </button>
            </>
          )}
        </div>
      </div>

      {importOpen && (
        <WorkspaceImportDrawer
          onClose={() => setImportOpen(false)}
          onSelectProfile={onSelectProfile}
        />
      )}

      {groupsOpen && (
        <section className="group-drawer" aria-label="Profile groups">
          <div className="group-drawer-head">
            <strong>Groups</strong>
            <button
              type="button"
              className="icon-button"
              aria-label="Close groups"
              onClick={() => setGroupsOpen(false)}
            >
              <X size={13} />
            </button>
          </div>
          <form
            className="group-create-row"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!newGroupName.trim()) return;
              const res = await execute(
                {
                  type: "group.create",
                  input: { name: newGroupName.trim(), color: newGroupColor },
                },
                { success: "Group created." },
              );
              if (res?.data.group) setNewGroupName("");
            }}
          >
            <input
              aria-label="New group name"
              autoFocus
              placeholder="New group…"
              maxLength={60}
              value={newGroupName}
              onChange={(e) => setNewGroupName(e.target.value)}
            />
            <input
              type="color"
              aria-label="New group color"
              value={newGroupColor}
              onChange={(e) => setNewGroupColor(e.target.value)}
            />
            <button
              type="submit"
              className="button small secondary"
              disabled={!newGroupName.trim()}
            >
              Add
            </button>
          </form>
          {state.groups.length > 0 && (
            <ul className="group-list">
              {state.groups.map((g) => (
                <li key={g.id} data-menu-scope={g.name} data-copy-id={g.id} className="group-item">
                  {editingGroup?.id === g.id ? (
                    <form
                      className="group-edit-form"
                      onSubmit={async (e) => {
                        e.preventDefault();
                        if (!editGroupName.trim()) return;
                        const res = await execute(
                          {
                            type: "group.update",
                            groupId: g.id,
                            input: { name: editGroupName.trim() },
                          },
                          { success: "Group updated." },
                        );
                        if (res?.data.group) setEditingGroup(null);
                      }}
                    >
                      <input
                        aria-label={`Edit name for ${g.name}`}
                        value={editGroupName}
                        maxLength={60}
                        onChange={(e) => setEditGroupName(e.target.value)}
                      />
                      <button type="submit" className="button small primary">
                        Save
                      </button>
                      <button
                        type="button"
                        className="button small quiet"
                        onClick={() => setEditingGroup(null)}
                      >
                        Cancel
                      </button>
                    </form>
                  ) : (
                    <>
                      <span className="group-label">
                        <span className="group-swatch" style={{ background: g.color }} />
                        {g.name}
                      </span>
                      <div className="button-row">
                        <button
                          type="button"
                          className="icon-button"
                          data-menu-action="Rename group"
                          aria-label={`Rename ${g.name}`}
                          onClick={() => {
                            setEditingGroup(g);
                            setEditGroupName(g.name);
                          }}
                        >
                          <Pencil size={12} />
                        </button>
                        <button
                          type="button"
                          className="icon-button"
                          aria-label={`Delete group ${g.name}`}
                          onClick={() =>
                            void execute(
                              { type: "group.delete", groupId: g.id },
                              { success: `Removed group ${g.name}.` },
                            )
                          }
                        >
                          <Trash2 size={12} />
                        </button>
                      </div>
                    </>
                  )}
                </li>
              ))}
            </ul>
          )}
        </section>
      )}

      {!welcome && (
        <>
          <label className="search-field">
            <Search size={15} />
            <input
              aria-label="Search profiles"
              placeholder="Profiles, tags or accounts"
              title="Search by profile, tag, platform, username or email"
              autoComplete="off"
              spellCheck={false}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </label>

          <div className="profile-filter">
            <select
              aria-label="Filter profiles"
              value={prefs.filter}
              onChange={(event) => setPrefs((prev) => ({ ...prev, filter: event.target.value }))}
            >
              <option value="all">All engines</option>
              <option value="running">In use</option>
              <option value="chromium">Chromium</option>
              <option value="fingerprint">Linux worker</option>
              <option value="persona-chromium">Persona Chromium</option>
              <option value="android-device">Android Device</option>
            </select>
            <select
              aria-label="Sort profiles"
              title="Sort profiles"
              value={prefs.sort}
              onChange={(event) =>
                setPrefs((prev) => ({ ...prev, sort: event.target.value as SortKey }))
              }
            >
              <option value="name">Name</option>
              <option value="lastUsedAt">Last used</option>
              <option value="createdAt">Created</option>
              <option value="status">In use</option>
            </select>
          </div>

          {(state.groups.length > 0 || allTags.length > 0) && (
            <div className="profile-filter secondary-filter">
              {state.groups.length > 0 && (
                <select
                  aria-label="Filter by group"
                  value={prefs.groupFilter}
                  onChange={(e) => setPrefs((prev) => ({ ...prev, groupFilter: e.target.value }))}
                >
                  <option value="all">All groups</option>
                  <option value="ungrouped">Ungrouped</option>
                  {state.groups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </select>
              )}
              {allTags.length > 0 && (
                <select
                  aria-label="Filter by tag"
                  value={prefs.tagFilter}
                  onChange={(e) => setPrefs((prev) => ({ ...prev, tagFilter: e.target.value }))}
                >
                  <option value="all">All tags</option>
                  {allTags.map((tag) => (
                    <option key={tag} value={tag}>
                      #{tag}
                    </option>
                  ))}
                </select>
              )}
            </div>
          )}

          {hasFilters && (
            <div className="filter-result">
              <span role="status">
                {filteredProfiles.length} of {activeProfiles.length} shown
              </span>
              <button type="button" className="text-button" onClick={clearFilters}>
                Clear filters
              </button>
              {accounts.notice && (
                <span className="filter-warning" role="status">
                  {accounts.notice}{" "}
                  {accounts.retry && (
                    <button type="button" className="text-button" onClick={accounts.retry}>
                      Retry
                    </button>
                  )}
                </span>
              )}
              {hiddenProfile && (
                <span role="status" className="filter-warning">
                  <strong>
                    {profileLabels.get(hiddenProfile.id)?.title ?? hiddenProfile.name}
                  </strong>{" "}
                  is open but hidden by filters.
                </span>
              )}
            </div>
          )}
          {filteredProfiles.length > 0 && (
            <div className="bulk-select-strip">
              <button
                type="button"
                className="text-button"
                onClick={() => {
                  const allVisibleSelected =
                    filteredProfiles.length > 0 &&
                    filteredProfiles.every((p) => validSelectedIds.includes(p.id));
                  if (allVisibleSelected) {
                    setSelectedIds((prev) =>
                      prev.filter((id) => !filteredProfiles.some((p) => p.id === id)),
                    );
                  } else {
                    setSelectedIds((prev) => [
                      ...new Set([...prev, ...filteredProfiles.map((p) => p.id)]),
                    ]);
                  }
                }}
              >
                {filteredProfiles.length > 0 &&
                filteredProfiles.every((p) => validSelectedIds.includes(p.id))
                  ? "Deselect visible"
                  : "Select visible"}
              </button>
            </div>
          )}

          {validSelectedIds.length > 0 && (
            <BulkToolbar
              state={state}
              selectedIds={validSelectedIds}
              hiddenIds={hiddenSelection}
              onKeepVisible={() => setSelectedIds(validSelectedIds.filter((id) => visible.has(id)))}
              onClearSelection={() => setSelectedIds([])}
              onSelectProfileIds={(ids) => setSelectedIds(ids)}
            />
          )}

          <div className="profile-list">
            {filteredProfiles.map((item) => {
              const { session: runningSession, attributes } = profileMenuTarget(state, item.id);
              const settledSession = state.sessions
                .filter((current) => current.profileId === item.id)
                .toSorted((a, b) => b.startedAt.localeCompare(a.startedAt))[0];
              const duplicateLabel = profileLabels.get(item.id);
              const platform = accounts.platforms.get(item.id);
              const group =
                item.groupId && !duplicateLabel
                  ? state.groups.find((g) => g.id === item.groupId)
                  : undefined;
              const proxy = item.proxyId
                ? state.proxies.find((p) => p.id === item.proxyId)
                : undefined;
              const isChecked = validSelectedIds.includes(item.id);
              const label = duplicateLabel?.title ?? item.name;
              return (
                <div
                  key={item.id}
                  className={`profile-row ${selectedProfileId === item.id ? "selected" : ""}`}
                  {...attributes}
                >
                  <input
                    type="checkbox"
                    className="profile-check"
                    aria-label={`Select ${label}`}
                    checked={isChecked}
                    onChange={() => toggleSelect(item.id)}
                  />
                  <button
                    className="profile-select"
                    onClick={() => onSelectProfile(item.id)}
                    aria-pressed={selectedProfileId === item.id}
                  >
                    <span className="profile-glyph">
                      <Globe2 size={18} />
                    </span>
                    <span className="profile-copy">
                      <strong title={label}>{item.name}</strong>
                      {platform && (
                        <span className="profile-tags account-match">{platform} account</span>
                      )}
                      {duplicateLabel && (
                        <span className="profile-tags" title={duplicateLabel.detail}>
                          {duplicateLabel.detail}
                        </span>
                      )}
                      <span>
                        {runningSession ? (
                          <>
                            <span
                              className={`status-dot ${runningSession.cleanupPending ? "error" : "live"}`}
                            />
                            {controlLabel(runningSession)}
                          </>
                        ) : (
                          (state.engines.find((engine) => engine.id === item.engine)?.name ??
                          item.engine)
                        )}
                      </span>
                      {settledSession?.failureReason && !runningSession && (
                        <small className="empty-error">{settledSession.failureReason}</small>
                      )}
                      {(group || item.tags.length > 0 || prefs.showColumns) && (
                        <span
                          className="profile-tags"
                          title={[group?.name, ...item.tags].filter(Boolean).join(" · ")}
                        >
                          {group ? `${group.name} · ` : ""}
                          {item.tags.slice(0, 2).join(" · ")}
                          {item.tags.length > 2 ? ` +${item.tags.length - 2}` : ""}
                          {prefs.showColumns && proxy ? ` · ${proxy.name}` : ""}
                          {prefs.showColumns && item.lastUsedAt
                            ? ` · Used ${time(item.lastUsedAt)}`
                            : ""}
                        </span>
                      )}
                    </span>
                  </button>
                  <button
                    className="icon-button profile-launch"
                    aria-label={
                      stillWorkingTarget({ profileId: item.id }, "session.start")
                        ? `Still working on ${label}`
                        : starting(item.id)
                          ? "Starting browser…"
                          : runningSession
                            ? `View ${label}`
                            : `Start ${label}`
                    }
                    title={
                      stillWorkingTarget({ profileId: item.id }, "session.start")
                        ? `Still working on ${label}`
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
                      runningSession
                        ? onSelectSession(runningSession.id, item.id)
                        : void onStart(item)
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
                  <ProfileMenuTrigger name={label} />
                </div>
              );
            })}
            {!filteredProfiles.length && (
              <div className="list-empty">
                <Globe2 size={24} />
                <p>
                  {accounts.loading
                    ? "Searching accounts…"
                    : accounts.notice
                      ? "No matching profile names or tags"
                      : activeProfiles.length
                        ? "No matching profiles"
                        : "Your identities start here"}
                </p>
                <span>
                  {activeProfiles.length
                    ? "Try another name or filter."
                    : "Save a profile to keep its configuration and website state together."}
                </span>
                {!activeProfiles.length && (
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
                    data-menu-scope="Quick session"
                    data-menu-action="View session"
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
        </>
      )}
    </section>
  );
}
