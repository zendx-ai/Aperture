import { useState } from "react";
import { Copy, KeyRound, LockKeyhole, Plug, RotateCw } from "lucide-react";
import { useClient } from "./client";
import { CodeBlock, errorMessage } from "./common";
import { requestJson } from "./request";
import { copyConnectionText, useConnectionInfo } from "./connection";
import { AccessTokens } from "./access";

export function ConnectionsPage() {
  const { notify } = useClient();
  const { connection, connectionError, loading, reload } = useConnectionInfo();
  const [copyingToken, setCopyingToken] = useState(false);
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
                  This copied configuration uses the default admin connection to your local
                  workspace. For less access,{" "}
                  <a href="#agent-access-title">create a scoped token</a> below. The copied snippet
                  continues to use the default admin connection.
                </p>
              </div>
              <div className="settings-controls">
                <CodeBlock
                  label="MCP configuration"
                  copyLabel="Copy MCP configuration"
                  value={JSON.stringify({ mcpServers: { aperture: connection.mcp } }, null, 2)}
                  onCopy={() =>
                    void copy(
                      JSON.stringify({ mcpServers: { aperture: connection.mcp } }, null, 2),
                      "MCP configuration",
                    )
                  }
                />
              </div>
            </section>
            <section className="settings-section">
              <div className="settings-description">
                <h3>HTTP API</h3>
                <p>
                  A token grants control of this workspace. Copy it only when configuring a trusted
                  agent.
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
                <h3>Command line</h3>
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
            <AccessTokens notify={notify} onChange={reload} />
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
