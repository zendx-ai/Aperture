import { useState } from "react";
import { useClient } from "./client";
import type { Dialog } from "../shared/types";

export function SessionDialog({ sessionId, dialog }: { sessionId: string; dialog: Dialog }) {
  return <DialogForm key={dialog.dialogId} sessionId={sessionId} dialog={dialog} />;
}

function DialogForm({ sessionId, dialog }: { sessionId: string; dialog: Dialog }) {
  const { execute, pendingTarget } = useClient();
  const [prompt, setPrompt] = useState(dialog.defaultPrompt ?? "");
  const [error, setError] = useState("");
  const busy = pendingTarget({ sessionId });
  const answer = (accept: boolean) => {
    setError("");
    void execute(
      {
        type: "session.dialog",
        sessionId,
        dialogId: dialog.dialogId,
        accept,
        ...(dialog.type === "prompt" && accept ? { promptText: prompt } : {}),
      },
      { onError: setError },
    );
  };
  return (
    <section className="attention-banner session-attention" aria-label="Browser dialog">
      <strong>Browser {dialog.type}</strong>
      <p>{dialog.message}</p>
      {dialog.type === "prompt" && (
        <label className="field">
          Prompt response
          <input
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            maxLength={16000}
            disabled={busy}
          />
        </label>
      )}
      <div className="button-row">
        <button className="button small primary" onClick={() => answer(true)} disabled={busy}>
          Accept
        </button>
        <button className="button small" onClick={() => answer(false)} disabled={busy}>
          Dismiss
        </button>
      </div>
      <span>Answering closes the dialog. Resume control separately after checking the page.</span>
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
