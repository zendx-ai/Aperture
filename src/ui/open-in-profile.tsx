import { useState } from "react";
import { ExternalLink, Copy } from "lucide-react";
import { useClient } from "./client";
import { ApiError } from "./request";

type OpenState =
  | { kind: "idle" }
  | { kind: "pending" }
  | { kind: "stopped"; message: string }
  | { kind: "error"; message: string }
  | { kind: "opened"; message: string };

export function OpenInProfile({ profileId, url }: { profileId: string; url: string }) {
  const { execute, pendingTarget } = useClient();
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
  const busy = state.kind === "pending" || pendingTarget({ profileId });
  async function open() {
    setState({ kind: "pending" });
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
    setState({ kind: "pending" });
    const result = await execute(
      { type: "session.start", profileId },
      { onError: (message) => setState({ kind: "error", message }) },
    );
    if (result) await open();
  }
  return (
    <div data-open-in-profile="true">
      <div className="button-row">
        <button
          className="button small primary"
          disabled={busy || !copyURL}
          onClick={() => void open()}
        >
          <ExternalLink size={12} />
          {state.kind === "pending" ? "Opening…" : "Open in profile"}
        </button>
        <button
          className="button small secondary"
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
      {state.kind === "stopped" && (
        <div className="inline-confirmation">
          <span>This profile is stopped.</span>
          <button className="button small primary" disabled={busy} onClick={() => void start()}>
            Start
          </button>
        </div>
      )}
      {(state.kind === "error" || state.kind === "opened") && (
        <small role="status">{state.message}</small>
      )}
      {copyStatus && <small role="status">{copyStatus}</small>}
    </div>
  );
}
