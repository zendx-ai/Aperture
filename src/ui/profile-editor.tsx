import { useEffect, useRef, useState, type FormEvent } from "react";
import { Globe2, LockKeyhole, X } from "lucide-react";
import type {
  EngineKind,
  EngineStatus,
  InteractionMode,
  Profile,
  ProfileInput,
  ProfileEngineStatus,
  ProfileMode,
  WorkspaceSettings,
} from "../shared/types";
import { COMMAND_LIMITS as limits, PROFILE_NAME_MAX_LENGTH } from "../shared/limits";
import { resolveProfileEngine } from "./profile-engine";

interface Props {
  profile: Profile | null;
  engines: EngineStatus[];
  profileEngines?: Record<string, ProfileEngineStatus>;
  settings: Pick<WorkspaceSettings, "defaultEngine" | "defaultInteraction">;
  busy: boolean;
  onClose: () => void;
  onSave: (input: ProfileInput) => Promise<void>;
}

type ProxyCredentials = "keep" | "replace" | "clear";

export function ProfileEditor({
  profile,
  engines,
  profileEngines,
  settings,
  busy,
  onClose,
  onSave,
}: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [name, setName] = useState(profile?.name ?? "");
  const [notes, setNotes] = useState(profile?.notes ?? "");
  const [tags, setTags] = useState(profile?.tags.join(", ") ?? "");
  const [engine, setEngine] = useState<EngineKind>(profile?.engine ?? settings.defaultEngine);
  const [mode, setMode] = useState<ProfileMode>(profile?.mode ?? "persistent");
  const [locale, setLocale] = useState(profile?.locale ?? "en-US");
  const [timezone, setTimezone] = useState(
    profile?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone,
  );
  const [width, setWidth] = useState(profile?.viewport.width ?? 1440);
  const [height, setHeight] = useState(profile?.viewport.height ?? 900);
  const [seed, setSeed] = useState(profile?.seed ?? Math.floor(Math.random() * 999999) + 1);
  const [interaction, setInteraction] = useState<InteractionMode>(
    profile?.interaction ?? settings.defaultInteraction,
  );
  const [startUrl, setStartUrl] = useState(profile?.startUrl ?? "about:blank");
  const [writes, setWrites] = useState(profile?.allowUnattendedWrites ?? false);
  const [proxyEnabled, setProxyEnabled] = useState(!!profile?.proxy);
  const [proxyServer, setProxyServer] = useState(profile?.proxy?.server ?? "");
  const [proxyCredentials, setProxyCredentials] = useState<ProxyCredentials>(
    profile?.proxy ? "keep" : "clear",
  );
  const [proxyUsername, setProxyUsername] = useState("");
  const [proxyPassword, setProxyPassword] = useState("");
  const [validation, setValidation] = useState("");
  const storedEngine = profile ? resolveProfileEngine(engines, profile, profileEngines) : undefined;
  const engineOptions = engines.map((item) =>
    storedEngine && item.id === storedEngine.id ? storedEngine : item,
  );
  const selectedEngine = engineOptions.find((item) => item.id === engine);
  const creationBlocked = !profile && !selectedEngine?.available;
  const unavailableNotice =
    "Choose an available engine or install the selected engine before creating this profile.";
  const proxyServerChanged = !!profile?.proxy && proxyServer.trim() !== profile.proxy.server;

  useEffect(() => {
    dialog.current?.showModal();
  }, []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (creationBlocked) {
      setValidation(unavailableNotice);
      return;
    }
    if (!name.trim()) {
      setValidation("Give this profile a name.");
      return;
    }
    if (!locale.trim() || !timezone.trim()) {
      setValidation("Set a locale and timezone for this profile.");
      return;
    }
    if (proxyEnabled && !proxyServer.trim()) {
      setValidation("Enter the proxy server, or turn the proxy off.");
      return;
    }
    if (proxyEnabled && proxyServerChanged && proxyCredentials === "keep") {
      setValidation("Choose replacement credentials or no credentials for the new proxy server.");
      return;
    }
    if (
      proxyEnabled &&
      proxyCredentials === "replace" &&
      (!proxyUsername.trim() || !proxyPassword)
    ) {
      setValidation("Enter both a proxy username and password.");
      return;
    }
    setValidation("");
    const input: ProfileInput = {
      name: name.trim(),
      notes,
      tags: [
        ...new Set(
          tags
            .split(",")
            .map((tag) => tag.trim())
            .filter(Boolean),
        ),
      ],
      engine,
      mode,
      locale: locale.trim(),
      timezone: timezone.trim(),
      viewport: { width, height },
      seed,
      interaction,
      startUrl: startUrl.trim() || "about:blank",
      allowUnattendedWrites: writes,
    };
    if (
      !profile ||
      proxyEnabled !== !!profile.proxy ||
      (proxyEnabled && (proxyServerChanged || proxyCredentials !== "keep"))
    )
      input.proxy = proxyEnabled
        ? {
            server: proxyServer.trim(),
            ...(proxyCredentials === "replace"
              ? { username: proxyUsername.trim(), password: proxyPassword }
              : proxyCredentials === "clear"
                ? { username: "", password: "" }
                : {}),
          }
        : null;
    await onSave(input);
  }

  return (
    <dialog
      ref={dialog}
      className="profile-dialog"
      aria-labelledby="profile-editor-title"
      onCancel={(event) => {
        if (busy) event.preventDefault();
        else onClose();
      }}
      onClose={onClose}
    >
      <form onSubmit={(event) => void submit(event)}>
        <header className="dialog-heading">
          <div>
            <h2 id="profile-editor-title">{profile ? "Edit profile" : "New profile"}</h2>
            <p>A named identity for your browser work.</p>
          </div>
          <button
            type="button"
            className="icon-button"
            aria-label="Close profile editor"
            disabled={busy}
            onClick={onClose}
          >
            <X size={20} />
          </button>
        </header>
        <div className="dialog-body">
          {validation && (
            <div className="inline-error" role="alert">
              {validation}
            </div>
          )}
          <label className="field">
            Profile name
            <input
              autoFocus
              required
              maxLength={PROFILE_NAME_MAX_LENGTH}
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="e.g. Product research"
            />
          </label>
          <div className="form-grid">
            <label className="field">
              Browser engine
              <select
                value={engine}
                onChange={(event) => {
                  setEngine(event.target.value as EngineKind);
                  setValidation("");
                }}
              >
                {engineOptions.map((item) => (
                  <option
                    key={item.id}
                    value={item.id}
                    disabled={!item.available && item.id !== profile?.engine}
                  >
                    {item.name}
                    {!item.available ? " · unavailable" : ""}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              Profile mode
              <select value={mode} onChange={(event) => setMode(event.target.value as ProfileMode)}>
                <option value="persistent">Persistent</option>
                <option value="quick">Quick</option>
                <option value="inspect">Inspect</option>
              </select>
            </label>
          </div>
          <div className={`engine-note ${selectedEngine?.available ? "" : "warning"}`}>
            <Globe2 size={16} />
            <p>
              {selectedEngine?.description || "Choose an installed browser engine."}
              {selectedEngine?.version && <span>Version {selectedEngine.version}</span>}
              {selectedEngine?.reason && <span>{selectedEngine.reason}</span>}
              {creationBlocked && <span>{unavailableNotice}</span>}
            </p>
          </div>
          <label className="field">
            Start page
            <input
              aria-label="Start page"
              aria-describedby="profile-start-page-help"
              maxLength={limits.urlLength}
              value={startUrl}
              onChange={(event) => setStartUrl(event.target.value)}
              placeholder="https://example.com"
              spellCheck={false}
            />
            <span id="profile-start-page-help" className="field-help">
              Use about:blank for an empty tab.
            </span>
          </label>
          <div className="form-grid">
            <label className="field">
              Tags
              <input
                value={tags}
                onChange={(event) => setTags(event.target.value)}
                placeholder="research, client"
              />
              <span className="field-help">Separate tags with commas.</span>
            </label>
            <label className="field">
              Default input pacing
              <select
                aria-label="Default input pacing"
                aria-describedby="profile-pacing-help"
                value={interaction}
                onChange={(event) => setInteraction(event.target.value as InteractionMode)}
              >
                <option value="instant">Fast</option>
                <option value="natural">Natural</option>
              </select>
              <span id="profile-pacing-help" className="field-help">
                Used when no website rule or current-control override applies.
              </span>
            </label>
          </div>
          <details className="form-details">
            <summary>Identity &amp; display</summary>
            <div className="details-fields">
              <div className="form-grid">
                <label className="field">
                  Locale
                  <input
                    minLength={2}
                    maxLength={limits.localeLength}
                    value={locale}
                    onChange={(event) => setLocale(event.target.value)}
                    placeholder="en-US"
                    spellCheck={false}
                    required
                  />
                </label>
                <label className="field">
                  Timezone
                  <input
                    maxLength={limits.timezoneLength}
                    value={timezone}
                    onChange={(event) => setTimezone(event.target.value)}
                    placeholder="Asia/Singapore"
                    spellCheck={false}
                    required
                  />
                </label>
              </div>
              <div className="form-grid">
                <label className="field">
                  Viewport width
                  <input
                    type="number"
                    min={limits.viewportMinWidth}
                    max={limits.viewportMaxWidth}
                    value={width}
                    onChange={(event) => setWidth(Number(event.target.value))}
                    required
                  />
                </label>
                <label className="field">
                  Viewport height
                  <input
                    type="number"
                    min={limits.viewportMinHeight}
                    max={limits.viewportMaxHeight}
                    value={height}
                    onChange={(event) => setHeight(Number(event.target.value))}
                    required
                  />
                </label>
              </div>
              <label className="field">
                {engine === "native-fingerprint" ? "Canvas text seed" : "Identity seed"}
                <input
                  type="number"
                  min={1}
                  max={limits.seedMax}
                  value={seed}
                  onChange={(event) => setSeed(Number(event.target.value))}
                  disabled={engine === "chromium"}
                />
                <span className="field-help">
                  {engine === "native-fingerprint"
                    ? "Keep this seed stable for the same Canvas text rendering. Other device traits stay native."
                    : engine === "fingerprint"
                      ? "Keep this seed stable for the same engine identity."
                      : "Native Chromium retains this device’s rendering identity."}
                </span>
              </label>
            </div>
          </details>
          <details className="form-details" open={proxyEnabled}>
            <summary>
              Proxy connection{proxyEnabled && <span className="badge neutral">Configured</span>}
            </summary>
            <div className="details-fields">
              <label className="checkbox-field">
                <input
                  type="checkbox"
                  checked={proxyEnabled}
                  onChange={(event) => setProxyEnabled(event.target.checked)}
                />
                <span>Use a proxy for this profile</span>
              </label>
              {proxyEnabled && (
                <>
                  <label className="field">
                    Proxy server
                    <input
                      value={proxyServer}
                      onChange={(event) => setProxyServer(event.target.value)}
                      placeholder="http://proxy.example:8080"
                      required={proxyEnabled}
                      spellCheck={false}
                    />
                  </label>
                  <label className="field">
                    Proxy credentials
                    <select
                      value={proxyCredentials}
                      onChange={(event) => {
                        const value = event.target.value;
                        if (value === "keep" || value === "replace" || value === "clear")
                          setProxyCredentials(value);
                      }}
                    >
                      {profile?.proxy && <option value="keep">Keep saved credentials</option>}
                      <option value="replace">Replace credentials</option>
                      <option value="clear">Use no credentials</option>
                    </select>
                  </label>
                  {proxyCredentials === "replace" && (
                    <div className="form-grid">
                      <label className="field">
                        Username
                        <input
                          autoComplete="off"
                          value={proxyUsername}
                          onChange={(event) => setProxyUsername(event.target.value)}
                          required
                        />
                      </label>
                      <label className="field">
                        Password
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={proxyPassword}
                          onChange={(event) => setProxyPassword(event.target.value)}
                          required
                        />
                      </label>
                    </div>
                  )}
                  <div className="field-help">
                    <LockKeyhole size={12} />
                    <span>
                      {profile?.proxy?.hasUsername
                        ? "A username is saved securely."
                        : "No username is saved."}
                    </span>
                    <span>
                      {profile?.proxy?.hasPassword
                        ? "A password is saved securely."
                        : "No password is saved."}
                    </span>
                    <span>
                      {proxyServerChanged && proxyCredentials === "keep"
                        ? " Saved credentials cannot be sent to a different proxy server."
                        : ""}
                    </span>
                  </div>
                </>
              )}
            </div>
          </details>
          <details className="form-details">
            <summary>Notes &amp; operation policy</summary>
            <div className="details-fields">
              <label className="field">
                Notes
                <textarea
                  rows={3}
                  maxLength={4000}
                  value={notes}
                  onChange={(event) => setNotes(event.target.value)}
                  placeholder="What is this identity used for?"
                />
              </label>
              <label className="checkbox-field align-start">
                <input
                  type="checkbox"
                  checked={writes}
                  onChange={(event) => setWrites(event.target.checked)}
                />
                <span>
                  Allow unattended declared writes
                  <small>
                    When enabled, agents may dispatch declared operations without a separate review.
                  </small>
                </span>
              </label>
            </div>
          </details>
        </div>
        <footer className="dialog-footer">
          <span>
            {mode === "quick"
              ? "Website state is disposable."
              : "Website state stays with this profile."}
          </span>
          <div className="button-row">
            <button type="button" className="button secondary" onClick={onClose} disabled={busy}>
              Cancel
            </button>
            <button type="submit" className="button primary" disabled={busy || creationBlocked}>
              {busy ? "Saving…" : profile ? "Save profile" : "Create profile"}
            </button>
          </div>
        </footer>
      </form>
    </dialog>
  );
}
