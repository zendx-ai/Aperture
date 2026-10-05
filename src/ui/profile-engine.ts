import type { EngineStatus, Profile, ProfileEngineStatus } from "../shared/types";

export function resolveProfileEngine(
  engines: readonly EngineStatus[],
  profile: Pick<Profile, "id" | "engine">,
  profileEngines?: Record<string, ProfileEngineStatus>,
): EngineStatus | undefined {
  const engine = engines.find((item) => item.id === profile.engine);
  const status = profileEngines?.[profile.id];
  if (!engine || !status) return engine;
  // A healthy pinned build must clear any reason from a broken global default.
  return { ...engine, ...status, reason: status.reason };
}
