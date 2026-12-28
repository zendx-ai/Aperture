import type { Group, Profile } from "../shared/types";

interface ProfileLabel {
  title: string;
  detail: string;
}

// Build labels from the whole saved inventory. Filtering down to one row
// must not remove the distinction that led the operator to choose it.
export function duplicateProfileLabels(
  profiles: readonly Profile[],
  groups: readonly Group[],
): ReadonlyMap<string, ProfileLabel> {
  const byName = new Map<string, Profile[]>();
  for (const profile of profiles) {
    if (profile.trashedAt || profile.disposable) continue;
    const key = profile.name.trim().toLowerCase();
    const matches = byName.get(key);
    if (matches) matches.push(profile);
    else byName.set(key, [profile]);
  }
  const groupNames = new Map(groups.map((group) => [group.id, group.name]));
  const labels = new Map<string, ProfileLabel>();
  for (const matches of byName.values()) {
    if (matches.length === 1) continue;
    const prefixes = new Set(matches.map((profile) => profile.id.slice(0, 8)));
    for (const profile of matches) {
      const id = prefixes.size === matches.length ? profile.id.slice(0, 8) : profile.id;
      const group = profile.groupId && groupNames.get(profile.groupId);
      const detail = group ? `#${id} · ${group}` : `#${id}`;
      labels.set(profile.id, { title: `${profile.name} · ${detail}`, detail });
    }
  }
  return labels;
}
