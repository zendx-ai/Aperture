import { useState, type FormEvent } from "react";
import { Copy, KeyRound, LockKeyhole, Plug, RotateCw } from "lucide-react";
import { useClient } from "./client";
import { CodeBlock, errorMessage } from "./common";
import { postJson, requestJson } from "./request";
import type { ClientSetup, SetupClient, TokenScope } from "../shared/connection.types";
import { copyConnectionText, useConnectionInfo } from "./connection";
import { AccessScopeGuide, AccessTokens } from "./access";
import { SectionJump } from "./section-jump";

const connectionDestinations = [
  { id: "connection-endpoint", label: "Local endpoint" },
  { id: "connect-client-title", label: "Client setup" },
  { id: "connection-http", label: "HTTP API" },
  { id: "connection-cli", label: "Command line" },
  { id: "connection-access", label: "Agent access" },
];

export function ConnectionsPage() {
  const { notify } = useClient();
  const { connection, connectionError, loading, reload } = useConnectionInfo();
  const [copyingToken, setCopyingToken] = useState(false);
  const [clientRevision, setClientRevision] = useState(0);
  const copy = (text: string, label: string) => copyConnectionText(text, label, notify);
  async function copyToken() {
    setCopyingToken(true);
    try {
      const data = await requestJson<{ token?: unknown }>(
        "/api/connection/reveal-token",
        {
          method: "POST",
          body: "{}",
        },
        { fallback: "The token could not be retrieved." },
      );
      if (typeof data.token !== "string") throw new Error("The service returned no token.");
      await navigator.clipboard.writeText(data.token);
      notify("API token copied to your clipboard.");
    } catch (error) {
      notify(errorMessage(error, "The token could not be copied."), "error");
    } finally {
      setCopyingToken(false);
    }
  }

  return (
    <div className="settings-page connections-page">
      <section className="settings-intro">
        <Plug size={27} strokeWidth={1.5} />
        <div>
          <h2>Connect to Aperture</h2>
          <p>Connect through MCP, the HTTP API or the CLI to use your workspace profiles.</p>
        </div>
      </section>
      {connection && (
        <SectionJump label="Connections sections" destinations={connectionDestinations} />
      )}
      {connectionError && (
        <div className="inline-error connection-error" role="alert">
          <span>{connectionError}</span>
          <button className="button small secondary" onClick={reload}>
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
            <section data-menu-scope="Local endpoint" className="settings-section">
              <div className="settings-description">
                <h3 id="connection-endpoint" className="section-jump-target" tabIndex={-1}>
                  Local endpoint
                </h3>
                <p>Use this service address from agents running on this device.</p>
              </div>
              <div className="settings-controls">
                <div className="copy-field">
                  <code>{connection.endpoint}</code>
                  <button
                    className="icon-button"
                    data-menu-action="Copy service endpoint"
                    data-menu-copy=""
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
            <ClientConnection onConnected={() => setClientRevision((value) => value + 1)} />
            <section className="settings-section">
              <div className="settings-description">
                <h3 id="connection-http" className="section-jump-target" tabIndex={-1}>
                  HTTP API
                </h3>
                <p>
                  This default token grants admin access. Use the client connection above for a
                  separate scoped credential.
                </p>
              </div>
              <div className="settings-controls">
                <button
                  className="button secondary"
                  disabled={copyingToken || !connection.tokenConfigured}
                  onClick={() => void copyToken()}
                >
                  <KeyRound size={15} />
                  {copyingToken ? "Copying token…" : "Copy default admin API token"}
                </button>
                <p className="field-help">
                  The token is retrieved only when you press this button.
                </p>
                <CodeBlock
                  label="Example request"
                  copyLabel="Copy HTTP example"
                  value={connection.examples.curl}
                  onCopy={() => void copy(connection.examples.curl, "HTTP example")}
                />
              </div>
            </section>
            <section className="settings-section">
              <div className="settings-description">
                <h3 id="connection-cli" className="section-jump-target" tabIndex={-1}>
                  Command line
                </h3>
                <p>Run browser commands from a terminal or an existing automation.</p>
              </div>
              <div className="settings-controls">
                <CodeBlock
                  label="CLI example"
                  copyLabel="Copy CLI example"
                  value={connection.examples.cli}
                  onCopy={() => void copy(connection.examples.cli, "CLI example")}
                />
              </div>
            </section>
            <div
              id="connection-access"
              className="section-jump-target"
              tabIndex={-1}
              role="group"
              aria-labelledby="agent-access-title"
            >
              <AccessTokens notify={notify} onChange={reload} refreshKey={clientRevision} />
            </div>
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
}

const setupClients: { kind: SetupClient; label: string }[] = [
  { kind: "claude-code", label: "Claude Code" },
  { kind: "claude-desktop", label: "Claude Desktop" },
  { kind: "cursor", label: "Cursor" },
  { kind: "codex", label: "Codex" },
  { kind: "vscode", label: "VS Code" },
];

function ClientConnection({ onConnected }: { onConnected: () => void }) {
  const { notify } = useClient();
  const [client, setClient] = useState<SetupClient>("claude-code");
  const [scope, setScope] = useState<TokenScope>("run");
  const [projectDir, setProjectDir] = useState("");
  const [setup, setSetup] = useState<ClientSetup | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const needsProject = client === "claude-code" || client === "vscode";

  async function connect(event: FormEvent) {
    event.preventDefault();
    setPending(true);
    setError("");
    setSetup(null);
    try {
      const result = await postJson<ClientSetup>("/api/connection/tokens/clients", {
        client,
        scope,
        projectDir: client === "claude-desktop" ? "" : projectDir.trim(),
      });
      setSetup(result);
      onConnected();
    } catch (cause) {
      setError(errorMessage(cause, "The client could not be connected."));
    } finally {
      setPending(false);
    }
  }

  return (
    <section className="settings-section" aria-labelledby="connect-client-title">
      <div className="settings-description">
        <h3 id="connect-client-title" className="section-jump-target" tabIndex={-1}>
          Connect a client
        </h3>
        <p>
          Choose the lowest access level your client needs. Connect client generates an MCP
          configuration and keeps the token in a private file. Reconnect with the same access level
          to reuse an active token.
        </p>
        <p>
          Copy and merge the configuration into the file shown, then reload your client. Start with
          the read-only <code>aperture_workspace</code> tool. Reopen Connections and check{" "}
          <strong>Last used</strong> for the client under Agent access.
        </p>
      </div>
      <div className="settings-controls">
        <form className="access-create client-setup-form" onSubmit={(event) => void connect(event)}>
          <label className="field">
            Agent client
            <select
              value={client}
              disabled={pending}
              onChange={(event) => {
                const choice = setupClients.find((item) => item.kind === event.target.value);
                if (choice) setClient(choice.kind);
                setSetup(null);
              }}
            >
              {setupClients.map((item) => (
                <option key={item.kind} value={item.kind}>
                  {item.label}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            Client access level
            <select
              aria-describedby="client-access-scopes"
              value={scope}
              disabled={pending}
              onChange={(event) => {
                const value = event.target.value;
                if (value === "read" || value === "run" || value === "admin") setScope(value);
                setSetup(null);
              }}
            >
              <option value="read">Read</option>
              <option value="run">Run</option>
              <option value="admin">Admin</option>
            </select>
          </label>
          <AccessScopeGuide id="client-access-scopes" />
          {client !== "claude-desktop" && (
            <label className="field">
              Project folder{needsProject ? "" : " (optional)"}
              <input
                value={projectDir}
                required={needsProject}
                disabled={pending}
                placeholder="Absolute path to your project"
                onChange={(event) => {
                  setProjectDir(event.target.value);
                  setSetup(null);
                }}
              />
              {!needsProject && (
                <span className="field-help">Leave empty for a user configuration.</span>
              )}
            </label>
          )}
          <button className="button secondary" disabled={pending}>
            <Plug size={14} /> {pending ? "Connecting…" : "Connect client"}
          </button>
        </form>
        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}
        {setup && (
          <>
            <p className="field-help" role="status">
              {setup.client.id} · {setup.client.scope} access. Merge this entry into{" "}
              {setup.config.path}. Rotate or revoke its token under Agent access.
            </p>
            {setup.warning && (
              <p className="inline-error" role="alert">
                {setup.warning}
              </p>
            )}
            <CodeBlock
              label="Client configuration"
              copyLabel="Copy client configuration"
              value={setup.config.content}
              onCopy={() =>
                void copyConnectionText(setup.config.content, "Client configuration", notify)
              }
            />
            {setup.config.command && (
              <CodeBlock
                label="Claude Code setup command"
                copyLabel="Copy Claude Code setup command"
                value={setup.config.command}
                onCopy={() =>
                  void copyConnectionText(setup.config.command ?? "", "Setup command", notify)
                }
              />
            )}
            <p className="field-help">
              The configuration contains a token-file path. It contains no token.
            </p>
          </>
        )}
      </div>
    </section>
  );
}
