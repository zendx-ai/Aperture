import type { Session } from "../shared/types";
export function controlLabel(session: Session, place: "profile" | "desk" = "profile") {
  if (session.cleanupPending) return "Cleanup pending";
  if (session.status === "starting") return "Starting";
  if (session.control === "human") return place === "profile" ? "Your control" : "You have control";
  if (session.control === "attention") return "Needs attention";
  if (session.owner) return place === "profile" ? session.owner : `${session.owner} has control`;
  return place === "profile" ? "Agent ready" : "Available to agents";
}

export function sessionTime(value: string) {
  return new Date(value).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}
