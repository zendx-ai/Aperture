import { useEffect, useState } from "react";
import type {
  EngineKind,
  GPUPolicy,
  NoiseScope,
  PersonaClass,
  PersonaLintFinding,
  PersonaPolicy,
  PersonaSummary,
} from "../shared/types";
import { query, useClient } from "./client";
import { errorMessage } from "./common";

interface PersonaPolicyFieldsProps {
  engine: EngineKind;
  profileId?: string;
  proxyVerifiedStatic: boolean;
  value?: PersonaPolicy;
  onChange: (next: PersonaPolicy | undefined) => void;
  confirmIdentityChange: boolean;
  onConfirmIdentityChange: (checked: boolean) => void;
  showIdentityConfirm: boolean;
}

export function PersonaPolicyFields({
  engine,
  profileId,
  proxyVerifiedStatic,
  value,
  onChange,
  confirmIdentityChange,
  onConfirmIdentityChange,
  showIdentityConfirm,
}: PersonaPolicyFieldsProps) {
  const { execute } = useClient();
  const [personas, setPersonas] = useState<PersonaSummary[]>([]);
  const [presets, setPresets] = useState<PersonaSummary[]>([]);
  const [findings, setFindings] = useState<PersonaLintFinding[]>([]);
  const [error, setError] = useState("");
  const [creatingPreset, setCreatingPreset] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    void (async () => {
      try {
        const [saved, builtin] = await Promise.all([
          query({ type: "persona.list", omitState: true }, controller.signal),
          query({ type: "persona.presets", omitState: true }, controller.signal),
        ]);
        if (controller.signal.aborted) return;
        setPersonas(saved.data.personas ?? []);
        setPresets(builtin.data.personaPresets ?? []);
      } catch {
        // Keep form usable when persona commands are unavailable in limited views.
      }
    })();
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!value) {
      setFindings([]);
      return;
    }
    const controller = new AbortController();
    void (async () => {
      try {
        const res = await query(
          {
            type: "persona.lint",
            omitState: true,
            input: {
              profileId,
              engine,
              policy: value,
              personaId: value.ref?.id,
              proxyVerifiedStatic,
            },
          },
          controller.signal,
        );
        if (!controller.signal.aborted) {
          setFindings(res.data.lintFindings ?? []);
        }
      } catch {
        if (!controller.signal.aborted) setFindings([]);
      }
    })();
    return () => controller.abort();
  }, [engine, profileId, proxyVerifiedStatic, value]);

  const current: PersonaPolicy = value ?? {
    class: engine === "android-device" ? "mobile-device" : "host-same-class",
    noise: engine === "chromium" ? "off" : "profile",
    gpu: "host",
  };

  const selectedPersona = personas.find((p) => p.id === value?.ref?.id);

  const materializePreset = async (presetId: string) => {
    if (!presetId) return;
    setCreatingPreset(presetId);
    setError("");
    try {
      const res = await execute(
        {
          type: "persona.createFromPreset",
          omitState: true,
          input: { presetId },
        },
        { onError: (msg) => setError(msg) },
      );
      const created = res?.data.personaSummary;
      if (created) {
        setPersonas((prev) => [...prev, created]);
        onChange({
          ...current,
          class: created.platform === "android" ? "mobile-emulated" : current.class,
          ref: {
            id: created.id,
            revision: created.revision,
            digest: created.digest,
          },
        });
      }
    } catch (err) {
      setError(errorMessage(err, "Could not create persona from preset."));
    } finally {
      setCreatingPreset("");
    }
  };

  return (
    <details className="form-details" id="profile-persona-options" open={Boolean(value)}>
      <summary>
        Persona &amp; stealth policy
        {value && (
          <span className="badge neutral">
            {value.noise} noise · {value.gpu} GPU
          </span>
        )}
      </summary>
      <div className="details-fields">
        <label className="checkbox-field">
          <input
            type="checkbox"
            checked={Boolean(value)}
            onChange={(event) => onChange(event.target.checked ? current : undefined)}
          />
          <span>Attach an explicit persona policy</span>
        </label>
        <p className="field-help">
          Private persona JSONs stay under <code>personas/</code> and are compiled deterministically
          at launch. Open{" "}
          <a href="/capture-kit" target="_blank" rel="noreferrer">
            /capture-kit
          </a>{" "}
          in a real browser to capture a local device persona.
        </p>

        {value && (
          <>
            <label className="field">
              Persona class
              <select
                value={value.class}
                onChange={(event) =>
                  onChange({ ...value, class: event.target.value as PersonaClass })
                }
              >
                <option value="host-native">Host native</option>
                <option value="host-same-class">Host same-class (recommended)</option>
                <option value="cross-os">Cross-OS (experimental)</option>
                <option value="mobile-emulated">Mobile emulated (experimental)</option>
                <option value="mobile-device">Real mobile device (ADB)</option>
              </select>
            </label>

            <label className="field">
              Canvas / WebGL noise scope
              <select
                value={value.noise}
                onChange={(event) =>
                  onChange({ ...value, noise: event.target.value as NoiseScope })
                }
              >
                <option value="profile">Per-profile (recommended for accounts)</option>
                <option value="off">Off (pure host rendering)</option>
                <option value="site">Per-site / eTLD+1 (logged-out research only)</option>
              </select>
            </label>

            <label className="field">
              GPU policy
              <select
                value={value.gpu}
                onChange={(event) => onChange({ ...value, gpu: event.target.value as GPUPolicy })}
              >
                <option value="host">Host GPU (pixels match renderer)</option>
                <option value="persona-string">Persona string (experimental)</option>
                <option value="bridge">Self-hosted GPU bridge (fallback=block)</option>
              </select>
            </label>

            {value.gpu === "bridge" && (
              <label className="field">
                Self-hosted GPU bridge URL
                <input
                  type="url"
                  placeholder="wss://gpu-bridge.internal/ws"
                  value={value.bridgeUrl ?? ""}
                  onChange={(event) => onChange({ ...value, bridgeUrl: event.target.value })}
                />
              </label>
            )}

            <label className="field">
              Saved persona document
              <select
                value={value.ref?.id ?? ""}
                onChange={(event) => {
                  const chosen = personas.find((p) => p.id === event.target.value);
                  onChange({
                    ...value,
                    ref: chosen
                      ? { id: chosen.id, revision: chosen.revision, digest: chosen.digest }
                      : undefined,
                  });
                }}
              >
                <option value="">None (use engine seed only)</option>
                {personas.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({p.platform}/{p.arch} · Chrome {p.browserMajor})
                  </option>
                ))}
              </select>
              {selectedPersona && (
                <span className="field-help">
                  Used by {selectedPersona.usedByProfiles} profile
                  {selectedPersona.usedByProfiles === 1 ? "" : "s"} · {selectedPersona.fontCount}{" "}
                  fonts · {selectedPersona.webglRenderer || "host GPU"}
                </span>
              )}
            </label>

            {presets.length > 0 && (
              <label className="field">
                Or create from curated preset
                <select
                  value=""
                  disabled={Boolean(creatingPreset)}
                  onChange={(event) => void materializePreset(event.target.value)}
                >
                  <option value="">
                    {creatingPreset ? "Creating preset..." : "Choose a preset to save..."}
                  </option>
                  {presets.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
          </>
        )}

        {showIdentityConfirm && (
          <label className="checkbox-field">
            <input
              type="checkbox"
              checked={confirmIdentityChange}
              onChange={(event) => onConfirmIdentityChange(event.target.checked)}
            />
            <span>Confirm identity change (automatically saves a safety checkpoint first)</span>
          </label>
        )}

        {error && (
          <p className="inline-error" role="alert">
            {error}
          </p>
        )}

        {findings.length > 0 && (
          <ul className="stealth-audit-list" aria-label="Persona lint findings">
            {findings.map((finding, idx) => (
              <li key={`${finding.code}-${idx}`} className="stealth-check-row">
                <span
                  className={`badge ${
                    finding.severity === "error"
                      ? "negative"
                      : finding.severity === "warn"
                        ? "warning"
                        : "neutral"
                  }`}
                >
                  {finding.severity}
                </span>
                <div>
                  <strong>{finding.code}</strong>
                  <p>{finding.message}</p>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </details>
  );
}
