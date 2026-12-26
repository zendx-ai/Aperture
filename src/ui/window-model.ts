import type { PageInfo, Session, WorkspaceState } from "../shared/types";
import { assignNumbers, sameWindow, type Slot, type WindowKey } from "./window-command";
import { useLayoutEffect, useRef } from "react";
import { occupied } from "./common";

export type Tile = WindowKey & { session: Session; page?: PageInfo; name: string };
export function useWindowNumbers(sessions: Session[]) {
  const saved = useRef<Slot[]>([]);
  const slots = assignNumbers(
    saved.current,
    sessions
      .filter((session) => session.purpose !== "maintenance" && occupied(session))
      .sort((a, b) => a.startedAt.localeCompare(b.startedAt) || a.id.localeCompare(b.id))
      .map((session) => session.id),
  );
  useLayoutEffect(() => {
    saved.current = slots;
  }, [slots]);
  return slots;
}

export function windowTiles(state: WorkspaceState, slots: Slot[]): Tile[] {
  const profiles = new Map(state.profiles.map((profile) => [profile.id, profile.name]));
  const sessions = new Map(state.sessions.map((session) => [session.id, session]));
  return slots.flatMap(({ id, number }) => {
    const session = sessions.get(id);
    if (!session) return [];
    const page = session.pages.find((item) => item.id === session.activePageId);
    return [
      {
        id,
        number,
        session,
        page,
        name: profiles.get(session.profileId) ?? "Browser session",
        url: page?.url ?? "",
        pageId: page?.id ?? "",
        revision: page?.revision ?? 0,
        generation: session.generation,
        eligible:
          session.status === "running" &&
          !session.cleanupPending &&
          session.control === "human" &&
          !!page &&
          !session.dialog &&
          !session.external,
      },
    ];
  });
}

export function assertTarget(original: WindowKey, tiles: Tile[]) {
  const current = tiles.find((tile) => tile.id === original.id);
  if (!current || !sameWindow(original, current))
    throw new Error(
      "Window " + original.number + " changed. Check its page and control, then try again.",
    );
  if (!current.eligible)
    throw new Error(
      "Window " +
        original.number +
        " isn’t ready for input. Open it in Browser to review control or attention.",
    );
  return current;
}

export function expectedTarget({ generation, pageId, revision }: WindowKey) {
  return { generation, pageId, revision };
}
