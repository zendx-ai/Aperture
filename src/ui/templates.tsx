import { useState, type FormEvent } from "react";
import { CopyPlus, Layers, Pencil, Plus, Trash2, X } from "lucide-react";
import type {
  BehaviorMode,
  EngineKind,
  GeolocationPolicy,
  HardwareMode,
  InteractionMode,
  Template,
  TemplateSettings,
  WorkspaceState,
} from "../shared/types";
import { useClient } from "./client";
import { engineSupportsSameClassHardware } from "./engine-capabilities";
import { Empty } from "./library.common";

interface TemplateDraft {
  mode: "custom" | "profile";
  name: string;
  fromProfileId: string;
  engine: EngineKind;
  viewportWidth: number;
  viewportHeight: number;
  locale: string;
  timezone: string;
  interaction: InteractionMode;
  hardwareMode: HardwareMode;
  behaviorMode: BehaviorMode;
  startUrl: string;
  groupId: string;
  tags: string;
  strictProxy: boolean;
  geolocationMode: GeolocationPolicy["mode"];
  latitude: string;
  longitude: string;
  accuracy: string;
}

function emptyDraft(state: WorkspaceState): TemplateDraft {
  const firstActive = state.profiles.find((p) => !p.trashedAt);
  return {
    mode: "custom",
    name: "",
    fromProfileId: firstActive?.id ?? "",
    engine: state.settings.defaultEngine,
    viewportWidth: 1365,
    viewportHeight: 900,
    locale: "en-US",
    timezone: "UTC",
    interaction: state.settings.defaultInteraction,
    hardwareMode: "native",
    behaviorMode: "standard",
    startUrl: "about:blank",
    groupId: "",
    tags: "",
    strictProxy: false,
    geolocationMode: "auto",
    latitude: "",
    longitude: "",
    accuracy: "100",
  };
}

function draftFromTemplate(tpl: Template, state: WorkspaceState): TemplateDraft {
  const s = tpl.settings;
  return {
    mode: "custom",
    name: tpl.name,
    fromProfileId: "",
    engine: s.engine ?? state.settings.defaultEngine,
    viewportWidth: s.viewport?.width ?? 1365,
    viewportHeight: s.viewport?.height ?? 900,
    locale: s.locale ?? "en-US",
    timezone: s.timezone ?? "UTC",
    interaction: s.interaction ?? state.settings.defaultInteraction,
    hardwareMode: s.hardwareMode ?? "native",
    behaviorMode: s.behaviorMode ?? "standard",
    startUrl: s.startUrl ?? "about:blank",
    groupId: s.groupId ?? "",
    tags: (s.tags ?? []).join(", "),
    strictProxy: s.strictProxy ?? false,
    geolocationMode: s.geolocation?.mode ?? "auto",
    latitude: s.geolocation?.latitude !== undefined ? String(s.geolocation.latitude) : "",
    longitude: s.geolocation?.longitude !== undefined ? String(s.geolocation.longitude) : "",
    accuracy: s.geolocation?.accuracy !== undefined ? String(s.geolocation.accuracy) : "100",
  };
}

function settingsFromDraft(
  draft: TemplateDraft,
  engines: WorkspaceState["engines"],
  existing?: TemplateSettings,
  defaults?: Pick<WorkspaceState["settings"], "defaultEngine" | "defaultInteraction">,
): TemplateSettings {
  const tags = draft.tags
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);
  const hwMode: HardwareMode = engineSupportsSameClassHardware(engines, draft.engine)
    ? draft.hardwareMode
    : "native";
  const nextGeo: GeolocationPolicy =
    draft.geolocationMode === "manual"
      ? {
          mode: "manual",
          latitude: Number(draft.latitude),
          longitude: Number(draft.longitude),
          accuracy: draft.accuracy.trim() ? Number(draft.accuracy) : 100,
        }
      : draft.geolocationMode === "deny"
        ? { mode: "deny" }
        : { mode: "auto" };

  if (!existing) {
    return {
      engine: draft.engine,
      viewport: {
        width: Number(draft.viewportWidth) || 1365,
        height: Number(draft.viewportHeight) || 900,
      },
      locale: draft.locale.trim() || "en-US",
      timezone: draft.timezone.trim() || "UTC",
      interaction: draft.interaction,
      hardwareMode: hwMode,
      behaviorMode: draft.behaviorMode,
      startUrl: draft.startUrl.trim() || "about:blank",
      groupId: draft.groupId || null,
      tags,
      strictProxy: draft.strictProxy,
      geolocation: nextGeo,
    };
  }

  const out: TemplateSettings = {};
  const nextViewport = {
    width: Number(draft.viewportWidth) || 1365,
    height: Number(draft.viewportHeight) || 900,
  };
  const nextLocale = draft.locale.trim() || "en-US";
  const nextTimezone = draft.timezone.trim() || "UTC";
  const nextStartUrl = draft.startUrl.trim() || "about:blank";
  if (existing.engine !== undefined || (defaults && draft.engine !== defaults.defaultEngine)) {
    out.engine = draft.engine;
  }
  if (
    existing.viewport !== undefined ||
    nextViewport.width !== 1365 ||
    nextViewport.height !== 900
  ) {
    out.viewport = nextViewport;
  }
  if (existing.locale !== undefined || nextLocale !== "en-US") out.locale = nextLocale;
  if (existing.timezone !== undefined || nextTimezone !== "UTC") out.timezone = nextTimezone;
  if (
    existing.interaction !== undefined ||
    (defaults && draft.interaction !== defaults.defaultInteraction)
  ) {
    out.interaction = draft.interaction;
  }
  if (existing.hardwareMode !== undefined || hwMode !== "native") out.hardwareMode = hwMode;
  if (existing.behaviorMode !== undefined || draft.behaviorMode !== "standard") {
    out.behaviorMode = draft.behaviorMode;
  }
  if (existing.startUrl !== undefined || nextStartUrl !== "about:blank") {
    out.startUrl = nextStartUrl;
  }
  if (existing.groupId !== undefined || draft.groupId !== "") {
    out.groupId = draft.groupId || null;
  }
  if (existing.tags !== undefined || tags.length > 0) out.tags = tags;
  if (existing.strictProxy !== undefined || draft.strictProxy) {
    out.strictProxy = draft.strictProxy;
  }
  if (existing.geolocation !== undefined || nextGeo.mode !== "auto") {
    out.geolocation = nextGeo;
  }
  return out;
}

export function TemplatesPage({
  state,
  onBrowse,
  onSelectProfile,
}: {
  state: WorkspaceState;
  onBrowse: () => void;
  onSelectProfile: (id: string) => void;
}) {
  const { execute, pendingTarget } = useClient();
  const [editing, setEditing] = useState<Template | "new" | null>(null);
  const [draft, setDraft] = useState<TemplateDraft>(() => emptyDraft(state));
  const [deleteTarget, setDeleteTarget] = useState<Template | null>(null);
  const [instantiateTarget, setInstantiateTarget] = useState<Template | null>(null);
  const [instantiateCount, setInstantiateCount] = useState(5);
  const [createdProfiles, setCreatedProfiles] = useState<{ id: string; name: string }[]>([]);

  const activeProfiles = state.profiles.filter((p) => !p.trashedAt);

  function startNew(mode: "custom" | "profile") {
    setEditing("new");
    setDraft({ ...emptyDraft(state), mode });
  }

  function startEdit(tpl: Template) {
    setEditing(tpl);
    setDraft(draftFromTemplate(tpl, state));
  }

  async function saveTemplate(e: FormEvent) {
    e.preventDefault();
    if (editing === "new" && draft.mode === "profile") {
      const result = await execute(
        {
          type: "template.create",
          input: { name: draft.name.trim(), fromProfileId: draft.fromProfileId },
        },
        { success: "Template saved from profile." },
      );
      if (result?.data.template) setEditing(null);
      return;
    }

    const input = {
      name: draft.name.trim(),
      settings: settingsFromDraft(
        draft,
        state.engines,
        editing === "new" || editing === null ? undefined : editing.settings,
        state.settings,
      ),
    };
    const result =
      editing === "new"
        ? await execute({ type: "template.create", input }, { success: "Template created." })
        : editing
          ? await execute(
              { type: "template.update", templateId: editing.id, input },
              { success: "Template updated." },
            )
          : null;
    if (result?.data.template) setEditing(null);
  }

  async function instantiate(e: FormEvent) {
    e.preventDefault();
    if (!instantiateTarget) return;
    const count = Math.max(1, Math.min(100, Number(instantiateCount) || 1));
    const res = await execute(
      {
        type: "template.instantiate",
        templateId: instantiateTarget.id,
        input: { count },
      },
      { success: `Created ${count} profiles from ${instantiateTarget.name}.` },
    );
    if (res?.data.profiles) {
      setCreatedProfiles(res.data.profiles.map((p) => ({ id: p.id, name: p.name })));
      setInstantiateTarget(null);
    }
  }

  return (
    <div className="library-page">
      <div className="library-toolbar">
        <div className="button-row">
          <button
            type="button"
            className="button primary"
            data-view-action="New template"
            onClick={() => startNew("custom")}
          >
            <Plus size={14} /> New template
          </button>
          {activeProfiles.length > 0 && (
            <button type="button" className="button secondary" onClick={() => startNew("profile")}>
              <CopyPlus size={14} /> From existing profile
            </button>
          )}
        </div>
        <span className="muted toolbar-count">
          {state.templates.length} {state.templates.length === 1 ? "template" : "templates"}
        </span>
      </div>

      {createdProfiles.length > 0 && (
        <section className="callout-card" role="status">
          <div className="section-heading">
            <h3>
              Instantiated {createdProfiles.length} profiles (unattended writes off by default)
            </h3>
            <button
              type="button"
              className="icon-button"
              aria-label="Dismiss created summary"
              onClick={() => setCreatedProfiles([])}
            >
              <X size={15} />
            </button>
          </div>
          <div className="button-row wrap">
            {createdProfiles.slice(0, 8).map((p) => (
              <button
                key={p.id}
                type="button"
                className="button small secondary"
                onClick={() => onSelectProfile(p.id)}
              >
                {p.name}
              </button>
            ))}
            {createdProfiles.length > 8 && (
              <span className="muted">+{createdProfiles.length - 8} more in Browser</span>
            )}
          </div>
        </section>
      )}

      {editing !== null && (
        <form className="editor-card" onSubmit={(e) => void saveTemplate(e)}>
          <div className="section-heading">
            <h2>{editing === "new" ? "New template" : `Edit ${editing.name}`}</h2>
            <button
              type="button"
              className="icon-button"
              aria-label="Close template form"
              onClick={() => setEditing(null)}
            >
              <X size={16} />
            </button>
          </div>

          <div className="form-grid">
            <label className="field">
              Template name
              <input
                required
                maxLength={100}
                value={draft.name}
                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
              />
            </label>

            {editing === "new" && draft.mode === "profile" ? (
              <label className="field">
                Source profile
                <select
                  value={draft.fromProfileId}
                  onChange={(e) => setDraft({ ...draft, fromProfileId: e.target.value })}
                >
                  {activeProfiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
            ) : (
              <>
                <label className="field">
                  Engine
                  <select
                    value={draft.engine}
                    onChange={(e) => {
                      const next = e.target.value as EngineKind;
                      setDraft({
                        ...draft,
                        engine: next,
                        hardwareMode: engineSupportsSameClassHardware(state.engines, next)
                          ? draft.hardwareMode
                          : "native",
                      });
                    }}
                  >
                    {state.engines.map((eng) => (
                      <option key={eng.id} value={eng.id}>
                        {eng.name}
                      </option>
                    ))}
                  </select>
                </label>

                <label className="field">
                  Group
                  <select
                    value={draft.groupId}
                    onChange={(e) => setDraft({ ...draft, groupId: e.target.value })}
                  >
                    <option value="">Ungrouped</option>
                    {state.groups.map((g) => (
                      <option key={g.id} value={g.id}>
                        {g.name}
                      </option>
                    ))}
                  </select>
                </label>

                <label className="field">
                  Locale
                  <input
                    value={draft.locale}
                    onChange={(e) => setDraft({ ...draft, locale: e.target.value })}
                  />
                </label>

                <label className="field">
                  Timezone
                  <input
                    value={draft.timezone}
                    onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
                  />
                </label>

                <label className="field">
                  Viewport width
                  <input
                    type="number"
                    min={320}
                    max={3840}
                    value={draft.viewportWidth}
                    onChange={(e) => setDraft({ ...draft, viewportWidth: Number(e.target.value) })}
                  />
                </label>

                <label className="field">
                  Viewport height
                  <input
                    type="number"
                    min={240}
                    max={2160}
                    value={draft.viewportHeight}
                    onChange={(e) => setDraft({ ...draft, viewportHeight: Number(e.target.value) })}
                  />
                </label>

                <label className="field">
                  Start URL
                  <input
                    value={draft.startUrl}
                    onChange={(e) => setDraft({ ...draft, startUrl: e.target.value })}
                  />
                </label>

                <label className="field">
                  Tags (comma-separated)
                  <input
                    value={draft.tags}
                    onChange={(e) => setDraft({ ...draft, tags: e.target.value })}
                  />
                </label>

                <label className="field">
                  Input mode
                  <select
                    value={draft.interaction}
                    onChange={(e) =>
                      setDraft({ ...draft, interaction: e.target.value as InteractionMode })
                    }
                  >
                    <option value="instant">Fast (instant)</option>
                    <option value="natural">Natural</option>
                  </select>
                </label>

                <label className="field">
                  Behavioral simulation
                  <select
                    value={draft.behaviorMode}
                    onChange={(e) =>
                      setDraft({ ...draft, behaviorMode: e.target.value as BehaviorMode })
                    }
                  >
                    <option value="standard">Standard natural cadence</option>
                    <option value="human">Human persona</option>
                  </select>
                </label>

                <label className="field">
                  Hardware profile
                  <select
                    value={
                      engineSupportsSameClassHardware(state.engines, draft.engine)
                        ? draft.hardwareMode
                        : "native"
                    }
                    disabled={!engineSupportsSameClassHardware(state.engines, draft.engine)}
                    onChange={(e) =>
                      setDraft({ ...draft, hardwareMode: e.target.value as HardwareMode })
                    }
                  >
                    <option value="native">Native host hardware</option>
                    <option value="same-class">Same-class coherence</option>
                  </select>
                </label>

                <label className="field">
                  Geolocation policy
                  <select
                    value={draft.geolocationMode}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        geolocationMode: e.target.value as GeolocationPolicy["mode"],
                      })
                    }
                  >
                    <option value="auto">Automatic (denies when proxied)</option>
                    <option value="deny">Deny geolocation</option>
                    <option value="manual">Manual coordinates</option>
                  </select>
                </label>

                {draft.geolocationMode === "manual" && (
                  <>
                    <label className="field">
                      Latitude
                      <input
                        type="number"
                        step="any"
                        required
                        value={draft.latitude}
                        onChange={(e) => setDraft({ ...draft, latitude: e.target.value })}
                      />
                    </label>
                    <label className="field">
                      Longitude
                      <input
                        type="number"
                        step="any"
                        required
                        value={draft.longitude}
                        onChange={(e) => setDraft({ ...draft, longitude: e.target.value })}
                      />
                    </label>
                    <label className="field">
                      Accuracy (m)
                      <input
                        type="number"
                        min={1}
                        step="any"
                        value={draft.accuracy}
                        onChange={(e) => setDraft({ ...draft, accuracy: e.target.value })}
                      />
                    </label>
                  </>
                )}

                <label className="checkbox-field">
                  <input
                    type="checkbox"
                    checked={draft.strictProxy}
                    onChange={(e) => setDraft({ ...draft, strictProxy: e.target.checked })}
                  />
                  Strict proxy country verification
                </label>
              </>
            )}
          </div>

          <p className="muted">
            Templates copy reusable browser configuration only. Proxies, credentials, cookies, and
            unattended-write permissions are never cloned into instantiated profiles.
          </p>

          <div className="button-row">
            <button type="button" className="button secondary" onClick={() => setEditing(null)}>
              Cancel
            </button>
            <button type="submit" className="button primary">
              Save template
            </button>
          </div>
        </form>
      )}

      {!state.templates.length && editing === null ? (
        <Empty icon={Layers} title="No templates yet" onBrowse={onBrowse}>
          Choose New template to save browser settings for up to 100 new profiles at a time.
        </Empty>
      ) : (
        <div className="card-list">
          {state.templates.map((tpl) => {
            const group = state.groups.find((g) => g.id === tpl.settings.groupId);
            const isDeleting = deleteTarget?.id === tpl.id;
            const isInstantiating = instantiateTarget?.id === tpl.id;
            const busy = pendingTarget({ templateId: tpl.id });
            return (
              <article
                className="checkpoint-row"
                key={tpl.id}
                data-menu-scope={tpl.name}
                data-copy-id={tpl.id}
              >
                <div className="checkpoint-title">
                  <div>
                    <h3>{tpl.name}</h3>
                    <p>
                      {tpl.settings.engine ?? state.settings.defaultEngine} ·{" "}
                      {tpl.settings.viewport
                        ? `${tpl.settings.viewport.width}×${tpl.settings.viewport.height}`
                        : "1365×900"}{" "}
                      · {tpl.settings.locale ?? "en-US"} ({tpl.settings.timezone ?? "UTC"})
                      {group ? ` · Group: ${group.name}` : ""}
                      {tpl.settings.strictProxy ? " · Strict proxy" : ""}
                    </p>
                    {tpl.settings.tags && tpl.settings.tags.length > 0 && (
                      <p className="muted">Tags: {tpl.settings.tags.join(", ")}</p>
                    )}
                  </div>
                  <div className="button-row">
                    <button
                      type="button"
                      className="button primary small"
                      disabled={busy}
                      data-menu-action="Create profiles from template"
                      onClick={() => {
                        if (isInstantiating) return;
                        setInstantiateTarget(tpl);
                        setInstantiateCount(5);
                      }}
                    >
                      <CopyPlus size={13} /> Instantiate
                    </button>
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy}
                      onClick={() => startEdit(tpl)}
                      data-menu-action="Edit template"
                    >
                      <Pencil size={13} /> Edit
                    </button>
                    <button
                      type="button"
                      className="button quiet small"
                      disabled={busy}
                      onClick={() => setDeleteTarget(tpl)}
                      data-menu-action="Delete template"
                      data-menu-danger=""
                    >
                      <Trash2 size={13} /> Delete
                    </button>
                  </div>
                </div>

                {isInstantiating && (
                  <form className="inline-confirmation" onSubmit={(e) => void instantiate(e)}>
                    <label className="field compact-field">
                      Number of profiles (1–100)
                      <input
                        aria-label={`Instantiate count for ${tpl.name}`}
                        type="number"
                        min={1}
                        max={100}
                        required
                        value={instantiateCount}
                        onChange={(e) => setInstantiateCount(Number(e.target.value))}
                      />
                    </label>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={() => setInstantiateTarget(null)}
                      >
                        Cancel
                      </button>
                      <button type="submit" className="button small primary" disabled={busy}>
                        Create {instantiateCount} profiles
                      </button>
                    </div>
                  </form>
                )}

                {isDeleting && (
                  <div className="inline-confirmation">
                    <span>Delete template {tpl.name}? Existing profiles stay untouched.</span>
                    <div className="button-row">
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={() => setDeleteTarget(null)}
                      >
                        Keep template
                      </button>
                      <button
                        type="button"
                        className="button small danger"
                        disabled={busy}
                        onClick={async () => {
                          if (
                            await execute(
                              { type: "template.delete", templateId: tpl.id },
                              { success: "Template deleted." },
                            )
                          ) {
                            setDeleteTarget(null);
                          }
                        }}
                      >
                        Confirm delete
                      </button>
                    </div>
                  </div>
                )}
              </article>
            );
          })}
        </div>
      )}
    </div>
  );
}
