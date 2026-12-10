import { PendingLabel } from "./pending-label";
import { useRef, useState, type FormEvent } from "react";
import { Copy, Globe2, LockKeyhole } from "lucide-react";
import type {
  EngineKind,
  InteractionMode,
  WorkspaceSettings,
  WorkspaceState,
} from "../shared/types";
import { COMMAND_LIMITS as limits } from "../shared/limits";
import { useClient } from "./client";
import { copyConnectionText, useConnectionInfo } from "./connection";
import { WebsiteRules } from "./website-rules";
import { Diagnostics } from "./access";
import { capabilityLabel, qualificationLabel } from "./engine-capabilities";
import { EnginePolicy } from "./engine.policy";
import { NotificationSettings } from "./settings.notifications";
import { RetentionSection } from "./settings.retention";

type SettingsField =
  | "maxSessions"
  | "defaultEngine"
  | "defaultInteraction"
  | "idleTimeoutMinutes"
  | "echoUrl"
  | "echoIpField"
  | "echoCountryField";
type DirtySettings = Partial<Record<SettingsField, number>>;

export function SettingsPage({ state }: { state: WorkspaceState }) {
  const { execute, notify, pendingTarget } = useClient();
  const busy = pendingTarget({ settings: true });
  const { connection, loading } = useConnectionInfo();
  const copy = (text: string, label: string) => copyConnectionText(text, label, notify);
  const setupCommand = (engine: EngineKind) => connection?.setup[engine] ?? "";
  const [draft, setDraft] = useState<Partial<WorkspaceSettings>>({});
  // An edit during a pending save stays dirty even if it restores the submitted value.
  const edits = useRef<DirtySettings>({});
  const maxSessions = draft.maxSessions ?? state.settings.maxSessions;
  const defaultEngine = draft.defaultEngine ?? state.settings.defaultEngine;
  const interaction = draft.defaultInteraction ?? state.settings.defaultInteraction;
  const idle = draft.idleTimeoutMinutes ?? state.settings.idleTimeoutMinutes;
  const echoUrl = draft.echoUrl ?? state.settings.echoUrl ?? "";
  const echoIpField = draft.echoIpField ?? state.settings.echoIpField ?? "ip";
  const echoCountryField = draft.echoCountryField ?? state.settings.echoCountryField ?? "loc";
  function update<K extends SettingsField>(field: K, value: WorkspaceSettings[K]) {
    edits.current[field] = (edits.current[field] ?? 0) + 1;
    setDraft((current) => ({ ...current, [field]: value }));
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    const submitted = { ...edits.current };
    const result = await execute(
      {
        type: "settings.update",
        input: draft,
      },
      { success: "Workspace settings saved." },
    );
    if (result)
      setDraft((current) => {
        const next = { ...current };
        for (const field of Object.keys(submitted) as SettingsField[]) {
          if (edits.current[field] === submitted[field]) delete next[field];
        }
        return next;
      });
  }

  const dirty = Object.keys(draft).length > 0;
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
                onChange={(event) => update("defaultEngine", event.target.value as EngineKind)}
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
                aria-label="Default input pacing"
                aria-describedby="default-pacing-help"
                onChange={(event) =>
                  update("defaultInteraction", event.target.value as InteractionMode)
                }
              >
                <option value="instant">Fast</option>
                <option value="natural">Natural</option>
              </select>
              <span id="default-pacing-help" className="field-help">
                Fast skips added delays. Natural varies mouse and keyboard timing. Website rules can
                override this default.
              </span>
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
                  onChange={(event) => update("maxSessions", Number(event.target.value))}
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
                  onChange={(event) => update("idleTimeoutMinutes", Number(event.target.value))}
                />
              </label>
            </div>
            <p className="field-help">
              Set to 0 to keep idle agent sessions open. Human control and attention remain open
              until stopped. Resource measurements are shown per session in the browser inspector.
            </p>
          </div>
        </section>
        <section className="settings-section">
          <div className="settings-description">
            <h3>Proxy check endpoint</h3>
            <p>
              One request through a proxy measures observed exit IP and country. Default uses
              Cloudflare trace (`ip` and `loc`); JSON endpoints use the configured field names.
            </p>
          </div>
          <div className="settings-controls">
            <label className="field">
              Echo check URL
              <input
                type="url"
                value={echoUrl}
                onChange={(event) => update("echoUrl", event.target.value)}
                placeholder="https://www.cloudflare.com/cdn-cgi/trace"
                spellCheck={false}
              />
            </label>
            <div className="form-grid">
              <label className="field">
                IP field name
                <input
                  value={echoIpField}
                  maxLength={100}
                  onChange={(event) => update("echoIpField", event.target.value)}
                  placeholder="ip"
                  spellCheck={false}
                />
              </label>
              <label className="field">
                Country field name
                <input
                  value={echoCountryField}
                  maxLength={100}
                  onChange={(event) => update("echoCountryField", event.target.value)}
                  placeholder="loc"
                  spellCheck={false}
                />
              </label>
            </div>
          </div>
        </section>
        <div className="settings-save">
          <span>{dirty ? "You have unsaved changes." : "Your settings are up to date."}</span>
          <button className="button primary" disabled={busy || !dirty}>
            <PendingLabel type="settings.update" target={{ settings: true }}>
              Save changes
            </PendingLabel>
          </button>
        </div>
      </form>
      <WebsiteRules rules={state.settings.inputRules} execute={execute} busy={busy} />
      <EnginePolicy state={state} />
      <NotificationSettings />
      <RetentionSection state={state} />
      <Diagnostics notify={notify} />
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
                {engine.qualification && (
                  <span className="badge neutral">{qualificationLabel(engine.qualification)}</span>
                )}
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
                      {capabilityLabel(capability)}
                    </span>
                  ))}
                </div>
              )}
              {!engine.available && (
                <div className="engine-install">
                  <span>Set up on this device</span>
                  <div className="copy-field">
                    <code>
                      {setupCommand(engine.id) ||
                        (loading ? "Loading setup command…" : "Setup instructions unavailable.")}
                    </code>
                    <button
                      className="icon-button"
                      disabled={!setupCommand(engine.id)}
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
