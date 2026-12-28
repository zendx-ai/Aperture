import { useState } from "react";
import { ExternalLink, Copy } from "lucide-react";
import { useClient, type Execute } from "./client";
import { ApiError } from "./request";

type OpenState =
  | { kind: "idle" }
  | { kind: "starting" | "opening" }
  | { kind: "stopped"; message: string }
  | { kind: "error"; message: string }
  | { kind: "opened"; message: string };

export function OpenInProfile({ profileId, url }: { profileId: string; url: string }) {
  const { execute, pendingTarget } = useClient();
  return (
    <ProfileLink
      profileId={profileId}
      url={url}
      execute={execute}
      pending={pendingTarget({ profileId })}
    />
  );
}

// Large result tables can subscribe to the shared client once, at the table.
export function ProfileLink({
  profileId,
  url,
  execute,
  pending,
}: {
  profileId: string | null;
  url: string;
  execute: Execute;
  pending: boolean;
}) {
  const [state, setState] = useState<OpenState>({ kind: "idle" });
  const [copyStatus, setCopyStatus] = useState("");
  let copyURL = url;
  try {
    const parsed = new URL(url);
    parsed.username = "";
    parsed.password = "";
    copyURL = parsed.href;
  } catch {
    copyURL = "";
  }
  const starting = state.kind === "starting";
  const busy = starting || state.kind === "opening" || pending;
  async function open() {
    if (!profileId) return;
    setState({ kind: "opening" });
    const result = await execute(
      { type: "profile.open", profileId, url },
      {
        onError: (message, error) =>
          setState({
            kind:
              error instanceof ApiError && error.code === "profile_stopped" ? "stopped" : "error",
            message,
          }),
      },
    );
    if (result) setState({ kind: "opened", message: "Link opened in this profile." });
  }
  async function start() {
    if (!profileId) return;
    setState({ kind: "starting" });
    const result = await execute(
      { type: "session.start", profileId },
      { onError: (message) => setState({ kind: "error", message }) },
    );
    if (result) await open();
  }
  return (
    <div data-open-in-profile="true">
      <div className="button-row">
        {profileId && (
          <button
            className="button small secondary"
            disabled={busy || !copyURL}
            onClick={() => void open()}
          >
            <ExternalLink size={12} />
            {starting
              ? "Starting browser…"
              : state.kind === "opening"
                ? "Opening…"
                : "Open in profile"}
          </button>
        )}
        <button
          className="button small quiet"
          disabled={!copyURL}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(copyURL);
              setCopyStatus("Link copied.");
            } catch {
              setCopyStatus(`Copy this link: ${copyURL}`);
            }
          }}
        >
          <Copy size={12} /> Copy link
        </button>
      </div>
      {profileId && state.kind === "stopped" && (
        <div className="inline-confirmation">
          <span>This profile is stopped.</span>
          <button className="button small primary" disabled={busy} onClick={() => void start()}>
            Start
          </button>
        </div>
      )}
      {profileId && (state.kind === "error" || state.kind === "opened") && (
        <small role="status">{state.message}</small>
      )}
      {copyStatus && <small role="status">{copyStatus}</small>}
    </div>
  );
}
