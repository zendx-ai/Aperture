import type { TokenScope, TokenMetadata, CreatedToken } from "../shared/connection.types";
import { download, errorMessage } from "./common";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Copy, Download, KeyRound, RotateCw, ShieldCheck, X } from "lucide-react";
import type { Notify } from "./client";
import { postJson, requestJson } from "./request";
import "./access.css";

const scopeDescriptions: Record<TokenScope, string> = {
  read: "View workspace state, observations and results.",
  run: "Includes Read. Control browser sessions and execute saved Tasks.",
  admin:
    "Includes Run. Manage profiles, Task definitions and workspace data. Human-only decisions stay in the app.",
};
const dateLabel = (value?: string) => (value ? new Date(value).toLocaleString() : "Not used yet");

export function AccessScopeGuide({ id }: { id: string }) {
  return (
    <dl id={id} className="field-help access-scope-guide">
      {Object.entries(scopeDescriptions).map(([scope, description]) => (
        <div key={scope}>
          <dt>{scope}</dt>
          <dd>{description}</dd>
        </div>
      ))}
    </dl>
  );
}

export function AccessTokens({
  notify,
  onChange,
  refreshKey = 0,
}: {
  notify: Notify;
  onChange: () => void;
  refreshKey?: number;
}) {
  const [tokens, setTokens] = useState<TokenMetadata[]>([]);
  const [loading, setLoading] = useState(true);
  const [pending, setPending] = useState<ReadonlySet<string>>(new Set());
  function markPending(id: string, active: boolean) {
    setPending((current) => {
      const next = new Set(current);
      if (active) next.add(id);
      else next.delete(id);
      return next;
    });
  }
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [scope, setScope] = useState<TokenScope>("run");
  const [fresh, setFresh] = useState<ReadonlyMap<string, CreatedToken>>(new Map());
  function saveToken(token: CreatedToken) {
    setFresh((current) => new Map(current).set(token.metadata.id, token));
  }
  function dismissToken(id: string) {
    setFresh((current) => {
      const next = new Map(current);
      next.delete(id);
      return next;
    });
  }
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
  }, [load, refreshKey]);

  async function create(event: FormEvent) {
    event.preventDefault();
    setError("");
    markPending("create", true);
    try {
      const result = await postJson<CreatedToken>("/api/connection/tokens", { name, scope });
      saveToken(result);
      setName("");
      await load();
      onChange();
    } catch (cause) {
      setError(errorMessage(cause, "The token could not be created."));
    } finally {
      markPending("create", false);
    }
  }

  async function change() {
    if (!confirmation) return;
    setError("");
    const target = confirmation;
    markPending(target.token.id, true);
    try {
      const result = await postJson<CreatedToken | { ok: boolean }>(
        `/api/connection/tokens/${encodeURIComponent(target.token.id)}/${target.action}`,
        {},
      );
      if ("token" in result) {
        if (result.metadata.clientId) {
          dismissToken(result.metadata.id);
          notify("Client token file replaced. Reconnect your client to restore control.");
        } else saveToken(result);
      } else dismissToken(target.token.id);
      setConfirmation((current) => (current === target ? null : current));
      await load();
      onChange();
    } catch (cause) {
      // Revocation persists before draining work. An error can therefore mean
      // the old credential is already invalid; refresh its authoritative state.
      dismissToken(target.token.id);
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
      markPending(target.token.id, false);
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
                    {token.clientId ? " · private client token file" : ""}
                  </span>
                  <span className="field-help">Last used: {dateLabel(token.lastUsedAt)}</span>
                </div>
                <div className="access-token-actions">
                  <button
                    className="button small secondary"
                    disabled={pending.has(token.id)}
                    onClick={() => setConfirmation({ token, action: "rotate" })}
                    aria-label={`Replace token for ${token.name}`}
                  >
                    <RotateCw size={13} /> Replace
                  </button>
                  {!token.revokedAt && (
                    <button
                      className="button small secondary"
                      disabled={pending.has(token.id)}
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
                disabled={pending.has(confirmation.token.id)}
                onClick={() => setConfirmation(null)}
              >
                Keep access
              </button>
              <button
                className="button danger"
                disabled={pending.has(confirmation.token.id)}
                onClick={() => void change()}
              >
                {pending.has(confirmation.token.id)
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
            <select
              aria-describedby="agent-access-scope"
              value={scope}
              onChange={(event) => setScope(event.target.value as TokenScope)}
            >
              <option value="read">Read</option>
              <option value="run">Run</option>
              <option value="admin">Admin</option>
            </select>
          </label>
          <p id="agent-access-scope" className="field-help access-scope-help">
            {scopeDescriptions[scope]}
          </p>
          <button className="button secondary" disabled={pending.has("create") || !name.trim()}>
            <KeyRound size={14} /> {pending.has("create") ? "Creating…" : "Create token"}
          </button>
        </form>
        {[...fresh.values()].map((token) => (
          <NewToken
            key={token.metadata.id}
            token={token}
            notify={notify}
            onDismiss={() => dismissToken(token.metadata.id)}
          />
        ))}
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
      </div>
    </section>
  );
}

function NewToken({
  token,
  notify,
  onDismiss,
}: {
  token: CreatedToken;
  notify: Notify;
  onDismiss: () => void;
}) {
  const [revealed, setRevealed] = useState(false);
  const [error, setError] = useState("");
  async function copyFresh() {
    try {
      await navigator.clipboard.writeText(token.token);
      notify("New API token copied.");
    } catch {
      setRevealed(true);
      setError("Clipboard access was denied. Select and copy the displayed token.");
    }
  }
  return (
    <div className="access-fresh">
      <div className="section-heading">
        <strong>New token for {token.metadata.name}</strong>
        <button className="icon-button" aria-label="Dismiss new token" onClick={onDismiss}>
          <X size={15} />
        </button>
      </div>
      <p className="field-help">Copy this token into the connection before closing this view.</p>
      <label className="field">
        New API token
        <input
          type={revealed ? "text" : "password"}
          value={token.token}
          readOnly
          autoComplete="off"
          spellCheck={false}
        />
      </label>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="access-token-actions">
        <button className="button small secondary" onClick={() => void copyFresh()}>
          <Copy size={13} /> Copy token
        </button>
        <button className="button small secondary" onClick={() => setRevealed((value) => !value)}>
          {revealed ? "Hide token" : "Show token"}
        </button>
      </div>
    </div>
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
