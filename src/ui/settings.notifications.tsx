import { useEffect, useState } from "react";

declare global {
  interface Window {
    apertureNotifications?: { status: () => Promise<unknown>; request: () => Promise<unknown> };
  }
}

type Permission = { state: "allowed" | "not_allowed" | "unavailable"; message?: string };
function permission(value: unknown): Permission {
  if (!value || typeof value !== "object" || !("state" in value))
    throw new Error("Notification permission could not be read.");
  const state = value.state;
  if (state !== "allowed" && state !== "not_allowed" && state !== "unavailable")
    throw new Error("Notification permission could not be read.");
  return {
    state,
    message: "message" in value && typeof value.message === "string" ? value.message : undefined,
  };
}

export function NotificationSettings() {
  const [current, setCurrent] = useState<Permission>({ state: "unavailable" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function read(request: boolean) {
    const bridge = window.apertureNotifications;
    if (!bridge) return;
    setBusy(true);
    setError("");
    try {
      setCurrent(permission(await (request ? bridge.request() : bridge.status())));
    } catch {
      setError("Notifications could not be updated. Try again.");
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void read(false);
  }, []);
  return (
    <section className="settings-section">
      <div className="settings-description">
        <h2>Attention notifications</h2>
        <p>
          Packaged macOS builds notify you when new items need attention and Aperture is unfocused.
        </p>
      </div>
      <div className="settings-controls">
        <p role="status">
          {current.state === "allowed"
            ? "Notifications are allowed."
            : current.state === "not_allowed"
              ? "Notifications are not authorized. If permission was denied, enable Aperture in macOS notification settings."
              : current.message ||
                "Notifications are unavailable. Open the packaged Aperture app to enable them."}
        </p>
        <div className="button-row">
          {current.state === "not_allowed" && (
            <button className="button primary" disabled={busy} onClick={() => void read(true)}>
              {busy ? "Checking permission…" : "Turn on notifications"}
            </button>
          )}
          {window.apertureNotifications && (
            <button className="text-button" disabled={busy} onClick={() => void read(false)}>
              Refresh permission
            </button>
          )}
        </div>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </section>
  );
}
