import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import {
  CheckCircle2,
  ClipboardPaste,
  Globe2,
  LockKeyhole,
  Pencil,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  X,
} from "lucide-react";
import type {
  Blocker,
  ItemOutcome,
  Proxy,
  ProxyInput,
  RotationOutcome,
  WorkspaceState,
} from "../shared/types";
import { COMMAND_LIMITS as limits } from "../shared/limits";
import { useClient } from "./client";
import { occupied } from "./common";
import { ApiError } from "./request";
import {
  ExitComparison,
  useProxyInventory,
  type ProxySuggestions,
  suggestionsFor,
} from "./proxy-inventory";

type CredentialAction = "keep" | "replace" | "clear";
type ChangeIPAction = "keep" | "replace" | "clear";

function formatEndpoint(proxy: Proxy): string {
  const host =
    proxy.host.includes(":") && !proxy.host.startsWith("[") ? `[${proxy.host}]` : proxy.host;
  return `${proxy.scheme}://${host}:${proxy.port}`;
}

export function ProxiesPage({
  state,
  onSelectProfile,
}: {
  state: WorkspaceState;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, pendingTarget, notify } = useClient();
  const [editor, setEditor] = useState<"new" | Proxy | null>(null);
  const [pasteOpen, setPasteOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Proxy | null>(null);
  const [deleteError, setDeleteError] = useState<{ message: string; blockers: Blocker[] } | null>(
    null,
  );
  const [rotateMethods, setRotateMethods] = useState<Record<string, "GET" | "POST">>({});
  const [rotateStatus, setRotateStatus] = useState<
    Record<string, { rotation?: RotationOutcome; error?: string; blockers?: Blocker[] }>
  >({});
  const [suggestionsByProxy, setSuggestionsByProxy] = useState<Record<string, ProxySuggestions>>(
    {},
  );
  const inventory = useProxyInventory(state.proxies, state.proxyCount);
  const { proxies } = inventory;
  const trashedCountMap = new Map<string, number>();
  const profilesByProxy = new Map<string, WorkspaceState["profiles"]>();
  for (const profile of state.profiles) {
    if (!profile.proxyId) continue;
    if (profile.trashedAt) {
      trashedCountMap.set(profile.proxyId, (trashedCountMap.get(profile.proxyId) ?? 0) + 1);
      continue;
    }
    const list = profilesByProxy.get(profile.proxyId) ?? [];
    list.push(profile);
    profilesByProxy.set(profile.proxyId, list);
  }

  async function runCheck(proxy: Proxy) {
    const res = await execute({ type: "proxy.check", proxyId: proxy.id });
    if (!res) return;
    const check = res.data.proxy?.lastCheck;
    if (!check || check.error || !check.exitIp) {
      notify(check?.error || "The proxy check returned no address.", "error");
    } else {
      notify("Proxy check completed.");
    }
    setSuggestionsByProxy((cur) => ({
      ...cur,
      [proxy.id]: { proxy: res.data.proxy, suggestions: res.data.suggestions },
    }));
  }

  async function runRotate(proxy: Proxy) {
    const method = rotateMethods[proxy.id] ?? "GET";
    setRotateStatus((cur) => ({ ...cur, [proxy.id]: {} }));
    const res = await execute(
      { type: "proxy.rotate", proxyId: proxy.id, input: { method } },
      {
        success: "Proxy IP rotation finished.",
        onError: (message, err) => {
          const blockers = err instanceof ApiError && err.blockers ? err.blockers : [];
          setRotateStatus((cur) => ({ ...cur, [proxy.id]: { error: message, blockers } }));
        },
      },
    );
    if (res) {
      setRotateStatus((cur) => ({
        ...cur,
        [proxy.id]: { rotation: res.data.rotation },
      }));
      if (res.data.suggestions) {
        setSuggestionsByProxy((cur) => ({
          ...cur,
          [proxy.id]: { proxy: res.data.proxy, suggestions: res.data.suggestions },
        }));
      }
    }
  }

  async function acceptCountry(proxy: Proxy) {
    const country = proxy.lastCheck?.country;
    if (!country) return;
    await execute(
      {
        type: "proxy.acceptCountry",
        proxyId: proxy.id,
        input: { revision: proxy.revision, country },
      },
      { success: `Accepted exit country ${country} for revision ${proxy.revision}.` },
    );
  }

  async function stopProxySessions(proxyId: string) {
    const active = state.sessions.filter((s) => s.proxyId === proxyId && occupied(s));
    for (const s of active) {
      await execute({ type: "session.stop", sessionId: s.id });
    }
  }

  async function confirmDelete(proxy: Proxy) {
    setDeleteError(null);
    const res = await execute(
      { type: "proxy.delete", proxyId: proxy.id },
      {
        success: "Proxy deleted.",
        onError: (message, err) => {
          const blockers = err instanceof ApiError && err.blockers ? err.blockers : [];
          setDeleteError({ message, blockers });
        },
      },
    );
    if (res) {
      setDeleteTarget(null);
    }
  }

  return (
    <div className="library-page">
      <div className="checkpoint-intro">
        <div>
          <h2>Saved proxies</h2>
          <p>
            Assign a saved proxy to one or more profiles. Credentials and rotation links are sealed
            on save and never displayed afterward.
          </p>
        </div>
        <div className="button-row">
          <button
            type="button"
            className="button secondary"
            data-view-action="Import proxies"
            onClick={() => setPasteOpen(true)}
            data-testid="paste-proxies-button"
          >
            <ClipboardPaste size={15} />
            Bulk paste
          </button>
          <button
            type="button"
            className="button primary"
            data-view-action="Add proxy"
            onClick={() => setEditor("new")}
            data-testid="add-proxy-button"
          >
            <Plus size={15} />
            Add proxy
          </button>
        </div>
      </div>

      {(inventory.truncated || inventory.loading) && (
        <div className="inline-confirmation" role="status">
          <span>
            {inventory.loading
              ? "Refreshing saved connections…"
              : `Showing the newest ${state.proxies.length} of ${state.proxyCount} proxies.`}
          </span>
          <button
            type="button"
            className="button secondary"
            disabled={inventory.loading}
            onClick={inventory.loadAll}
          >
            {inventory.loading ? "Loading…" : "Load all proxies"}
          </button>
        </div>
      )}

      {inventory.error && (
        <div className="inline-error" role="alert">
          {inventory.error} Showing only the newest connections.{" "}
          <button
            className="text-button"
            type="button"
            disabled={inventory.loading}
            onClick={inventory.retry}
          >
            Retry loading
          </button>
        </div>
      )}
      {!proxies.length ? (
        <div className="compact-empty">
          <Globe2 size={26} />
          <p>No saved proxies</p>
          <span>
            Add an HTTP, HTTPS or SOCKS5 proxy. In a profile, choose Proxy &amp; IP to assign it or
            require a fixed exit IP.
          </span>
        </div>
      ) : (
        <div className="proxy-list" data-testid="proxy-list">
          {proxies.map((proxy) => {
            const assigned = profilesByProxy.get(proxy.id) ?? [];
            const trashedCount = trashedCountMap.get(proxy.id) ?? 0;
            const totalUsed = assigned.length + trashedCount;
            const activeUsing = state.sessions.some((s) => s.proxyId === proxy.id && occupied(s));
            const isDeleting = deleteTarget?.id === proxy.id;
            const rotState = rotateStatus[proxy.id];
            const suggestion = suggestionsFor(proxy, suggestionsByProxy[proxy.id]);
            const canAcceptCountry =
              !!proxy.lastCheck &&
              proxy.lastCheck.revision === proxy.revision &&
              !!proxy.lastCheck.country &&
              proxy.acceptedProxyCountry?.revision !== proxy.revision;
            const accepted =
              proxy.acceptedProxyCountry && proxy.acceptedProxyCountry.revision === proxy.revision;
            return (
              <section
                key={proxy.id}
                className="section-panel proxy-card"
                data-menu-scope={proxy.name}
                data-copy-id={proxy.id}
                data-testid={`proxy-card-${proxy.id}`}
              >
                <div className="section-heading">
                  <div>
                    <h3>{proxy.name}</h3>
                    <div className="mono">{formatEndpoint(proxy)}</div>
                  </div>
                  <div className="button-row">
                    <span className="badge neutral">Rev {proxy.revision}</span>
                    {proxy.hasPassword || proxy.hasUsername ? (
                      <span className="badge positive">
                        <LockKeyhole size={12} /> Authenticated
                      </span>
                    ) : (
                      <span className="badge neutral">No credentials</span>
                    )}
                    {proxy.changeIpUrlSet && (
                      <span className="badge neutral">Rotation URL set</span>
                    )}
                    {accepted && (
                      <span className="badge positive">
                        <ShieldCheck size={12} /> Strict country{" "}
                        {proxy.acceptedProxyCountry?.country}
                      </span>
                    )}
                    {proxy.legacy && <span className="badge warning">Migrated legacy</span>}
                    {activeUsing && <span className="badge positive">In use</span>}
                  </div>
                </div>

                <dl className="detail-list">
                  <div className="detail-row">
                    <dt>Usage</dt>
                    <dd>
                      Used by {totalUsed} {totalUsed === 1 ? "profile" : "profiles"}
                      {trashedCount > 0 ? ` (${trashedCount} in Trash)` : ""}
                      {assigned.length > 0 && (
                        <div className="tag-list">
                          {assigned.map((p) => (
                            <button
                              key={p.id}
                              type="button"
                              className="button secondary small proxy-profile-link"
                              onClick={() => onSelectProfile(p.id)}
                            >
                              {p.name}
                              {p.expectedProxyIp && (
                                <span className="proxy-expected">
                                  Expected {p.expectedProxyIp} ·{" "}
                                  <ExitComparison proxy={proxy} expected={p.expectedProxyIp} />
                                </span>
                              )}
                            </button>
                          ))}
                        </div>
                      )}
                    </dd>
                  </div>
                  {proxy.tags.length > 0 && (
                    <div className="detail-row">
                      <dt>Tags</dt>
                      <dd>{proxy.tags.join(", ")}</dd>
                    </div>
                  )}
                  <div className="detail-row">
                    <dt>Last check</dt>
                    <dd>
                      {proxy.lastCheck ? (
                        proxy.lastCheck.error ? (
                          <span className="error-text">
                            Check failed · {proxy.lastCheck.error}{" "}
                            <small>{new Date(proxy.lastCheck.checkedAt).toLocaleString()}</small>
                          </span>
                        ) : (
                          <div>
                            <span>
                              {proxy.lastCheck.exitIp || "Unknown IP"}
                              {proxy.lastCheck.country
                                ? ` · ${proxy.lastCheck.country}`
                                : " · Country unknown"}{" "}
                              · {proxy.lastCheck.latencyMs} ms
                              <small>
                                {new Date(proxy.lastCheck.checkedAt).toLocaleString()} · One
                                observed request
                              </small>
                            </span>
                            {suggestion && (
                              <div>
                                <small>
                                  Suggested timezone:{" "}
                                  {suggestion.timezones.length === 1
                                    ? suggestion.timezones[0]
                                    : `${suggestion.timezones.length} regions`}
                                  {suggestion.locale ? ` · Locale: ${suggestion.locale}` : ""}
                                </small>
                              </div>
                            )}
                          </div>
                        )
                      ) : (
                        "Not checked on this revision"
                      )}
                    </dd>
                  </div>
                </dl>

                {rotState?.rotation && (
                  <div
                    className={`engine-note ${rotState.rotation.error ? "warning" : ""}`}
                    role="status"
                  >
                    <p>
                      Rotation ({rotState.rotation.method}):{" "}
                      {rotState.rotation.error
                        ? rotState.rotation.error
                        : `HTTP ${rotState.rotation.statusCode || 200}`}
                      {rotState.rotation.historicalCheckUnavailable &&
                        " · Original route check unavailable"}
                      {rotState.rotation.routesMarkedStale > 0
                        ? ` · Marked ${rotState.rotation.routesMarkedStale} route(s) stale`
                        : ""}
                    </p>
                  </div>
                )}

                {rotState?.error && (
                  <div className="inline-error" role="alert">
                    <div>{rotState.error}</div>
                    {activeUsing && (
                      <button
                        type="button"
                        className="button secondary small"
                        onClick={() => void stopProxySessions(proxy.id)}
                      >
                        Stop active sessions
                      </button>
                    )}
                  </div>
                )}

                <div className="button-row">
                  <button
                    type="button"
                    className="button secondary"
                    disabled={pendingTarget({ proxyId: proxy.id })}
                    onClick={() => void runCheck(proxy)}
                    data-menu-action="Check proxy"
                  >
                    <CheckCircle2 size={14} />
                    Check proxy
                  </button>
                  {canAcceptCountry && (
                    <button
                      type="button"
                      className="button secondary"
                      disabled={pendingTarget({ proxyId: proxy.id })}
                      onClick={() => void acceptCountry(proxy)}
                    >
                      <ShieldCheck size={14} />
                      Accept country {proxy.lastCheck?.country}
                    </button>
                  )}
                  {proxy.changeIpUrlSet && (
                    <>
                      <select
                        aria-label={`Rotation method for ${proxy.name}`}
                        value={rotateMethods[proxy.id] ?? "GET"}
                        onChange={(e) =>
                          setRotateMethods((cur) => ({
                            ...cur,
                            [proxy.id]: e.target.value as "GET" | "POST",
                          }))
                        }
                      >
                        <option value="GET">GET</option>
                        <option value="POST">POST</option>
                      </select>
                      <button
                        type="button"
                        className="button secondary"
                        disabled={pendingTarget({ proxyId: proxy.id })}
                        onClick={() => void runRotate(proxy)}
                      >
                        <RefreshCw size={14} />
                        Rotate IP
                      </button>
                    </>
                  )}
                  <button
                    type="button"
                    className="button secondary"
                    onClick={() => {
                      setDeleteTarget(null);
                      setDeleteError(null);
                      setEditor(proxy);
                    }}
                    data-menu-action="Edit proxy"
                  >
                    <Pencil size={14} />
                    Edit
                  </button>
                  <button
                    type="button"
                    className="button secondary danger"
                    onClick={() => {
                      setDeleteError(null);
                      setDeleteTarget(proxy);
                    }}
                    data-menu-action="Delete proxy"
                    data-menu-danger=""
                  >
                    <Trash2 size={14} />
                    Delete
                  </button>
                </div>

                {isDeleting && (
                  <div className="inline-confirmation" role="region" aria-label="Delete proxy">
                    <div>
                      <strong>Delete proxy {proxy.name}?</strong>
                      {deleteError && (
                        <div className="inline-error" role="alert">
                          <div>{deleteError.message}</div>
                          {deleteError.blockers.length > 0 && (
                            <ul className="blocker-list">
                              {deleteError.blockers.map((b) => (
                                <li key={`${b.kind}-${b.id}`}>
                                  <ShieldAlert size={13} /> {b.kind}: {b.label || b.id} ({b.reason})
                                </li>
                              ))}
                            </ul>
                          )}
                        </div>
                      )}
                    </div>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button secondary"
                        onClick={() => {
                          setDeleteTarget(null);
                          setDeleteError(null);
                        }}
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        className="button danger"
                        disabled={pendingTarget({ proxyId: proxy.id })}
                        onClick={() => void confirmDelete(proxy)}
                      >
                        Confirm delete
                      </button>
                    </div>
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}

      {editor && (
        <ProxyEditorDialog
          key={editor === "new" ? "new" : editor.id + ":" + editor.revision}
          proxy={editor === "new" ? null : editor}
          inUse={
            editor !== "new" && state.sessions.some((s) => s.proxyId === editor.id && occupied(s))
          }
          onStopSessions={editor === "new" ? undefined : () => void stopProxySessions(editor.id)}
          onClose={() => setEditor(null)}
          onSaved={() => {
            setEditor(null);
          }}
        />
      )}

      {pasteOpen && (
        <ProxyPasteDialog onClose={() => setPasteOpen(false)} onSaved={inventory.retry} />
      )}
    </div>
  );
}

function ProxyPasteDialog({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
  const { execute } = useClient();
  const [text, setText] = useState("");
  const [duplicates, setDuplicates] = useState<"skip" | "create">("skip");
  const [outcomes, setOutcomes] = useState<ItemOutcome[] | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const lines = text
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setError("");
    if (lines.length === 0 || lines.length > 1000) {
      setError("Paste between 1 and 1,000 non-empty proxy lines.");
      return;
    }
    setSaving(true);
    try {
      const res = await execute(
        { type: "proxy.paste", input: { lines, duplicates } },
        {
          success: "Proxy paste finished.",
          onError: (msg) => setError(msg),
        },
      );
      if (res) {
        setOutcomes(res.data.pasteOutcomes ?? []);
        onSaved();
      }
    } finally {
      setSaving(false);
    }
  }

  return (
    <dialog
      open
      className="profile-dialog"
      aria-labelledby="proxy-paste-title"
      onKeyDown={(e) => {
        if (e.key === "Escape") onClose();
      }}
    >
      <form onSubmit={(e) => void handleSubmit(e)}>
        <header className="dialog-heading">
          <div>
            <h2 id="proxy-paste-title">Bulk paste proxies</h2>
            <p>Supports URLs, user:pass@host:port, host:port:user:pass, or host:port lines.</p>
          </div>
          <button
            type="button"
            className="icon-button"
            aria-label="Close paste dialog"
            onClick={onClose}
          >
            <X size={20} />
          </button>
        </header>
        <div className="dialog-body">
          {error && (
            <div className="inline-error" role="alert">
              {error}
            </div>
          )}
          <label className="field">
            Proxy lines ({lines.length} ready)
            <textarea
              rows={8}
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder={"http://user:pass@proxy.example:8080\nhost.example:3128:user:pass"}
              spellCheck={false}
            />
          </label>
          <label className="field">
            Possible duplicate handling
            <select
              value={duplicates}
              onChange={(e) => setDuplicates(e.target.value as "skip" | "create")}
            >
              <option value="skip">Skip possible duplicates (recommended)</option>
              <option value="create">Create anyway</option>
            </select>
          </label>
          {outcomes && (
            <div className="engine-note" role="status" data-testid="paste-outcomes">
              <div>
                <strong>
                  {outcomes.filter((o) => o.status === "created").length} created ·{" "}
                  {outcomes.filter((o) => o.status === "duplicate").length} duplicate ·{" "}
                  {outcomes.filter((o) => o.status === "invalid").length} invalid
                </strong>
                <ul>
                  {outcomes.map((o) => (
                    <li key={o.index}>
                      #{o.index + 1} {o.key}: {o.status}
                      {o.duplicateOf ? ` (matches ${o.duplicateOf})` : ""}
                      {o.message ? ` — ${o.message}` : ""}
                    </li>
                  ))}
                </ul>
              </div>
            </div>
          )}
        </div>
        <footer className="dialog-footer">
          <span>Duplicates match canonical endpoint and exact username.</span>
          <div className="button-row">
            <button type="button" className="button secondary" onClick={onClose}>
              Close
            </button>
            <button
              type="submit"
              className="button primary"
              disabled={saving || lines.length === 0 || lines.length > 1000}
            >
              {saving ? "Importing…" : `Import ${lines.length} line(s)`}
            </button>
          </div>
        </footer>
      </form>
    </dialog>
  );
}

function ProxyEditorDialog({
  proxy,
  inUse,
  onStopSessions,
  onClose,
  onSaved,
}: {
  proxy: Proxy | null;
  inUse: boolean;
  onStopSessions?: () => void;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { execute } = useClient();
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const current = dialog.current;
    current?.showModal();
    return () => current?.close();
  }, []);
  const [inputMode, setInputMode] = useState<"line" | "fields">(proxy ? "fields" : "line");
  const [name, setName] = useState(proxy?.name ?? "");
  const [line, setLine] = useState("");
  const [scheme, setScheme] = useState<"http" | "https" | "socks5">(proxy?.scheme ?? "http");
  const [host, setHost] = useState(proxy?.host ?? "");
  const [port, setPort] = useState(proxy ? String(proxy.port) : "8080");
  const [credAction, setCredAction] = useState<CredentialAction>(
    proxy && (proxy.hasUsername || proxy.hasPassword) ? "keep" : "clear",
  );
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [changeIpAction, setChangeIpAction] = useState<ChangeIPAction>(
    proxy?.changeIpUrlSet ? "keep" : "clear",
  );
  const [changeIpUrl, setChangeIpUrl] = useState("");
  const [tags, setTags] = useState(proxy?.tags.join(", ") ?? "");
  const [error, setError] = useState<{ message: string; blockers: Blocker[] } | null>(null);
  const [saving, setSaving] = useState(false);

  const endpointChanged =
    !!proxy &&
    (scheme !== proxy.scheme || host.trim() !== proxy.host || Number(port) !== proxy.port);

  async function handleSubmit(event: FormEvent) {
    event.preventDefault();
    setError(null);
    const parsedTags = [
      ...new Set(
        tags
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean),
      ),
    ];
    if (parsedTags.length > limits.tags) {
      setError({ message: `At most ${limits.tags} tags are supported.`, blockers: [] });
      return;
    }

    const input: ProxyInput = {
      expectedRevision: proxy?.revision,
      tags: parsedTags,
    };
    if (name.trim()) {
      input.name = name.trim();
    } else if (proxy) {
      setError({ message: "Proxy name is required.", blockers: [] });
      return;
    }

    if (inputMode === "line") {
      if (!line.trim()) {
        setError({ message: "Enter a proxy URL or line.", blockers: [] });
        return;
      }
      input.line = line.trim();
    } else {
      const numericPort = Number(port);
      if (
        !host.trim() ||
        !Number.isInteger(numericPort) ||
        numericPort < 1 ||
        numericPort > 65535
      ) {
        setError({ message: "Enter a valid host and numeric port (1–65535).", blockers: [] });
        return;
      }
      if (!proxy || endpointChanged) {
        input.scheme = scheme;
        input.host = host.trim();
        input.port = numericPort;
      }
      if (
        proxy &&
        endpointChanged &&
        (proxy.hasUsername || proxy.hasPassword) &&
        credAction === "keep"
      ) {
        setError({
          message:
            "Choose replacement credentials or clear credentials when changing the proxy endpoint.",
          blockers: [],
        });
        return;
      }
      if (credAction === "replace") {
        input.username = username;
        input.password = password;
      } else if (credAction === "clear") {
        if (!proxy || proxy.hasUsername || proxy.hasPassword) {
          input.clearCredentials = true;
        }
      }
    }

    if (changeIpAction === "replace") {
      input.changeIpUrl = changeIpUrl.trim();
    } else if (changeIpAction === "clear" && proxy?.changeIpUrlSet) {
      input.changeIpUrl = null;
    }

    setSaving(true);
    try {
      const res = await execute(
        proxy
          ? { type: "proxy.update", proxyId: proxy.id, input }
          : { type: "proxy.create", input },
        {
          success: proxy ? "Proxy updated." : "Proxy created.",
          onError: (message, err) => {
            const blockers = err instanceof ApiError && err.blockers ? err.blockers : [];
            setError({ message, blockers });
          },
        },
      );
      if (res) onSaved();
    } finally {
      setSaving(false);
    }
  }

  return (
    <dialog
      ref={dialog}
      className="profile-dialog"
      aria-labelledby="proxy-editor-title"
      onCancel={onClose}
    >
      <form onSubmit={(e) => void handleSubmit(e)}>
        <header className="dialog-heading">
          <div>
            <h2 id="proxy-editor-title">{proxy ? "Edit proxy" : "New proxy"}</h2>
            <p>Credentials are encrypted at rest and never displayed after saving.</p>
          </div>
          <button
            type="button"
            className="icon-button"
            aria-label="Close proxy editor"
            onClick={onClose}
          >
            <X size={20} />
          </button>
        </header>
        <div className="dialog-body">
          {error && (
            <div className="inline-error" role="alert">
              <div>{error.message}</div>
              {error.blockers.length > 0 && (
                <ul className="blocker-list">
                  {error.blockers.map((b) => (
                    <li key={`${b.kind}-${b.id}`}>
                      {b.kind}: {b.label || b.id} ({b.reason})
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
          {inUse && (
            <div className="engine-note warning">
              <p>
                A session is currently using this proxy. Only name and tags can be updated until the
                session stops.
              </p>
              {onStopSessions && (
                <button type="button" className="button secondary small" onClick={onStopSessions}>
                  Stop active sessions
                </button>
              )}
            </div>
          )}
          <label className="field">
            Proxy name
            <input
              maxLength={100}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={proxy ? undefined : "Optional (defaults to host proxy)"}
              required={!!proxy}
            />
          </label>
          <label className="field">
            Tags (comma-separated)
            <input
              value={tags}
              onChange={(e) => setTags(e.target.value)}
              placeholder="eu, residential"
            />
          </label>
          {!proxy && (
            <label className="field">
              Input format
              <select
                value={inputMode}
                onChange={(e) => setInputMode(e.target.value as "line" | "fields")}
              >
                <option value="line">Paste proxy line</option>
                <option value="fields">Enter scheme, host and port</option>
              </select>
            </label>
          )}
          {inputMode === "line" ? (
            <label className="field">
              Proxy line
              <input
                value={line}
                onChange={(e) => setLine(e.target.value)}
                placeholder="http://user:pass@host:8080 or host:port:user:pass"
                autoComplete="off"
                spellCheck={false}
                required
              />
            </label>
          ) : (
            <>
              <div className="form-grid">
                <label className="field">
                  Scheme
                  <select
                    value={scheme}
                    disabled={inUse}
                    onChange={(e) => setScheme(e.target.value as "http" | "https" | "socks5")}
                  >
                    <option value="http">http</option>
                    <option value="https">https</option>
                    <option value="socks5">socks5</option>
                  </select>
                </label>
                <label className="field">
                  Host
                  <input
                    value={host}
                    disabled={inUse}
                    onChange={(e) => setHost(e.target.value)}
                    placeholder="proxy.example.com"
                    spellCheck={false}
                    required
                  />
                </label>
                <label className="field">
                  Port
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    value={port}
                    disabled={inUse}
                    onChange={(e) => setPort(e.target.value)}
                    required
                  />
                </label>
              </div>
              <label className="field">
                Credentials
                <select
                  value={credAction}
                  disabled={inUse}
                  onChange={(e) => setCredAction(e.target.value as CredentialAction)}
                >
                  {proxy && (proxy.hasUsername || proxy.hasPassword) && (
                    <option value="keep">Keep saved credentials</option>
                  )}
                  <option value="replace">
                    {proxy ? "Replace credentials" : "Enter credentials"}
                  </option>
                  <option value="clear">Use no credentials</option>
                </select>
              </label>
              {credAction === "replace" && (
                <div className="form-grid">
                  <label className="field">
                    Username
                    <input
                      autoComplete="off"
                      disabled={inUse}
                      value={username}
                      onChange={(e) => setUsername(e.target.value)}
                    />
                  </label>
                  <label className="field">
                    Password
                    <input
                      type="password"
                      autoComplete="new-password"
                      disabled={inUse}
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                    />
                  </label>
                </div>
              )}
            </>
          )}
          <label className="field">
            Change-IP URL (optional)
            <select
              value={changeIpAction}
              disabled={inUse}
              onChange={(e) => setChangeIpAction(e.target.value as ChangeIPAction)}
            >
              {proxy?.changeIpUrlSet && <option value="keep">Keep saved rotation URL</option>}
              <option value="replace">Set rotation URL</option>
              <option value="clear">None</option>
            </select>
          </label>
          {changeIpAction === "replace" && (
            <label className="field">
              Rotation URL
              <input
                type="url"
                disabled={inUse}
                value={changeIpUrl}
                onChange={(e) => setChangeIpUrl(e.target.value)}
                placeholder="https://provider.example/rotate?token=..."
                autoComplete="off"
                spellCheck={false}
              />
            </label>
          )}
        </div>
        <footer className="dialog-footer">
          <span>Editing endpoint or credentials bumps revision.</span>
          <div className="button-row">
            <button type="button" className="button secondary" onClick={onClose}>
              Cancel
            </button>
            <button type="submit" className="button primary" disabled={saving}>
              {saving ? "Saving…" : proxy ? "Save proxy" : "Create proxy"}
            </button>
          </div>
        </footer>
      </form>
    </dialog>
  );
}
