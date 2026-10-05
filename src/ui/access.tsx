import type { TokenScope, TokenMetadata, CreatedToken } from "../shared/connection.types";
import { download, errorMessage } from "./common";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Copy, Download, KeyRound, RotateCw, ShieldCheck, X } from "lucide-react";
import type { Notify } from "./client";
import { postJson, requestJson } from "./request";
import "./access.css";

const scopeDescriptions: Record<TokenScope, string> = {
  read: "View workspace state, observations and results.",
  run: "Control browser sessions and execute saved tasks.",
  admin:
    "Manage profiles, task definitions and workspace data. Human-only decisions stay in the app.",
};
const dateLabel = (value?: string) => (value ? new Date(value).toLocaleString() : "Not used yet");

export function AccessTokens({ notify, onChange }: { notify: Notify; onChange: () => void }) {
  const [tokens, setTokens] = useState<TokenMetadata[]>([]);
  const [loading, setLoading] = useState(true);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [scope, setScope] = useState<TokenScope>("run");
  const [fresh, setFresh] = useState<CreatedToken | null>(null);
  const [revealed, setRevealed] = useState(false);
  const [confirmation, setConfirmation] = useState<{
    token: TokenMetadata;
    action: "rotate" | "revoke";
  } | null>(null);

  const load = useCallback(async (signal?: AbortSignal) => {
    const data = await requestJson<{ tokens: TokenMetadata[] }>("/api/connection/tokens", {
      signal,
    });
    setTokens(data.tokens);
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal)
      .catch((cause) => {
        if (!controller.signal.aborted)
          setError(errorMessage(cause, "Agent access could not be loaded."));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [load]);

  async function create(event: FormEvent) {
    event.preventDefault();
    setError("");
    setPending(true);
    try {
      const result = await postJson<CreatedToken>("/api/connection/tokens", { name, scope });
      setFresh(result);
      setRevealed(false);
      setName("");
      await load();
      onChange();
    } catch (cause) {
      setError(errorMessage(cause, "The token could not be created."));
    } finally {
      setPending(false);
    }
  }

  async function change() {
    if (!confirmation) return;
    setError("");
    setPending(true);
    try {
      const result = await postJson<CreatedToken | { ok: boolean }>(
        `/api/connection/tokens/${encodeURIComponent(confirmation.token.id)}/${confirmation.action}`,
        {},
      );
      if ("token" in result) {
        setFresh(result);
        setRevealed(false);
      } else if (fresh?.metadata.id === confirmation.token.id) setFresh(null);
      setConfirmation(null);
      await load();
      onChange();
    } catch (cause) {
      // Revocation persists before draining work. An error can therefore mean
      // the old credential is already invalid; refresh its authoritative state.
      if (fresh?.metadata.id === confirmation.token.id) setFresh(null);
      setError(errorMessage(cause, "Agent access could not be changed."));
      try {
        await load();
        onChange();
      } catch {
        setError(
          "The change could not be confirmed. Reload this view before using the connection.",
        );
      }
    } finally {
      setPending(false);
    }
  }

  async function copyFresh() {
    if (!fresh) return;
    try {
      await navigator.clipboard.writeText(fresh.token);
      notify("New API token copied.");
    } catch {
      setRevealed(true);
      setError("Clipboard access was denied. Select and copy the displayed token.");
    }
  }

  return (
    <section className="settings-section access-section" aria-labelledby="agent-access-title">
      <div className="settings-description">
        <h3 id="agent-access-title">Agent access</h3>
        <p>
          Give each connection a named token with the access it needs. Replace or revoke it here.
        </p>
      </div>
      <div className="settings-controls">
        {loading ? (
          <div
            className="skeleton loading-line"
            aria-label="Loading agent access"
            aria-busy="true"
          />
        ) : (
          <div className="access-token-list">
            {tokens.map((token) => (
              <article className="access-token" key={token.id}>
                <div className="access-token-details">
                  <strong>{token.name}</strong>
                  <span className="field-help">
                    {token.scope} · {token.revokedAt ? "Revoked" : "Active"}
                    {token.default ? " · default local connection" : ""}
                  </span>
                  <span className="field-help">Last used: {dateLabel(token.lastUsedAt)}</span>
                </div>
                <div className="access-token-actions">
                  <button
                    className="button small secondary"
                    disabled={pending}
                    onClick={() => setConfirmation({ token, action: "rotate" })}
                    aria-label={`Replace token for ${token.name}`}
                  >
                    <RotateCw size={13} /> Replace
                  </button>
                  {!token.revokedAt && (
                    <button
                      className="button small secondary"
                      disabled={pending}
                      onClick={() => setConfirmation({ token, action: "revoke" })}
                      aria-label={`Revoke token for ${token.name}`}
                    >
                      Revoke
                    </button>
                  )}
                </div>
              </article>
            ))}
            {tokens.length === 0 && !error && (
              <p className="field-help">Create a token to connect an agent.</p>
            )}
          </div>
        )}
        {confirmation && (
          <div className="access-confirmation" role="group" aria-label="Confirm access change">
            <strong>
              {confirmation.action === "rotate" ? "Replace" : "Revoke"} access for{" "}
              {confirmation.token.name}?
            </strong>
            <p>
              The old token will stop working and its mediated input will be interrupted. Actions
              already performed remain in the operation history.
            </p>
            <div className="access-token-actions">
              <button
                className="button secondary"
                disabled={pending}
                onClick={() => setConfirmation(null)}
              >
                Keep access
              </button>
              <button className="button danger" disabled={pending} onClick={() => void change()}>
                {pending
                  ? "Updating…"
                  : confirmation.action === "rotate"
                    ? "Replace token"
                    : "Revoke token"}
              </button>
            </div>
          </div>
        )}
        <form className="access-create" onSubmit={(event) => void create(event)}>
          <label className="field">
            Connection name
            <input
              value={name}
              required
              maxLength={100}
              onChange={(event) => setName(event.target.value)}
              placeholder="Research agent"
            />
          </label>
          <label className="field">
            Access level
            <select value={scope} onChange={(event) => setScope(event.target.value as TokenScope)}>
              <option value="read">Read</option>
              <option value="run">Run</option>
              <option value="admin">Admin</option>
            </select>
          </label>
          <p className="field-help access-scope-help">{scopeDescriptions[scope]}</p>
          <button className="button secondary" disabled={pending || !name.trim()}>
            <KeyRound size={14} /> {pending ? "Creating…" : "Create token"}
          </button>
        </form>
        {fresh && (
          <div className="access-fresh">
            <div className="section-heading">
              <strong>New token for {fresh.metadata.name}</strong>
              <button
                className="icon-button"
                aria-label="Dismiss new token"
                onClick={() => setFresh(null)}
              >
                <X size={15} />
              </button>
            </div>
            <p className="field-help">
              Copy this token into the connection before closing this view.
            </p>
            <label className="field">
              New API token
              <input
                type={revealed ? "text" : "password"}
                value={fresh.token}
                readOnly
                autoComplete="off"
                spellCheck={false}
              />
            </label>
            <div className="access-token-actions">
              <button className="button small secondary" onClick={() => void copyFresh()}>
                <Copy size={13} /> Copy token
              </button>
              <button
                className="button small secondary"
                onClick={() => setRevealed((value) => !value)}
              >
                {revealed ? "Hide token" : "Show token"}
              </button>
            </div>
          </div>
        )}
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </section>
  );
}

export function Diagnostics({ notify }: { notify: Notify }) {
  const [preview, setPreview] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  async function inspect() {
    setPending(true);
    setError("");
    try {
      const value = await requestJson<unknown>("/api/diagnostics/preview");
      setPreview(JSON.stringify(value, null, 2));
    } catch (cause) {
      setError(errorMessage(cause, "Diagnostics could not be prepared."));
    } finally {
      setPending(false);
    }
  }

  return (
    <section className="settings-section diagnostics-section" aria-labelledby="diagnostics-title">
      <div className="settings-description">
        <h3 id="diagnostics-title">Support diagnostics</h3>
        <p>Review environment, version and workspace counts before exporting a support file.</p>
      </div>
      <div className="settings-controls">
        <p className="field-help">
          Page content, captured records, cookies, credentials and private paths are excluded.
        </p>
        <div className="access-token-actions">
          <button className="button secondary" disabled={pending} onClick={() => void inspect()}>
            <ShieldCheck size={15} />{" "}
            {pending ? "Preparing…" : preview ? "Refresh preview" : "Preview diagnostics"}
          </button>
          {preview && (
            <button
              className="button secondary"
              disabled={pending}
              onClick={() => {
                setPending(true);
                setError("");
                try {
                  // Save the exact reviewed snapshot. A second API request could return
                  // different counts and a newer timestamp than the operator inspected.
                  const blob = new Blob([`${preview}\n`], { type: "application/json" });
                  download(blob, "aperture-diagnostics.json");
                  notify(
                    "Diagnostics download requested. Choose a location to save the reviewed file.",
                  );
                } catch (cause) {
                  setError(errorMessage(cause, "Diagnostics could not be exported."));
                } finally {
                  setPending(false);
                }
              }}
            >
              <Download size={15} /> Export diagnostics
            </button>
          )}
        </div>
        {preview && (
          <pre className="diagnostics-preview" tabIndex={0} aria-label="Diagnostics preview">
            {preview}
          </pre>
        )}
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </section>
  );
}
