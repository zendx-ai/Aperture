import { useEffect, useState, type FormEvent } from "react";
import { Copy, Globe2, KeyRound, LockKeyhole, Plug, RotateCw } from "lucide-react";
import type { EngineKind, InteractionMode, WorkspaceState } from "../shared/types";
import type { Execute, Notify } from "./app";
import { COMMAND_LIMITS as limits } from "../shared/limits";

interface ConnectionInfo {
  endpoint: string;
  version: string;
  tokenConfigured: boolean;
  mcp: {
    command: string;
    args: string[];
    env: { APERTURE_URL: string; APERTURE_DATA_DIR: string };
  };
  examples: { curl: string; cli: string };
}
interface Props {
  view: "connections" | "settings";
  state: WorkspaceState;
  execute: Execute;
  notify: Notify;
  busy: boolean;
}

function shellQuote(value: string) {
  return `'${value.replaceAll("'", "'\"'\"'")}'`;
}

export function Settings({ view, state, execute, notify, busy }: Props) {
  const [maxSessions, setMaxSessions] = useState(state.settings.maxSessions);
  const [defaultEngine, setDefaultEngine] = useState<EngineKind>(state.settings.defaultEngine);
  const [interaction, setInteraction] = useState<InteractionMode>(
    state.settings.defaultInteraction,
  );
  const [idle, setIdle] = useState(state.settings.idleTimeoutMinutes);
  const [connection, setConnection] = useState<ConnectionInfo | null>(null);
  const [connectionError, setConnectionError] = useState("");
  const [loading, setLoading] = useState(false);
  const [copyingToken, setCopyingToken] = useState(false);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setConnectionError("");
    fetch("/api/connection", { credentials: "include", signal: controller.signal })
      .then(async (response) => {
        const data = await response.json();
        if (!response.ok)
          throw new Error(data.error?.message || "Connection instructions are unavailable.");
        setConnection(data as ConnectionInfo);
      })
      .catch((error) => {
        if (!controller.signal.aborted)
          setConnectionError(
            error instanceof Error ? error.message : "Could not load connection instructions.",
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [reload]);

  const setupCommand = (engine: EngineKind) =>
    `${connection ? shellQuote(connection.mcp.command) : "aperture"} setup-${engine === "chromium" ? "browser" : "fingerprint"}`;

  async function copy(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text);
      notify(`${label} copied.`);
    } catch {
      notify("Clipboard access was denied. Select and copy the displayed text instead.", "error");
    }
  }

  async function copyToken() {
    setCopyingToken(true);
    try {
      const response = await fetch("/api/connection/reveal-token", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: "{}",
      });
      const data = await response.json();
      if (!response.ok) throw new Error(data.error?.message || "The token could not be retrieved.");
      if (typeof data.token !== "string") throw new Error("The service returned no token.");
      await navigator.clipboard.writeText(data.token);
      notify("API token copied to your clipboard.");
    } catch (error) {
      notify(error instanceof Error ? error.message : "The token could not be copied.", "error");
    } finally {
      setCopyingToken(false);
    }
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    await execute(
      {
        type: "settings.update",
        input: {
          maxSessions,
          defaultEngine,
          defaultInteraction: interaction,
          idleTimeoutMinutes: idle,
        },
      },
      "Workspace settings saved.",
    );
  }

  if (view === "connections")
    return (
      <div className="settings-page connections-page">
        <section className="settings-intro">
          <Plug size={27} strokeWidth={1.5} />
          <div>
            <h2>One workspace. Your own agents.</h2>
            <p>
              Connect through MCP, the HTTP API or the CLI. Every supported connection uses the same
              profiles, control ownership and operation history.
            </p>
          </div>
        </section>
        {connectionError && (
          <div className="inline-error connection-error" role="alert">
            <span>{connectionError}</span>
            <button
              className="button small secondary"
              onClick={() => setReload((value) => value + 1)}
            >
              <RotateCw size={13} />
              Retry
            </button>
          </div>
        )}
        {loading && !connection ? (
          <div
            className="connection-skeleton"
            aria-busy="true"
            aria-label="Loading connection instructions"
          >
            <div className="skeleton loading-line" />
            <div className="skeleton loading-panel" />
          </div>
        ) : (
          connection && (
            <>
              <section className="settings-section">
                <div className="settings-description">
                  <h3>Local endpoint</h3>
                  <p>Use this service address from agents running on this device.</p>
                </div>
                <div className="settings-controls">
                  <div className="copy-field">
                    <code>{connection.endpoint}</code>
                    <button
                      className="icon-button"
                      aria-label="Copy service endpoint"
                      onClick={() => void copy(connection.endpoint, "Endpoint")}
                    >
                      <Copy size={15} />
                    </button>
                  </div>
                  <span className="field-help">
                    <span className={`status-dot ${connection.tokenConfigured ? "live" : ""}`} />
                    {connection.tokenConfigured
                      ? "Authentication configured"
                      : "Authentication not configured"}{" "}
                    · API {connection.version}
                  </span>
                </div>
              </section>
              <section className="settings-section">
                <div className="settings-description">
                  <h3>MCP connection</h3>
                  <p>
                    Add this server entry to your agent's MCP configuration. The server connects to
                    your local workspace.
                  </p>
                </div>
                <div className="settings-controls">
                  <div className="code-block">
                    <div>
                      <span>MCP configuration</span>
                      <button
                        className="icon-button"
                        aria-label="Copy MCP configuration"
                        onClick={() =>
                          void copy(
                            JSON.stringify({ mcpServers: { aperture: connection.mcp } }, null, 2),
                            "MCP configuration",
                          )
                        }
                      >
                        <Copy size={14} />
                      </button>
                    </div>
                    <pre>
                      {JSON.stringify({ mcpServers: { aperture: connection.mcp } }, null, 2)}
                    </pre>
                  </div>
                </div>
              </section>
              <section className="settings-section">
                <div className="settings-description">
                  <h3>HTTP API</h3>
                  <p>
                    A token grants control of this workspace. Copy it only when configuring a
                    trusted agent.
                  </p>
                </div>
                <div className="settings-controls">
                  <button
                    className="button secondary"
                    disabled={copyingToken || !connection.tokenConfigured}
                    onClick={() => void copyToken()}
                  >
                    <KeyRound size={15} />
                    {copyingToken ? "Copying token…" : "Copy API token"}
                  </button>
                  <p className="field-help">
                    The token is retrieved only when you press this button.
                  </p>
                  <div className="code-block">
                    <div>
                      <span>Example request</span>
                      <button
                        className="icon-button"
                        aria-label="Copy HTTP example"
                        onClick={() => void copy(connection.examples.curl, "HTTP example")}
                      >
                        <Copy size={14} />
                      </button>
                    </div>
                    <pre>{connection.examples.curl}</pre>
                  </div>
                </div>
              </section>
              <section className="settings-section">
                <div className="settings-description">
                  <h3>Command line</h3>
                  <p>Run browser commands from a terminal or an existing automation.</p>
                </div>
                <div className="settings-controls">
                  <div className="code-block">
                    <div>
                      <span>CLI example</span>
                      <button
                        className="icon-button"
                        aria-label="Copy CLI example"
                        onClick={() => void copy(connection.examples.cli, "CLI example")}
                      >
                        <Copy size={14} />
                      </button>
                    </div>
                    <pre>{connection.examples.cli}</pre>
                  </div>
                </div>
              </section>
              <section className="connection-principles">
                <LockKeyhole size={17} />
                <p>
                  Take control in the browser viewer to interrupt an agent's mediated input. Release
                  control when you are ready for the agent to continue.
                </p>
              </section>
            </>
          )
        )}
      </div>
    );

  const dirty =
    maxSessions !== state.settings.maxSessions ||
    defaultEngine !== state.settings.defaultEngine ||
    interaction !== state.settings.defaultInteraction ||
    idle !== state.settings.idleTimeoutMinutes;
  return (
    <div className="settings-page">
      <form onSubmit={(event) => void save(event)}>
        <section className="settings-section first">
          <div className="settings-description">
            <h2>Session defaults</h2>
            <p>
              New profiles and quick sessions use these defaults. Existing profiles keep their own
              configuration.
            </p>
          </div>
          <div className="settings-controls">
            <label className="field">
              Default browser engine
              <select
                value={defaultEngine}
                onChange={(event) => setDefaultEngine(event.target.value as EngineKind)}
              >
                {state.engines.map((engine) => (
                  <option key={engine.id} value={engine.id} disabled={!engine.available}>
                    {engine.name}
                    {!engine.available ? " · unavailable" : ""}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              Default input pacing
              <select
                value={interaction}
                onChange={(event) => setInteraction(event.target.value as InteractionMode)}
              >
                <option value="instant">Immediate</option>
                <option value="natural">Natural</option>
              </select>
            </label>
          </div>
        </section>
        <section className="settings-section">
          <div className="settings-description">
            <h3>Local capacity</h3>
            <p>Limit simultaneous browsers to keep resource use manageable on this device.</p>
          </div>
          <div className="settings-controls">
            <div className="form-grid">
              <label className="field">
                Maximum sessions
                <input
                  type="number"
                  min={1}
                  max={limits.maxSessions}
                  required
                  value={maxSessions}
                  onChange={(event) => setMaxSessions(Number(event.target.value))}
                />
              </label>
              <label className="field">
                Idle timeout · minutes
                <input
                  type="number"
                  min={0}
                  max={limits.idleMaxMinutes}
                  required
                  value={idle}
                  onChange={(event) => setIdle(Number(event.target.value))}
                />
              </label>
            </div>
            <p className="field-help">
              Set to 0 to keep idle agent sessions open. Human control and attention remain open
              until stopped. Resource measurements are shown per session in the browser inspector.
            </p>
          </div>
        </section>
        <div className="settings-save">
          <span>{dirty ? "You have unsaved changes." : "Your settings are up to date."}</span>
          <button className="button primary" disabled={busy || !dirty}>
            Save changes
          </button>
        </div>
      </form>
      <section className="engine-section">
        <h2>Browser engines</h2>
        <p className="muted">Availability and capabilities are reported by the local runtime.</p>
        {state.engines.map((engine) => (
          <article className="engine-row" key={engine.id}>
            <div className="engine-icon">
              <Globe2 size={21} />
            </div>
            <div className="engine-body">
              <div className="section-heading">
                <h3>{engine.name}</h3>
                <span className={`badge ${engine.available ? "positive" : "neutral"}`}>
                  {engine.available ? "Available" : "Unavailable"}
                </span>
              </div>
              <p>{engine.description}</p>
              {engine.version && (
                <span className="engine-version">
                  Version <code>{engine.version}</code>
                </span>
              )}
              {engine.reason && <p className="engine-reason">{engine.reason}</p>}
              {engine.capabilities.length > 0 && (
                <div className="tag-list">
                  {engine.capabilities.map((capability) => (
                    <span className="badge neutral" key={capability}>
                      {capability}
                    </span>
                  ))}
                </div>
              )}
              {!engine.available && (
                <div className="engine-install">
                  <span>Set up on this device</span>
                  <div className="copy-field">
                    <code>{setupCommand(engine.id)}</code>
                    <button
                      className="icon-button"
                      aria-label={`Copy ${engine.name} setup command`}
                      onClick={() => void copy(setupCommand(engine.id), "Setup command")}
                    >
                      <Copy size={14} />
                    </button>
                  </div>
                </div>
              )}
            </div>
          </article>
        ))}
      </section>
      <section className="settings-note">
        <LockKeyhole size={17} />
        <p>
          Automatic CAPTCHA providers are not enabled. Browser sessions support manual attention and
          takeover.
        </p>
      </section>
    </div>
  );
}
