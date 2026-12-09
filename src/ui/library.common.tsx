import { ArrowRight, Layers3 } from "lucide-react";
import type { WorkspaceState } from "../shared/types";

export function date(value: string) {
  return new Date(value).toLocaleString([], {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
export function safeUrl(value: string | null) {
  if (!value) return null;
  const url = URL.parse(value);
  return url && (url.protocol === "http:" || url.protocol === "https:") ? url.href : null;
}
export function color(status: string) {
  return ["confirmed", "succeeded", "complete"].includes(status)
    ? "positive"
    : ["failed", "crashed"].includes(status)
      ? "negative"
      : ["uncertain", "partial", "pending", "waiting", "unknown"].includes(status)
        ? "warning"
        : "neutral";
}

export function Empty({
  icon: Icon,
  title,
  children,
  onBrowse,
}: {
  icon: typeof Layers3;
  title: string;
  children: string;
  onBrowse: () => void;
}) {
  return (
    <div className="library-empty">
      <Icon size={34} strokeWidth={1.4} />
      <h2>{title}</h2>
      <p>{children}</p>
      <button className="button secondary" onClick={onBrowse}>
        Open browser workspace <ArrowRight size={14} />
      </button>
    </div>
  );
}

export function profileName(state: WorkspaceState, id: string | null) {
  return (
    state.profiles.find((item) => item.id === id)?.name || (id ? "Deleted profile" : "Workspace")
  );
}

export function ProfileStatusBadge({
  state,
  profileId,
}: {
  state: WorkspaceState;
  profileId: string | null | undefined;
}) {
  if (!profileId) return null;
  const profile = state.profiles.find((item) => item.id === profileId);
  if (!profile) return <span className="status-chip">Deleted profile</span>;
  if (profile.trashedAt) return <span className="status-chip warning">In Trash</span>;
  return null;
}
