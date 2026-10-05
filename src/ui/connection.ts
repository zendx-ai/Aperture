import { useCallback, useEffect, useState } from "react";
import type { ConnectionInfo } from "../shared/connection.types";
import type { Notify } from "./client";
import { errorMessage } from "./common";
import { requestJson } from "./request";

export function useConnectionInfo() {
  const [connection, setConnection] = useState<ConnectionInfo | null>(null);
  const [connectionError, setConnectionError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setConnectionError("");
    requestJson<ConnectionInfo>(
      "/api/connection",
      { cache: "default", signal: controller.signal },
      {
        fallback: "Connection instructions are unavailable.",
      },
    )
      .then(setConnection)
      .catch((error) => {
        if (!controller.signal.aborted)
          setConnectionError(errorMessage(error, "Could not load connection instructions."));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [revision]);

  const reload = useCallback(() => setRevision((value) => value + 1), []);
  return { connection, connectionError, loading, reload };
}

export async function copyConnectionText(text: string, label: string, notify: Notify) {
  try {
    await navigator.clipboard.writeText(text);
    notify(`${label} copied.`);
  } catch {
    notify("Clipboard access was denied. Select and copy the displayed text instead.", "error");
  }
}
