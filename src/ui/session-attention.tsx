import { PendingLabel } from "./pending-label";
import { useState } from "react";
import type { Session, WorkspaceState } from "../shared/types";
import { useClient } from "./client";

export function SessionAttention({ session, state }: { session: Session; state: WorkspaceState }) {
  const { execute, pendingTarget } = useClient();
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const run = state.runs.find(
    (item) => item.sessionId === session.id && item.status === "waiting-human",
  );
  const busy = pendingTarget({ sessionId: session.id, runId: run?.id });
  return (
    <div className="attention-banner session-attention">
      <span>{run?.attention?.message ?? session.attentionReason}</span>
      {run && (
        <label className="field">
          Run recovery note
          <input
            value={note}
            onChange={(event) => setNote(event.target.value)}
            placeholder="What changed, for example: signed in"
            required
            disabled={busy}
          />
        </label>
      )}
      <div className="button-row">
        {run && session.control !== "human" && (
          <button
            className="text-button"
            disabled={busy}
            onClick={() => void execute({ type: "session.takeover", sessionId: session.id })}
          >
            <PendingLabel target={{ sessionId: session.id, runId: run?.id }}>
              Take control
            </PendingLabel>
          </button>
        )}
        <button
          className="text-button"
          disabled={busy || (!!run && !note.trim())}
          onClick={async () => {
            setError("");
            const result = await execute(
              run
                ? {
                    type: "run.resume",
                    runId: run.id,
                    input: {
                      expectedEpoch: run.epoch,
                      attentionId: run.attention?.id,
                      note: note.trim(),
                    },
                  }
                : { type: "session.resume", sessionId: session.id },
              { onError: setError },
            );
            if (result) setNote("");
          }}
        >
          <PendingLabel target={{ sessionId: session.id, runId: run?.id }}>
            {run ? "Resume run" : "Resume session"}
          </PendingLabel>
        </button>
      </div>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
