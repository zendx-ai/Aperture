import { PendingLabel } from "./pending-label";
import { useEffect, useRef, type FormEvent } from "react";
import { Copy, Globe2, LockKeyhole } from "lucide-react";
import type {
  BehaviorMode,
  EngineKind,
  HardwareMode,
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
import type { SettingsField, useSettingsDraft } from "./settings-draft";
import { VoiceSettings } from "./voice-settings";
import { PublicCacheDetails, RunningResources } from "./runtime-read";
import { SectionJump } from "./section-jump";

const settingsDestinations = [
  { id: "settings-defaults", label: "Session defaults" },
  { id: "settings-capacity", label: "Local capacity" },
  { id: "settings-proxy-check", label: "Proxy check" },
  { id: "settings-voice", label: "Windows and voice" },
  { id: "settings-rules", label: "Website rules" },
  { id: "settings-compatibility", label: "Compatibility recovery" },
  { id: "settings-notifications", label: "Notifications" },
  { id: "settings-retention", label: "Retention" },
  { id: "settings-diagnostics", label: "Diagnostics" },
  { id: "settings-engines", label: "Browser engines" },
];

export function SettingsPage({
  state,
  onOpenWindows,
  changes,
}: {
  state: WorkspaceState;
  changes: ReturnType<typeof useSettingsDraft>;
  onOpenWindows: () => void;
}) {
  const { execute, notify, pendingTarget } = useClient();
  const busy = pendingTarget({ settings: true });
  const { connection, loading } = useConnectionInfo();
  const copy = (text: string, label: string) => copyConnectionText(text, label, notify);
  const setupCommand = (engine: EngineKind) => connection?.setup[engine] ?? "";
  const { draft, setDraft, edits } = changes;
  const maxSessions = draft.maxSessions ?? state.settings.maxSessions;
  const defaultEngine = draft.defaultEngine ?? state.settings.defaultEngine;
  const interaction = draft.defaultInteraction ?? state.settings.defaultInteraction;
  const defaultHardwareMode: HardwareMode =
    draft.defaultHardwareMode ?? state.settings.defaultHardwareMode ?? "native";
  const defaultBehaviorMode: BehaviorMode =
    draft.defaultBehaviorMode ?? state.settings.defaultBehaviorMode ?? "standard";
  const defaultMatchProxyTimezone =
    draft.defaultMatchProxyTimezone ?? state.settings.defaultMatchProxyTimezone ?? false;
  const defaultMatchProxyLocale =
    draft.defaultMatchProxyLocale ?? state.settings.defaultMatchProxyLocale ?? false;
  const allEnhancedEnabled =
    defaultHardwareMode === "same-class" &&
    defaultBehaviorMode === "human" &&
    defaultMatchProxyTimezone &&
    defaultMatchProxyLocale;
  const someEnhancedEnabled =
    defaultHardwareMode === "same-class" ||
    defaultBehaviorMode === "human" ||
    defaultMatchProxyTimezone ||
    defaultMatchProxyLocale;
  const enhancedMasterRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (enhancedMasterRef.current) {
      enhancedMasterRef.current.indeterminate = someEnhancedEnabled && !allEnhancedEnabled;
    }
  }, [someEnhancedEnabled, allEnhancedEnabled]);
  const idle = draft.idleTimeoutMinutes ?? state.settings.idleTimeoutMinutes;
  const echoUrl = draft.echoUrl ?? state.settings.echoUrl ?? "";
  const echoIpField = draft.echoIpField ?? state.settings.echoIpField ?? "ip";
  const echoCountryField = draft.echoCountryField ?? state.settings.echoCountryField ?? "loc";
  const echoTimezoneField = draft.echoTimezoneField ?? state.settings.echoTimezoneField ?? "";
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
      <SectionJump label="Settings sections" destinations={settingsDestinations} />
      <form id="workspace-defaults" onSubmit={(event) => void save(event)}>
        <section className="settings-section first">
          <div className="settings-description">
            <h2 id="settings-defaults" className="section-jump-target" tabIndex={-1}>
              Session defaults
            </h2>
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
            <label className="checkbox-field align-start">
              <input
                ref={enhancedMasterRef}
                type="checkbox"
                checked={allEnhancedEnabled}
                aria-checked={
                  someEnhancedEnabled && !allEnhancedEnabled ? "mixed" : allEnhancedEnabled
                }
                onChange={(event) => {
                  const enabled = event.target.checked;
                  update("defaultHardwareMode", enabled ? "same-class" : "native");
                  update("defaultBehaviorMode", enabled ? "human" : "standard");
                  update("defaultMatchProxyTimezone", enabled);
                  update("defaultMatchProxyLocale", enabled);
                }}
              />
              <span>
                Enable all enhanced defaults
                <small>
                  Toggles same-class hardware coherence (native engines), human motor persona
                  (active only when input pacing is Natural), proxy timezone matching, and proxy
                  locale matching together. Each option below remains independently configurable.
                </small>
              </span>
            </label>
            <div className="form-grid">
              <label className="field">
                Default hardware mode
                <select
                  value={defaultHardwareMode}
                  onChange={(event) =>
                    update("defaultHardwareMode", event.target.value as HardwareMode)
                  }
                >
                  <option value="native">Native host hardware</option>
                  <option value="same-class">Same-class coherence</option>
                </select>
                <span className="field-help">
                  Applies to native browsers. The Linux worker keeps its own hardware settings.
                </span>
              </label>
              <label className="field">
                Default behavioral simulation
                <select
                  value={defaultBehaviorMode}
                  onChange={(event) =>
                    update("defaultBehaviorMode", event.target.value as BehaviorMode)
                  }
                >
                  <option value="standard">Standard natural cadence</option>
                  <option value="human">Human persona (seeded motor kinematics)</option>
                </select>
                <span className="field-help">
                  Used with Natural input only. Fast input skips added delays.
                </span>
              </label>
            </div>
            <label className="checkbox-field align-start">
              <input
                type="checkbox"
                checked={defaultMatchProxyTimezone}
                onChange={(event) => update("defaultMatchProxyTimezone", event.target.checked)}
              />
              <span>
                Match proxy timezone at launch
                <small>
                  New saved profiles with a proxy use the check’s timezone when available, or the
                  primary zone for the observed proxy country.
                </small>
              </span>
            </label>
            <label className="checkbox-field align-start">
              <input
                type="checkbox"
                checked={defaultMatchProxyLocale}
                onChange={(event) => update("defaultMatchProxyLocale", event.target.checked)}
              />
              <span>
                Match proxy locale and Intl formatting at launch
                <small>
                  Applies to new saved profiles with a proxy. Uses the checked country for language
                  and regional formatting. Installed fonts stay unchanged.
                </small>
              </span>
            </label>
          </div>
        </section>
        <section className="settings-section">
          <div className="settings-description">
            <h3 id="settings-capacity" className="section-jump-target" tabIndex={-1}>
              Local capacity
            </h3>
            <p>
              Set 0 for no session limit. Enter a positive number to cap simultaneous browsers on
              this device.
            </p>
          </div>
          <div className="settings-controls">
            <div className="form-grid">
              <label className="field">
                Maximum sessions
                <input
                  type="number"
                  min={0}
                  required
                  id="maximum-sessions"
                  autoFocus={state.capacity?.unavailable}
                  aria-describedby={
                    state.capacity?.unavailable ? "session-limit-warning" : undefined
                  }
                  value={
                    state.capacity?.unavailable && draft.maxSessions == null ? "" : maxSessions
                  }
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
              Maximum sessions 0 means unlimited. Enter any positive whole number to set a cap. Set
              the idle timeout to 0 to keep idle agent sessions open. Human control and attention
              remain open until stopped. Resource measurements are shown per session in the browser
              inspector.
            </p>
            <RunningResources sessions={state.sessions} />
          </div>
        </section>
        <PublicCacheDetails />
        <section className="settings-section">
          <div className="settings-description">
            <h3 id="settings-proxy-check" className="section-jump-target" tabIndex={-1}>
              Proxy check endpoint
            </h3>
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
              <label className="field">
                Timezone field name (optional)
                <input
                  value={echoTimezoneField}
                  maxLength={100}
                  onChange={(event) => update("echoTimezoneField", event.target.value)}
                  placeholder="timezone"
                  spellCheck={false}
                />
              </label>
            </div>
            <p className="field-help">
              Optional: set the JSON or trace field returning an IANA timezone for exact IP-level
              matching in multi-zone countries.
            </p>
          </div>
        </section>
      </form>
      <div className={dirty ? "settings-save unsaved" : "settings-save"}>
        <span>{dirty ? "You have unsaved changes." : "Your settings are up to date."}</span>
        {dirty && (
          <button
            type="button"
            className="button quiet"
            disabled={busy}
            onClick={() => setDraft({})}
          >
            Discard
          </button>
        )}
        <button
          form="workspace-defaults"
          type="submit"
          className="button primary"
          disabled={busy || !dirty}
        >
          <PendingLabel type="settings.update" target={{ settings: true }}>
            Save changes
          </PendingLabel>
        </button>
      </div>
      <VoiceSettings onOpenWindows={onOpenWindows} />
      <div
        id="settings-rules"
        className="section-jump-target"
        tabIndex={-1}
        role="group"
        aria-labelledby="website-rules-title"
      >
        <WebsiteRules rules={state.settings.inputRules} execute={execute} busy={busy} />
      </div>
      <div
        id="settings-compatibility"
        className="section-jump-target"
        tabIndex={-1}
        role="group"
        aria-label="Browser compatibility recovery"
      >
        <EnginePolicy state={state} />
      </div>
      <div
        id="settings-notifications"
        className="section-jump-target"
        tabIndex={-1}
        role="group"
        aria-label="Attention notifications"
      >
        <NotificationSettings />
      </div>
      <div
        id="settings-retention"
        className="section-jump-target"
        tabIndex={-1}
        role="group"
        aria-label="Retention"
      >
        <RetentionSection state={state} />
      </div>
      <div
        id="settings-diagnostics"
        className="section-jump-target"
        tabIndex={-1}
        role="group"
        aria-labelledby="diagnostics-title"
      >
        <Diagnostics notify={notify} />
      </div>
      <section className="engine-section">
        <h2 id="settings-engines" className="section-jump-target" tabIndex={-1}>
          Browser engines
        </h2>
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
          You can take over the browser for manual verification. If the optional vision service is
          enabled, Aperture may send the provider a screenshot of the visible page, page and frame
          text, the verification type and recent action labels. These can include private
          information.
        </p>
      </section>
    </div>
  );
}
