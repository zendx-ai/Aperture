import { PendingLabel } from "./pending-label";
import { useContext, useEffect, useRef, useState, type FormEvent } from "react";
import { Globe2, LockKeyhole, X } from "lucide-react";
import type {
  BehaviorMode,
  EngineKind,
  EngineStatus,
  GeolocationPolicy,
  HardwareMode,
  IdentityProvenance,
  InteractionMode,
  Profile,
  ProfileInput,
  ProfileEngineStatus,
  Proxy,
  WorkspaceSettings,
} from "../shared/types";
import { COMMAND_LIMITS as limits, PROFILE_NAME_MAX_LENGTH } from "../shared/limits";
import { ClientContext } from "./client";
import { ApiError } from "./request";
import {
  ExitObservation,
  useProxyInventory,
  type ProxySuggestions,
  sameObservation,
  suggestionsFor,
} from "./proxy-inventory";
import { capabilityLabel, qualificationLabel } from "./engine-capabilities";
import { resolveProfileEngine } from "./profile-engine";
import type { ExpectedProfile } from "../shared/commands";
import type { PageLoading } from "../shared/loading.types";
import { cleanLoading, PageLoadingFields } from "./page-loading";
import "./profile-editor.css";

interface Props {
  profile: Profile | null;
  proxies?: Proxy[];
  engines: EngineStatus[];
  profileEngines?: Record<string, ProfileEngineStatus>;
  settings: Pick<
    WorkspaceSettings,
    | "defaultEngine"
    | "defaultInteraction"
    | "defaultHardwareMode"
    | "defaultBehaviorMode"
    | "defaultMatchProxyTimezone"
    | "defaultMatchProxyLocale"
  >;
  busy: boolean;
  onClose: () => void;
  onSave: (
    input: ProfileInput,
    onError: (message: string, error: unknown) => void,
    expectedProfile?: ExpectedProfile,
  ) => Promise<void>;
}

type ProxyCredentials = "keep" | "replace" | "clear";

function formatProxyServer(proxy: Proxy | undefined): string {
  if (!proxy) return "";
  const host =
    proxy.host.includes(":") && !proxy.host.startsWith("[") ? `[${proxy.host}]` : proxy.host;
  return `${proxy.scheme}://${host}:${proxy.port}`;
}

export function ProfileEditor({
  profile,
  proxies = [],
  engines,
  profileEngines,
  settings,
  busy,
  onClose,
  onSave,
}: Props) {
  const client = useContext(ClientContext);
  const groups = client?.state?.groups ?? [];
  const dialog = useRef<HTMLDialogElement>(null);
  const [activeSection, setActiveSection] = useState("profile-basics-heading");
  const nameInput = useRef<HTMLInputElement>(null);
  const ipField = useRef<HTMLInputElement>(null);
  const [ipError, setIpError] = useState("");
  const [failedCheck, setFailedCheck] = useState<{
    evidence: string;
    message: string;
  }>();
  const [name, setName] = useState(profile?.name ?? "");
  const [notes, setNotes] = useState(profile?.notes ?? "");
  const [tags, setTags] = useState(profile?.tags.join(", ") ?? "");
  const [groupId, setGroupId] = useState<string>(profile?.groupId ?? "");
  const [addingGroup, setAddingGroup] = useState(false);
  const [creatingGroup, setCreatingGroup] = useState(false);
  const groupChoice = useRef<HTMLSelectElement>(null);
  const [saveTemplateOpen, setSaveTemplateOpen] = useState(false);
  const [templateName, setTemplateName] = useState(profile ? `${profile.name} template` : "");
  const [savingTemplate, setSavingTemplate] = useState(false);
  const [engine, setEngine] = useState<EngineKind>(profile?.engine ?? settings.defaultEngine);
  const [initialLoading] = useState<PageLoading>(profile?.pageLoading ?? {});
  const [loadingDraft, setLoadingDraft] = useState<PageLoading>();
  const [locale, setLocale] = useState(profile?.locale ?? "en-US");
  const [timezone, setTimezone] = useState(
    profile?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone,
  );
  const [localeSource, setLocaleSource] = useState<"proxy" | "manual" | "unknown">(
    profile?.identitySources?.locale ?? (profile ? "unknown" : "manual"),
  );
  const [timezoneSource, setTimezoneSource] = useState<"proxy" | "manual" | "unknown">(
    profile?.identitySources?.timezone ?? (profile ? "unknown" : "manual"),
  );
  const [offer, setOffer] = useState<ProxySuggestions>();
  const [appliedFrom, setAppliedFrom] = useState<Proxy>();
  const checkSeqRef = useRef(0);
  const [suggestedZonePick, setSuggestedZonePick] = useState("");
  const [strictProxy, setStrictProxy] = useState(profile?.strictProxy ?? false);
  const [requireExitIp, setRequireExitIp] = useState(Boolean(profile?.expectedProxyIp));
  const [expectedProxyIp, setExpectedProxyIp] = useState(profile?.expectedProxyIp ?? "");
  const [matchProxyTimezone, setMatchProxyTimezone] = useState(
    profile ? Boolean(profile.matchProxyTimezone) : (settings.defaultMatchProxyTimezone ?? false),
  );
  const [matchProxyLocale, setMatchProxyLocale] = useState(
    profile ? Boolean(profile.matchProxyLocale) : (settings.defaultMatchProxyLocale ?? false),
  );
  const [geoMode, setGeoMode] = useState<"auto" | "deny" | "manual">(
    profile?.geolocation?.mode ?? "auto",
  );
  const [geoLat, setGeoLat] = useState(
    profile?.geolocation?.latitude !== undefined ? String(profile.geolocation.latitude) : "",
  );
  const [geoLon, setGeoLon] = useState(
    profile?.geolocation?.longitude !== undefined ? String(profile.geolocation.longitude) : "",
  );
  const [geoAcc, setGeoAcc] = useState(
    profile?.geolocation?.accuracy !== undefined ? String(profile.geolocation.accuracy) : "100",
  );
  const [width, setWidth] = useState(profile?.viewport.width ?? 1440);
  const [height, setHeight] = useState(profile?.viewport.height ?? 900);
  const [seed, setSeed] = useState(profile?.seed ?? Math.floor(Math.random() * 999999) + 1);
  const [interaction, setInteraction] = useState<InteractionMode>(
    profile?.interaction ?? settings.defaultInteraction,
  );
  const [behaviorMode, setBehaviorMode] = useState<BehaviorMode>(
    profile ? (profile.behaviorMode ?? "standard") : (settings.defaultBehaviorMode ?? "standard"),
  );
  const [hardwareMode, setHardwareMode] = useState<HardwareMode>(
    profile ? (profile.hardwareMode ?? "native") : (settings.defaultHardwareMode ?? "native"),
  );
  const [startUrl, setStartUrl] = useState(profile?.startUrl ?? "about:blank");
  const [writes, setWrites] = useState(profile?.allowUnattendedWrites ?? false);
  const [proxyEnabled, setProxyEnabled] = useState(!!profile?.proxyId);
  const [selectedProxyId, setSelectedProxyId] = useState<string>(profile?.proxyId ?? "__new__");
  const inventory = useProxyInventory(
    proxies,
    client?.state?.proxyCount ?? proxies.length,
    proxyEnabled && selectedProxyId !== "__new__" ? selectedProxyId : undefined,
  );
  const availableProxies = inventory.proxies;
  const activeProxy =
    selectedProxyId && selectedProxyId !== "__new__"
      ? availableProxies.find((item) => item.id === selectedProxyId)
      : undefined;
  const evidence =
    activeProxy && JSON.stringify([activeProxy.id, activeProxy.revision, activeProxy.lastCheck]);
  const checkError = failedCheck && failedCheck.evidence === evidence ? failedCheck.message : "";
  const [reviewed, setReviewed] = useState(activeProxy);
  // An assigned proxy outside the summary resolves asynchronously. Freeze
  // the first reviewed revision until the operator explicitly selects again.
  useEffect(() => {
    if (activeProxy && !reviewed) setReviewed(activeProxy);
  }, [activeProxy, reviewed]);
  const connection = reviewed ?? activeProxy;
  const proxyChanged =
    proxyEnabled && !!activeProxy && connection?.revision !== activeProxy.revision;
  const activeProxyServer = formatProxyServer(connection);
  const [editedServer, setProxyServer] = useState<string>();
  const proxyServer = editedServer ?? activeProxyServer;
  const [editedCredentials, setProxyCredentials] = useState<ProxyCredentials>();
  const proxyCredentials =
    editedCredentials ?? (connection?.hasUsername || connection?.hasPassword ? "keep" : "clear");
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
  const proxyServerChanged =
    selectedProxyId === "__new__"
      ? !!proxyServer.trim()
      : !!activeProxy && proxyServer.trim() !== activeProxyServer;

  const proxyUnresolved = proxyEnabled && selectedProxyId !== "__new__" && !activeProxy;
  const proxyCredentialsUnchanged =
    proxyCredentials === "keep" ||
    (proxyCredentials === "clear" && !activeProxy?.hasUsername && !activeProxy?.hasPassword);
  const proxyConfigChanged = proxyServerChanged || !proxyCredentialsUnchanged;

  const suggestions = proxyChanged ? undefined : suggestionsFor(activeProxy, offer);
  const usesSuggestion = localeSource === "proxy" || timezoneSource === "proxy";
  const staleSuggestion =
    !!appliedFrom && usesSuggestion && !sameObservation(activeProxy, appliedFrom);
  const checking = !!activeProxy && !!client?.pendingTarget({ proxyId: activeProxy.id });
  async function checkConnection(proxyId: string) {
    if (!client) return;
    const seq = ++checkSeqRef.current;
    setOffer(undefined);
    setFailedCheck(undefined);
    const res = await client.execute(
      { type: "proxy.check", proxyId },
      {
        onError: (message) => {
          if (checkSeqRef.current === seq && evidence) setFailedCheck({ evidence, message });
        },
      },
    );
    if (checkSeqRef.current !== seq || !res) return;
    const sug = res.data.suggestions ?? null;
    setOffer({ proxy: res.data.proxy, suggestions: res.data.suggestions });
    if (sug?.timezones.length) setSuggestedZonePick(sug.timezones[0]);
  }

  function resetCheck() {
    checkSeqRef.current += 1;
    setOffer(undefined);
    setFailedCheck(undefined);
  }

  function selectConnection(id: string) {
    resetCheck();
    if (localeSource === "proxy") setLocaleSource("unknown");
    if (timezoneSource === "proxy") setTimezoneSource("unknown");
    setSelectedProxyId(id);
    setReviewed(availableProxies.find((item) => item.id === id));
    setProxyServer(undefined);
    setProxyCredentials(undefined);
    setProxyUsername("");
    setProxyPassword("");
    setValidation("");
  }

  useEffect(() => {
    const node = dialog.current!;
    node.showModal();
    nameInput.current?.focus();
  }, []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (addingGroup) return;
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
    if (proxyChanged || staleSuggestion) return;
    if (proxyUnresolved) {
      setValidation("Wait for the saved proxy to load, or choose another proxy.");
      return;
    }
    if (requireExitIp && !proxyEnabled) {
      setValidation("Keep the proxy enabled or turn off the fixed exit IP requirement first.");
      return;
    }
    if (requireExitIp && !expectedProxyIp.trim()) {
      setIpError("Enter the fixed exit IP assigned by your provider.");
      ipField.current?.focus();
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
    let geolocation: GeolocationPolicy | null = null;
    if (geoMode === "manual") {
      const latitude = Number(geoLat);
      const longitude = Number(geoLon);
      const accuracy = geoAcc.trim() ? Number(geoAcc) : undefined;
      if (
        !Number.isFinite(latitude) ||
        !Number.isFinite(longitude) ||
        latitude < -90 ||
        latitude > 90 ||
        longitude < -180 ||
        longitude > 180
      ) {
        setValidation("Manual geolocation requires valid latitude and longitude.");
        return;
      }
      if (
        accuracy !== undefined &&
        (!Number.isFinite(accuracy) || accuracy <= 0 || accuracy > 100000)
      ) {
        setValidation("Geolocation accuracy must be between 1 and 100000 meters.");
        return;
      }
      geolocation = {
        mode: "manual",
        latitude,
        longitude,
        ...(accuracy !== undefined ? { accuracy } : {}),
      };
    } else if (geoMode === "deny") {
      geolocation = { mode: "deny" };
    } else if (profile?.geolocation) {
      geolocation = { mode: "auto" };
    }
    setValidation("");
    const identitySources: IdentityProvenance = {
      locale: localeSource,
      timezone: timezoneSource,
    };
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
      locale: locale.trim(),
      timezone: timezone.trim(),
      viewport: { width, height },
      seed,
      interaction,
      hardwareMode: engine === "fingerprint" ? "native" : hardwareMode,
      behaviorMode,
      startUrl: startUrl.trim() || "about:blank",
      allowUnattendedWrites: writes,
      identitySources,
      proxyGuard: {
        assignedId: profile?.proxyId ?? undefined,
        expectedProxyIp: profile?.expectedProxyIp,
        selectedId: proxyEnabled ? connection?.id : undefined,
        revision: proxyEnabled ? connection?.revision : undefined,
        check: proxyEnabled && usesSuggestion ? (appliedFrom?.lastCheck ?? undefined) : undefined,
      },
    };
    if (!profile || (profile.groupId ?? "") !== groupId) {
      input.groupId = groupId || null;
    }
    if (!proxyEnabled) {
      if (strictProxy) {
        setValidation("Disable strict proxy country verification before removing the proxy.");
        return;
      }
      if (localeSource === "proxy") {
        identitySources.locale = "unknown";
      }
      if (timezoneSource === "proxy") {
        identitySources.timezone = "unknown";
      }
    }
    if (!profile || strictProxy !== profile.strictProxy) {
      input.strictProxy = strictProxy;
    }
    const exitIp = requireExitIp ? expectedProxyIp.trim() : null;
    if (exitIp !== (profile?.expectedProxyIp ?? null)) {
      input.expectedProxyIp = exitIp;
    }
    if (proxyEnabled) {
      if (!profile || matchProxyTimezone !== Boolean(profile.matchProxyTimezone)) {
        input.matchProxyTimezone = matchProxyTimezone;
      }
      if (!profile || matchProxyLocale !== Boolean(profile.matchProxyLocale)) {
        input.matchProxyLocale = matchProxyLocale;
      }
    } else if (profile?.matchProxyTimezone || profile?.matchProxyLocale) {
      input.matchProxyTimezone = false;
      input.matchProxyLocale = false;
    }
    if (geolocation !== null) {
      input.geolocation = geolocation;
    } else if (profile?.geolocation) {
      input.geolocation = null;
    }
    if (!proxyEnabled) {
      if (profile?.proxyId) input.proxyId = null;
    } else if (selectedProxyId !== "__new__" && activeProxy && !proxyConfigChanged) {
      if (!profile || profile.proxyId !== selectedProxyId) {
        input.proxyId = selectedProxyId;
      }
    } else {
      if (proxyCredentials === "replace") {
        const rawServer = proxyServer.trim();
        const schemeMatch = rawServer.match(/^([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)(.*)$/);
        const creds = `${encodeURIComponent(proxyUsername.trim())}:${encodeURIComponent(proxyPassword)}@`;
        input.proxyLine = schemeMatch
          ? `${schemeMatch[1]}${creds}${schemeMatch[2]}`
          : `http://${creds}${rawServer}`;
      } else {
        input.proxyLine = proxyServer.trim();
      }
    }
    let expected: ExpectedProfile | undefined;
    if (loadingDraft) {
      input.pageLoading = cleanLoading(loadingDraft);
      if (profile) {
        const original = availableProxies.find((item) => item.id === profile.proxyId);
        if (profile.proxyId && !original) {
          setValidation("Load the saved connection before changing page loading.");
          return;
        }
        expected = {
          id: profile.id,
          updatedAt: profile.updatedAt,
          proxyId: profile.proxyId ?? undefined,
          proxyRevision: original?.revision,
        };
      }
    }
    await onSave(
      input,
      (message, error) => {
        if (error instanceof ApiError && error.field === "input.expectedProxyIp") {
          setIpError(message);
          ipField.current?.focus();
          return;
        }
        setValidation(message);
      },
      expected,
    );
  }

  return (
    <dialog
      ref={dialog}
      className="profile-dialog profile-editor"
      aria-labelledby="profile-editor-title"
      onCancel={onClose}
      onClose={onClose}
    >
      <form onSubmit={(event) => void submit(event)}>
        <header className="dialog-heading">
          <div>
            <h2 id="profile-editor-title">{profile ? "Edit profile" : "New profile"}</h2>
            <p>Choose how this browser starts and connects.</p>
          </div>
          <button
            type="button"
            className="icon-button"
            aria-label="Close profile editor"
            onClick={onClose}
          >
            <X size={20} aria-hidden="true" />
          </button>
        </header>
        <nav aria-label="Profile sections" className="profile-section-links">
          {[
            ["profile-basics-heading", "Details"],
            ["profile-browser-heading", "Browser"],
            ["profile-loading", "Page loading"],
            ["profile-display-options", "Identity"],
            ["profile-proxy-options", "Proxy & IP"],
            ["profile-notes-options", "Notes"],
          ].map(([id, label]) => (
            <button
              key={id}
              type="button"
              aria-controls={id}
              aria-current={activeSection === id ? "location" : undefined}
              onClick={() => {
                const el = document.getElementById(id);
                if (!el) return;
                if (el instanceof HTMLDetailsElement) el.open = true;
                const target = el.querySelector("summary") ?? el;
                target.focus({ preventScroll: true });
                target.scrollIntoView({ block: "start", behavior: "instant" });
              }}
            >
              {label}
            </button>
          ))}
        </nav>
        <div
          className="dialog-body"
          onFocusCapture={(event) => {
            const section = event.target.closest("details[id],section[aria-labelledby]");
            const id = section?.id || section?.getAttribute("aria-labelledby");
            if (id)
              setActiveSection(id === "profile-input-heading" ? "profile-browser-heading" : id);
          }}
        >
          <section className="profile-editor-section" aria-labelledby="profile-basics-heading">
            <h3 id="profile-basics-heading" tabIndex={-1}>
              Profile details
            </h3>
            <label className="field">
              Profile name
              <input
                ref={nameInput}
                required
                maxLength={PROFILE_NAME_MAX_LENGTH}
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder="e.g. Product research"
              />
            </label>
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
                  aria-label="Tags"
                  aria-describedby="profile-tags-help"
                  value={tags}
                  onChange={(event) => setTags(event.target.value)}
                  placeholder="research, client"
                />
                <span id="profile-tags-help" className="field-help">
                  Separate tags with commas.
                </span>
              </label>
              <label className="field">
                Group
                <select
                  ref={groupChoice}
                  aria-label="Group"
                  value={addingGroup ? "new" : groupId}
                  disabled={busy || creatingGroup}
                  onChange={(event) => {
                    const choice = event.target.value;
                    setAddingGroup(choice === "new");
                    if (choice !== "new") setGroupId(choice);
                  }}
                >
                  <option value="">Ungrouped</option>
                  {groups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                  {client && <option value="new">New group…</option>}
                </select>
              </label>
            </div>
            {addingGroup && client && (
              <NewGroup
                busy={creatingGroup}
                onCancel={() => {
                  setAddingGroup(false);
                  groupChoice.current?.focus();
                }}
                onCreate={async (name, onError) => {
                  if (creatingGroup) return;
                  setCreatingGroup(true);
                  const saved = await client.execute(
                    { type: "group.create", input: { name } },
                    { onError },
                  );
                  setCreatingGroup(false);
                  if (saved?.data.group) {
                    setGroupId(saved.data.group.id);
                    setAddingGroup(false);
                    requestAnimationFrame(() => groupChoice.current?.focus());
                  } else if (saved)
                    onError("No group was returned. Check the group list before retrying.");
                }}
              />
            )}
          </section>
          <section className="profile-editor-section" aria-labelledby="profile-browser-heading">
            <h3 id="profile-browser-heading" tabIndex={-1}>
              Browser
            </h3>
            <label className="field">
              Browser engine
              <select
                aria-describedby="profile-engine-description"
                value={engine}
                onChange={(event) => {
                  const next = event.target.value as EngineKind;
                  setEngine(next);
                  if (next === "fingerprint") {
                    setHardwareMode("native");
                  }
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
            <div
              className={`engine-note profile-engine-card ${selectedEngine?.available ? "" : "warning"}`}
            >
              <Globe2 size={16} aria-hidden="true" />
              <div className="profile-engine-content">
                <div className="profile-engine-status">
                  <strong>{selectedEngine?.available ? "Available" : "Unavailable"}</strong>
                  {selectedEngine?.qualification && (
                    <span>{qualificationLabel(selectedEngine.qualification)}</span>
                  )}
                </div>
                <p id="profile-engine-description">
                  {selectedEngine?.description || "Choose an installed browser engine."}
                </p>
                {selectedEngine?.reason && <p>{selectedEngine.reason}</p>}
                {creationBlocked && <p>{unavailableNotice}</p>}
                {selectedEngine?.version && (
                  <span className="profile-engine-version">Version {selectedEngine.version}</span>
                )}
                {!!selectedEngine?.capabilities.length && (
                  <details className="profile-engine-capabilities">
                    <summary>Engine capabilities</summary>
                    <ul>
                      {selectedEngine.capabilities.map((capability) => (
                        <li key={capability}>{capabilityLabel(capability)}</li>
                      ))}
                    </ul>
                  </details>
                )}
              </div>
            </div>
          </section>
          <section className="profile-editor-section" aria-labelledby="profile-input-heading">
            <h3 id="profile-input-heading">Browser input</h3>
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
            <label className="field">
              Behavioral simulation
              <select
                aria-label="Behavioral simulation"
                aria-describedby="profile-behavior-help"
                value={behaviorMode}
                onChange={(event) => setBehaviorMode(event.target.value as BehaviorMode)}
              >
                <option value="standard">Standard natural cadence</option>
                <option value="human">Human persona (seeded motor kinematics)</option>
              </select>
              <span id="profile-behavior-help" className="field-help">
                Applies seeded minimum-jerk motion, edge entry, rollover, and IME composition when
                Natural pacing is active. Does not alter IP or server account correlation.
              </span>
            </label>
          </section>
          <PageLoadingFields config={loadingDraft ?? initialLoading} change={setLoadingDraft} />
          <details className="form-details" id="profile-display-options">
            <summary>Identity &amp; display</summary>
            <div className="details-fields">
              <div className="form-grid">
                <label className="field">
                  Locale
                  <input
                    minLength={2}
                    maxLength={limits.localeLength}
                    value={locale}
                    onChange={(event) => {
                      setLocale(event.target.value);
                      setLocaleSource("manual");
                    }}
                    placeholder="en-US"
                    spellCheck={false}
                    required
                  />
                  <span className="field-help">Source: {localeSource}</span>
                </label>
                <label className="field">
                  Timezone
                  <input
                    maxLength={limits.timezoneLength}
                    value={timezone}
                    onChange={(event) => {
                      setTimezone(event.target.value);
                      setTimezoneSource("manual");
                    }}
                    placeholder="Asia/Singapore"
                    spellCheck={false}
                    required
                  />
                  <span className="field-help">Source: {timezoneSource}</span>
                </label>
              </div>
              <label className="field">
                Geolocation policy
                <select
                  value={geoMode}
                  onChange={(event) => setGeoMode(event.target.value as "auto" | "deny" | "manual")}
                >
                  <option value="auto">
                    {proxyEnabled ? "Default deny (proxied profile)" : "Browser default"}
                  </option>
                  <option value="deny">Always deny geolocation</option>
                  <option value="manual">Manual coordinates</option>
                </select>
              </label>
              {geoMode === "manual" && (
                <div className="form-grid">
                  <label className="field">
                    Latitude
                    <input
                      type="number"
                      step="any"
                      min={-90}
                      max={90}
                      value={geoLat}
                      onChange={(e) => setGeoLat(e.target.value)}
                      required
                    />
                  </label>
                  <label className="field">
                    Longitude
                    <input
                      type="number"
                      step="any"
                      min={-180}
                      max={180}
                      value={geoLon}
                      onChange={(e) => setGeoLon(e.target.value)}
                      required
                    />
                  </label>
                  <label className="field">
                    Accuracy (m)
                    <input
                      type="number"
                      min={1}
                      max={100000}
                      value={geoAcc}
                      onChange={(e) => setGeoAcc(e.target.value)}
                    />
                  </label>
                </div>
              )}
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
                Hardware profile
                <select
                  aria-label="Hardware profile"
                  value={engine === "fingerprint" ? "native" : hardwareMode}
                  disabled={engine === "fingerprint"}
                  onChange={(event) => setHardwareMode(event.target.value as HardwareMode)}
                >
                  <option value="native">Native host hardware</option>
                  <option value="same-class">
                    Same-class coherence (seeded display &amp; CPU)
                  </option>
                </select>
                <span className="field-help">
                  {engine === "fingerprint"
                    ? "Linux worker uses its own fixed Xvfb/SwiftShader hardware identity."
                    : "Aligns headless OS display buckets and host-bounded core count; shared GPU math and system fonts remain host-authentic."}
                </span>
              </label>
              <label className="field">
                {engine === "native-fingerprint" ? "Canvas text seed" : "Identity seed"}
                <input
                  type="number"
                  min={1}
                  max={limits.seedMax}
                  value={seed}
                  onChange={(event) => setSeed(Number(event.target.value))}
                  disabled={
                    engine === "chromium" &&
                    hardwareMode !== "same-class" &&
                    behaviorMode !== "human"
                  }
                />
                <span className="field-help">
                  {engine === "native-fingerprint"
                    ? "Keep this seed stable for the same Canvas text rendering and optional same-class/persona traits."
                    : engine === "fingerprint"
                      ? "Keep this seed stable for the same worker and optional persona identity."
                      : hardwareMode === "same-class" || behaviorMode === "human"
                        ? "Seed deterministically drives your same-class hardware buckets and human motor persona."
                        : "Native Chromium preserves host identity; enable Same-class hardware or Human persona to use this seed."}
                </span>
              </label>
            </div>
          </details>
          <details
            className="form-details"
            id="profile-proxy-options"
            open={proxyEnabled || strictProxy || requireExitIp}
          >
            <summary>
              Proxy connection
              {proxyEnabled && (
                <span className="badge neutral">
                  {requireExitIp ? "Fixed IP check" : "Configured"}
                </span>
              )}
            </summary>
            <div className="details-fields">
              <label className="checkbox-field">
                <input
                  type="checkbox"
                  checked={proxyEnabled}
                  onChange={(event) => {
                    const enabled = event.target.checked;
                    resetCheck();
                    setProxyEnabled(enabled);
                    setValidation("");
                    if (!enabled) {
                      setMatchProxyTimezone(false);
                      setMatchProxyLocale(false);
                      if (localeSource === "proxy") setLocaleSource("unknown");
                      if (timezoneSource === "proxy") setTimezoneSource("unknown");
                    }
                  }}
                />
                <span>Use a proxy for this profile</span>
              </label>
              {!proxyEnabled && strictProxy && (
                <label className="checkbox-field align-start">
                  <input
                    type="checkbox"
                    checked={strictProxy}
                    onChange={(event) => setStrictProxy(event.target.checked)}
                  />
                  <span>
                    Strict proxy country verification
                    <small>Disable strict verification before removing this profile’s proxy.</small>
                  </span>
                </label>
              )}
              {proxyEnabled && (
                <>
                  <label className="field">
                    Saved proxy
                    <select
                      value={selectedProxyId}
                      onChange={(event) => selectConnection(event.target.value)}
                    >
                      {proxyUnresolved && (
                        <option value={selectedProxyId}>Loading saved proxy…</option>
                      )}
                      {availableProxies.map((item) => (
                        <option key={item.id} value={item.id}>
                          {item.name} · {formatProxyServer(item)}
                          {item.hasPassword || item.hasUsername ? " · Auth" : ""}
                        </option>
                      ))}
                      <option value="__new__">Create from proxy line…</option>
                    </select>
                  </label>
                  {proxyChanged && (
                    <div className="inline-error" role="alert">
                      The saved connection changed while you were editing. Review the new server and
                      re-enter any credentials.{" "}
                      <button
                        className="text-button"
                        type="button"
                        onClick={() => selectConnection(selectedProxyId)}
                      >
                        Review updated connection
                      </button>
                    </div>
                  )}
                  {(inventory.truncated || inventory.loading) && (
                    <button
                      className="text-button"
                      type="button"
                      disabled={inventory.loading}
                      onClick={inventory.loadAll}
                    >
                      {inventory.loading ? "Loading saved proxies…" : "Load all saved proxies"}
                    </button>
                  )}
                  {(inventory.error || (proxyUnresolved && !inventory.loading)) && (
                    <p className="inline-error" role="alert">
                      {inventory.error ||
                        "This saved proxy is unavailable. Choose a different connection."}{" "}
                      {inventory.error && (
                        <button
                          type="button"
                          className="text-button"
                          disabled={inventory.loading}
                          onClick={inventory.retry}
                        >
                          Retry loading
                        </button>
                      )}
                    </p>
                  )}
                  <label className="field">
                    Proxy server
                    <input
                      value={proxyServer}
                      disabled={proxyUnresolved || proxyChanged}
                      onChange={(event) => {
                        resetCheck();
                        if (localeSource === "proxy") setLocaleSource("unknown");
                        if (timezoneSource === "proxy") setTimezoneSource("unknown");
                        setProxyServer(event.target.value);
                        setProxyUsername("");
                        setProxyPassword("");
                      }}
                      placeholder="http://proxy.example:8080 or user:pass@host:port"
                      required={proxyEnabled}
                      spellCheck={false}
                    />
                  </label>
                  <label className="field">
                    Proxy credentials
                    <select
                      value={proxyCredentials}
                      disabled={proxyUnresolved || proxyChanged}
                      onChange={(event) => {
                        const value = event.target.value;
                        if (value === "keep" || value === "replace" || value === "clear") {
                          resetCheck();
                          if (value !== "keep") {
                            if (localeSource === "proxy") setLocaleSource("unknown");
                            if (timezoneSource === "proxy") setTimezoneSource("unknown");
                          }
                          setProxyCredentials(value);
                          setProxyUsername("");
                          setProxyPassword("");
                        }
                      }}
                    >
                      {activeProxy && <option value="keep">Keep saved credentials</option>}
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
                          onChange={(event) => {
                            resetCheck();
                            if (localeSource === "proxy") setLocaleSource("unknown");
                            if (timezoneSource === "proxy") setTimezoneSource("unknown");
                            setProxyUsername(event.target.value);
                          }}
                          required
                        />
                      </label>
                      <label className="field">
                        Password
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={proxyPassword}
                          onChange={(event) => {
                            resetCheck();
                            if (localeSource === "proxy") setLocaleSource("unknown");
                            if (timezoneSource === "proxy") setTimezoneSource("unknown");
                            setProxyPassword(event.target.value);
                          }}
                          required
                        />
                      </label>
                    </div>
                  )}
                  <div className="field-help">
                    <LockKeyhole size={12} />
                    <span>
                      {activeProxy?.hasUsername
                        ? "A username is saved securely."
                        : "No username is saved."}
                    </span>
                    <span>
                      {activeProxy?.hasPassword
                        ? "A password is saved securely."
                        : "No password is saved."}
                    </span>
                    <span>
                      {selectedProxyId !== "__new__" &&
                      proxyServerChanged &&
                      proxyCredentials === "keep"
                        ? " Saved credentials cannot be sent to a different proxy server."
                        : ""}
                    </span>
                  </div>
                </>
              )}
              {(proxyEnabled || requireExitIp) && (
                <label className="checkbox-field align-start">
                  <input
                    type="checkbox"
                    aria-label="Require a fixed exit IP"
                    aria-describedby="fixed-exit-help"
                    checked={requireExitIp}
                    onChange={(event) => {
                      setRequireExitIp(event.target.checked);
                      setIpError("");
                      setValidation("");
                    }}
                  />
                  <span>
                    Require a fixed exit IP
                    <small id="fixed-exit-help">
                      {proxyEnabled
                        ? "Check once before each launch or reopen. A failed or mismatched check blocks launch. Later IP changes won’t stop a running browser."
                        : `Keep the proxy enabled or turn off this requirement to remove ${expectedProxyIp || "the fixed IP"}.`}
                    </small>
                  </span>
                </label>
              )}
              {proxyEnabled && requireExitIp && (
                <div className="field">
                  <label htmlFor="expected-exit-ip">Expected exit IP</label>
                  <input
                    ref={ipField}
                    id="expected-exit-ip"
                    type="text"
                    placeholder="203.0.113.24 or 2001:db8::24"
                    value={expectedProxyIp}
                    required
                    autoComplete="off"
                    spellCheck={false}
                    onChange={(event) => {
                      setExpectedProxyIp(event.target.value);
                      setIpError("");
                    }}
                    aria-invalid={!!ipError}
                    aria-describedby={
                      ipError ? "fixed-exit-error fixed-exit-help" : "fixed-exit-help"
                    }
                  />
                  {ipError && (
                    <span className="error-text" id="fixed-exit-error" role="alert">
                      {ipError}
                    </span>
                  )}
                </div>
              )}
              {proxyEnabled && !proxyChanged && activeProxy && client && (
                <div className="proxy-check-controls">
                  <button
                    type="button"
                    className="button secondary small"
                    disabled={proxyConfigChanged || checking}
                    onClick={() => void checkConnection(activeProxy.id)}
                  >
                    {checking ? "Checking…" : "Check proxy"}
                  </button>
                  {proxyConfigChanged ? (
                    <small className="muted">Save connection changes before checking.</small>
                  ) : checking ? (
                    <span role="status">Waiting for the exit address…</span>
                  ) : checkError ? (
                    <div role="alert" className="inline-error">
                      {checkError}
                    </div>
                  ) : (
                    <ExitObservation
                      proxy={activeProxy}
                      expected={requireExitIp && !ipError ? expectedProxyIp.trim() : undefined}
                      draft={expectedProxyIp.trim() !== profile?.expectedProxyIp}
                    />
                  )}
                </div>
              )}
              {proxyEnabled && (
                <>
                  <label className="checkbox-field align-start">
                    <input
                      type="checkbox"
                      checked={strictProxy}
                      onChange={(event) => setStrictProxy(event.target.checked)}
                    />
                    <span>
                      Strict proxy country verification
                      <small>
                        Verify exit country at every launch against the accepted country on the
                        proxy’s current revision.
                      </small>
                    </span>
                  </label>
                  <label className="checkbox-field align-start">
                    <input
                      type="checkbox"
                      checked={matchProxyTimezone}
                      onChange={(event) => setMatchProxyTimezone(event.target.checked)}
                    />
                    <span>
                      Match proxy timezone at launch
                      <small>
                        Applies the echo endpoint’s timezone (when configured) or the country’s
                        primary IANA zone ephemerally at launch without overwriting the saved
                        profile.
                      </small>
                    </span>
                  </label>
                  <label className="checkbox-field align-start">
                    <input
                      type="checkbox"
                      checked={matchProxyLocale}
                      onChange={(event) => setMatchProxyLocale(event.target.checked)}
                    />
                    <span>
                      Match proxy locale &amp; Intl formatting at launch
                      <small>
                        Applies the exit country’s likely BCP-47 locale (number, date, currency, and
                        collation formatting, navigator.language, and Accept-Language). OS-installed
                        fonts stay host-authentic.
                      </small>
                    </span>
                  </label>
                  {!proxyChanged && staleSuggestion && (
                    <div className="inline-error" role="alert">
                      The check supporting the suggested settings changed. Review the locale and
                      timezone before saving.{" "}
                      <button
                        className="text-button"
                        type="button"
                        onClick={() => {
                          if (localeSource === "proxy") setLocaleSource("manual");
                          if (timezoneSource === "proxy") setTimezoneSource("manual");
                          setAppliedFrom(undefined);
                        }}
                      >
                        Keep as manual settings
                      </button>
                    </div>
                  )}
                  {suggestions && !staleSuggestion && (
                    <div className="engine-note" role="status">
                      <div>
                        <strong>Suggested for {suggestions.country}</strong>
                        <div className="button-row">
                          {suggestions.timezones.length === 1 && (
                            <button
                              type="button"
                              className="button secondary small"
                              onClick={() => {
                                setTimezone(suggestions.timezones[0]);
                                setTimezoneSource("proxy");
                                setAppliedFrom(activeProxy);
                              }}
                            >
                              Use timezone {suggestions.timezones[0]}
                            </button>
                          )}
                          {suggestions.timezones.length > 1 && (
                            <>
                              <select
                                aria-label="Suggested timezone"
                                value={suggestedZonePick}
                                onChange={(e) => setSuggestedZonePick(e.target.value)}
                              >
                                {suggestions.timezones.map((tz) => (
                                  <option key={tz} value={tz}>
                                    {tz}
                                  </option>
                                ))}
                              </select>
                              <button
                                type="button"
                                className="button secondary small"
                                onClick={() => {
                                  if (suggestedZonePick) {
                                    setTimezone(suggestedZonePick);
                                    setTimezoneSource("proxy");
                                    setAppliedFrom(activeProxy);
                                  }
                                }}
                              >
                                Apply timezone
                              </button>
                            </>
                          )}
                          {suggestions.locale && (
                            <button
                              type="button"
                              className="button secondary small"
                              onClick={() => {
                                if (suggestions.locale) {
                                  setLocale(suggestions.locale);
                                  setLocaleSource("proxy");
                                  setAppliedFrom(activeProxy);
                                }
                              }}
                            >
                              Use locale {suggestions.locale}
                            </button>
                          )}
                        </div>
                      </div>
                    </div>
                  )}
                </>
              )}
            </div>
          </details>
          <details className="form-details" id="profile-notes-options">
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
          {validation ? (
            <div className="inline-error" role="alert">
              {validation}
            </div>
          ) : (
            <span>Website state stays with this profile.</span>
          )}
          <div className="button-row wrap">
            {profile && client && !saveTemplateOpen && (
              <button
                type="button"
                className="button quiet"
                disabled={busy}
                onClick={() => {
                  setTemplateName(`${name.trim() || profile.name} template`);
                  setSaveTemplateOpen(true);
                }}
              >
                Save as template
              </button>
            )}
            {profile && client && saveTemplateOpen && (
              <div className="button-row">
                <input
                  aria-label="Template name"
                  placeholder="Template name"
                  maxLength={100}
                  value={templateName}
                  onChange={(e) => setTemplateName(e.target.value)}
                />
                <button
                  type="button"
                  className="button small secondary"
                  onClick={() => setSaveTemplateOpen(false)}
                >
                  Cancel
                </button>
                <button
                  type="button"
                  className="button small primary"
                  disabled={savingTemplate || !templateName.trim()}
                  onClick={async () => {
                    setSavingTemplate(true);
                    try {
                      const res = await client.execute(
                        {
                          type: "template.create",
                          input: { name: templateName.trim(), fromProfileId: profile.id },
                        },
                        { success: `Saved template ${templateName.trim()}.` },
                      );
                      if (res?.data.template) setSaveTemplateOpen(false);
                    } finally {
                      setSavingTemplate(false);
                    }
                  }}
                >
                  Save template
                </button>
              </div>
            )}
            <button type="button" className="button secondary" onClick={onClose}>
              Cancel
            </button>
            <button
              type="submit"
              className="button primary"
              disabled={
                busy ||
                addingGroup ||
                creationBlocked ||
                proxyUnresolved ||
                proxyChanged ||
                staleSuggestion
              }
            >
              <PendingLabel
                type={profile ? "profile.update" : "profile.create"}
                target={profile ? { profileId: profile.id } : { newProfile: true }}
              >
                {busy ? "Saving…" : profile ? "Save profile" : "Create profile"}
              </PendingLabel>
            </button>
          </div>
        </footer>
      </form>
    </dialog>
  );
}

function NewGroup({
  busy,
  onCancel,
  onCreate,
}: {
  busy: boolean;
  onCancel: () => void;
  onCreate: (name: string, onError: (message: string) => void) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  function create() {
    if (busy || !name.trim()) return;
    setError("");
    void onCreate(name.trim(), setError);
  }
  return (
    <div className="profile-new-group">
      <label className="field">
        New group name
        <input
          autoFocus
          aria-label="New group name"
          maxLength={60}
          disabled={busy}
          value={name}
          onChange={(event) => setName(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.nativeEvent.isComposing) {
              event.preventDefault();
              create();
            }
          }}
        />
      </label>
      <div className="button-row">
        <button
          type="button"
          className="button secondary small"
          disabled={busy || !name.trim()}
          onClick={create}
        >
          {busy ? "Creating…" : "Create group"}
        </button>
        <button type="button" className="button quiet small" disabled={busy} onClick={onCancel}>
          Cancel group
        </button>
      </div>
      <p className="field-help">Creating a group saves it to this workspace immediately.</p>
      {error && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
