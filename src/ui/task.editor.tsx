import { useCommand } from "./client";
import { download, errorMessage } from "./common";
import { useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { Crosshair, Plus, Trash2, X } from "lucide-react";
import type { CapturePolicy } from "../shared/capture.types";
import type { Profile, Session } from "../shared/types";
import type {
  CollectionRows,
  FieldSpec,
  PageCapture,
  PageCondition,
  Task,
  TaskConfig,
  TaskDefaults,
} from "../shared/task.types";
import type { PickFieldSuggestion, PickRowSuggestion, TaskLocator } from "../shared/wave4.types";
import { ElementPickerModal } from "./picker";
import { parseTaskJSON } from "./task-json";

type CaptureMode = "off" | NonNullable<CapturePolicy["captureBodies"]>;

export const captureModeLabels: Record<CaptureMode, string> = {
  off: "Off (default)",
  none: "Metadata only",
  documents: "Document bodies",
  all: "All eligible public response bodies",
};

export function captureMode(policy: CapturePolicy | undefined): CaptureMode {
  return policy ? (policy.captureBodies ?? "none") : "off";
}

function rowSelector(rows: CollectionRows): string {
  return typeof rows === "string" ? rows : rows.selector;
}

function toTaskLocator(rows: CollectionRows): TaskLocator {
  return typeof rows === "string" ? { selector: rows } : rows;
}

function locatorBadgeText(loc?: { frames?: string[]; shadow?: "open" }): string {
  const parts: string[] = [];
  if (loc?.frames?.length) parts.push(`${loc.frames.length} iframe(s)`);
  if (loc?.shadow === "open") parts.push("open shadow");
  return parts.join(" · ");
}

export function newTaskConfig(profileId: string, defaults: TaskDefaults): TaskConfig {
  return {
    recipe: { kind: "portal-collect", version: 1 },
    profileId,
    parameters: {},
    source: { url: "" },
    collection: { rows: { selector: "" }, identity: [], fields: [], next: { kind: "none" } },
    limits: { ...defaults.limits },
    allowedOrigins: [],
    inputMode: "rules",
    formats: ["json", "csv"],
  };
}

export function TaskEditor({
  task,
  initialConfig,
  defaults,
  profiles,
  sessions,
  onClose,
  onSaved,
}: {
  task: Task | null;
  initialConfig?: TaskConfig;
  defaults: TaskDefaults;
  profiles: Profile[];
  sessions: Session[];
  onClose: () => void;
  onSaved: (task: Task) => void;
}) {
  const [name, setName] = useState(task?.name ?? "");
  const [description, setDescription] = useState(task?.description ?? "");
  const [config, setConfig] = useState<TaskConfig>(() =>
    structuredClone(
      task?.config ?? initialConfig ?? newTaskConfig(profiles[0]?.id ?? "", defaults),
    ),
  );
  const [advanced, setAdvanced] = useState<string | null>(null);
  const capturePolicyDraft = useRef(config.capture);
  const captureHelpId = useId();

  const previewPane = useRef<HTMLFieldSetElement>(null);
  const [sample, setSample] = useState<{
    capture: PageCapture;
    draft: TaskConfig;
    advanced: string | null;
    sessionId: string;
  } | null>(null);
  const [previewSessionId, setPreviewSessionId] = useState("");
  type PickTarget =
    | { kind: "rows" }
    | { kind: "field"; index: number }
    | { kind: "next" }
    | { kind: "ready" }
    | { kind: "authAttention" }
    | { kind: "empty" };
  const [pickTarget, setPickTarget] = useState<PickTarget | null>(null);
  const pagination = config.collection.next;
  let previewProfileId = config.profileId;
  if (advanced !== null) {
    try {
      // Select the preview session here so Preview can report draft errors through applyJSON.
      previewProfileId = (parseTaskJSON(advanced) as Partial<TaskConfig> | null)?.profileId ?? "";
    } catch {
      previewProfileId = "";
    }
  }
  const openSessions = sessions.filter(
    (session) => session.profileId === previewProfileId && session.status === "running",
  );
  const selectedPreviewSession =
    openSessions.find((session) => session.id === previewSessionId) ?? openSessions[0];
  const selectedPage = selectedPreviewSession?.pages.find(
    (page) => page.id === selectedPreviewSession.activePageId,
  );
  const preview =
    sample &&
    sample.draft === config &&
    sample.advanced === advanced &&
    selectedPreviewSession?.id === sample.sessionId &&
    selectedPage?.id === sample.capture.pageId &&
    (selectedPage.revision === undefined || selectedPage.revision === sample.capture.revision)
      ? sample.capture
      : null;
  useLayoutEffect(() => {
    if (preview) previewPane.current?.scrollIntoView({ block: "start" });
  }, [preview]);
  const {
    run: runCommand,
    busy,
    stillWorking,
    error,
    setError,
  } = useCommand(
    (command) =>
      (command.type === "task.save" &&
        (command.input.id ? command.input.id === task?.id : !task)) ||
      (command.type === "task.preview" && command.sessionId === selectedPreviewSession?.id),
  );
  const humanPickSession =
    selectedPreviewSession?.control === "human"
      ? selectedPreviewSession
      : openSessions.find((session) => session.control === "human");

  function openPicker(target: PickTarget, opener: HTMLButtonElement) {
    if (!humanPickSession) return;
    if (target.kind === "field" && !rowSelector(config.collection.rows).trim()) {
      setError("Pick or enter the Row selector first before picking a field within rows.");
      return;
    }
    setError("");
    // A pointer click in WebKit does not focus the button. Give the dialog a return target.
    opener.focus({ preventScroll: true });
    setPickTarget(target);
  }

  function applyPickedLocator(target: PickTarget, locator: TaskLocator) {
    const cleaned: TaskLocator = {
      selector: locator.selector,
      ...(locator.frames?.length ? { frames: locator.frames } : {}),
      ...(locator.shadow ? { shadow: locator.shadow } : {}),
    };
    if (target.kind === "rows") {
      setCollection({ rows: cleaned });
    } else if (target.kind === "field") {
      const rowFrames = toTaskLocator(config.collection.rows).frames ?? [];
      if (JSON.stringify(cleaned.frames ?? []) !== JSON.stringify(rowFrames)) {
        setError(
          "Field selectors run within each row; pick a field inside the row's document/frame.",
        );
        return;
      }
      const existing = config.collection.fields[target.index];
      field(target.index, {
        source: {
          ...existing.source,
          selector: cleaned.selector,
          shadow: cleaned.shadow,
          frames: undefined,
        },
      });
    } else if (target.kind === "next" && config.collection.next.kind !== "none") {
      setCollection({
        next: {
          ...config.collection.next,
          selector: cleaned.selector,
          frames: cleaned.frames,
          shadow: cleaned.shadow,
        },
      });
    } else if (target.kind === "ready") {
      setSource({ ready: { ...cleaned, state: "visible" } });
    } else if (target.kind === "authAttention") {
      setSource({ authAttention: { ...cleaned, state: "visible" } });
    } else if (target.kind === "empty") {
      setCollection({ empty: { ...cleaned, state: "visible" } });
    }
    setPickTarget(null);
  }

  function applyRowSuggestion(row: PickRowSuggestion, chosenFields: PickFieldSuggestion[]) {
    const cleanedRow: TaskLocator = {
      selector: row.locator.selector,
      ...(row.locator.frames?.length ? { frames: row.locator.frames } : {}),
      ...(row.locator.shadow ? { shadow: row.locator.shadow } : {}),
    };
    const nextFields = [...config.collection.fields];
    const usedNames = new Set(nextFields.map((f) => f.name).filter(Boolean));
    for (const s of chosenFields) {
      let name = s.name;
      let n = 2;
      while (usedNames.has(name)) {
        name = `${s.name}_${n++}`;
      }
      usedNames.add(name);
      nextFields.push({
        name,
        type: s.read === "attribute" && s.attribute === "href" ? "url" : "string",
        source: {
          selector: s.locator.selector,
          ...(s.locator.shadow ? { shadow: s.locator.shadow } : {}),
          read: s.read,
          ...(s.attribute ? { attribute: s.attribute } : {}),
        },
        required: true,
        normalize: "trim",
      });
    }
    const nextIdentity =
      config.collection.identity.length > 0
        ? config.collection.identity
        : nextFields[0]?.name
          ? [nextFields[0].name]
          : [];
    setCollection({ rows: cleanedRow, fields: nextFields, identity: nextIdentity });
    setPickTarget(null);
  }

  function setCollection(patch: Partial<TaskConfig["collection"]>) {
    setConfig({ ...config, collection: { ...config.collection, ...patch } });
  }
  function setSource(patch: Partial<TaskConfig["source"]>, allowedOrigins = config.allowedOrigins) {
    setConfig({ ...config, source: { ...config.source, ...patch }, allowedOrigins });
  }
  function setCaptureMode(mode: CaptureMode) {
    if (mode === "off") {
      capturePolicyDraft.current = config.capture;
      const next = { ...config };
      delete next.capture;
      setConfig(next);
    } else {
      setConfig({
        ...config,
        capture: {
          ...(config.capture ?? capturePolicyDraft.current),
          enabled: true,
          captureBodies: mode,
        },
      });
    }
  }
  function field(index: number, patch: Partial<FieldSpec>) {
    const fields = config.collection.fields.map((value, at) =>
      at === index ? { ...value, ...patch } : value,
    );
    const oldName = config.collection.fields[index].name;
    const identity = config.collection.identity.map((value) =>
      value === oldName && patch.name !== undefined ? patch.name : value,
    );
    setCollection({ fields, identity });
  }
  function applyJSON(): TaskConfig | null {
    if (advanced === null)
      return {
        ...config,
        allowedOrigins: config.allowedOrigins.map((origin) => origin.trim()).filter(Boolean),
        collection: {
          ...config.collection,
          rows: toTaskLocator(config.collection.rows),
        },
      };
    try {
      // Keep imported values out of the controls; the workspace validates the
      // full schema on save or preview.
      const value = parseTaskJSON(advanced) as TaskConfig | null;
      if (
        value?.recipe?.kind !== "portal-collect" ||
        value.recipe.version !== 1 ||
        typeof value.profileId !== "string" ||
        typeof value.source?.url !== "string" ||
        !Array.isArray(value.collection?.fields) ||
        !Array.isArray(value.collection.identity) ||
        !value.collection.next ||
        !value.limits ||
        !Array.isArray(value.allowedOrigins)
      ) {
        throw new Error(
          "Import a portal-collect version 1 configuration. The server validates every field when saving.",
        );
      }
      return value;
    } catch (reason) {
      setError(errorMessage(reason, "Invalid configuration JSON."));
      return null;
    }
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    const value = applyJSON();
    if (!value) return;
    setError("");
    const result = await runCommand(
      {
        type: "task.save",
        input: {
          id: task?.id,
          expectedRevision: task?.revision,
          name,
          description,
          config: value,
        },
      },
      { onError: setError },
    );
    if (result?.data.task) onSaved(result.data.task);
  }
  async function inspect() {
    const value = applyJSON();
    const sessionId = selectedPreviewSession?.id;
    if (!value || !sessionId || busy) return;
    setError("");
    setSample(null);
    const result = await runCommand(
      { type: "task.preview", sessionId, input: { config: value } },
      { onError: setError },
    );
    if (result?.data.preview) {
      setSample({ capture: result.data.preview, draft: config, advanced, sessionId });
    }
  }
  return (
    <form className="task-editor" onSubmit={(event) => void save(event)}>
      <div className="task-heading">
        <div>
          <h2>{task ? "Edit task" : "New collection task"}</h2>
          <p>
            Define a repeatable search and the records you need. Runs keep their original
            configuration.
          </p>
        </div>
        <button
          type="button"
          className="icon-button"
          aria-label="Close task editor"
          onClick={onClose}
        >
          <X size={18} />
        </button>
      </div>
      {error && (
        <p className="form-error" role="alert">
          {error}
        </p>
      )}
      <div className="task-form-grid">
        <label>
          Task name
          <input
            required
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Weekly supplier research"
          />
        </label>
        <label>
          Profile
          <select
            required
            value={config.profileId}
            disabled={advanced !== null}
            onChange={(e) => setConfig({ ...config, profileId: e.target.value })}
          >
            <option value="">Choose a saved profile</option>
            {profiles.map((profile) => (
              <option key={profile.id} value={profile.id}>
                {profile.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      {!profiles.length && (
        <p className="task-notice">
          Create a persistent profile using New profile first, then return here.
        </p>
      )}
      <label>
        Description
        <textarea
          rows={2}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          placeholder="What should this task collect?"
        />
      </label>
      {advanced === null ? (
        <>
          <fieldset>
            <legend>Source</legend>
            <label>
              Start URL
              <input
                type="url"
                required
                value={config.source.url}
                placeholder="https://example.com/search"
                onChange={(e) => {
                  let origins = config.allowedOrigins;
                  const old = URL.parse(config.source.url);
                  const next = URL.parse(e.target.value);
                  if (
                    next &&
                    ((old && origins.length === 1 && origins[0] === old.origin) ||
                      (!old && !origins.length))
                  ) {
                    origins = [next.origin];
                  }
                  setSource({ url: e.target.value }, origins);
                }}
              />
            </label>
            <label>
              Allowed origins{" "}
              <small>One per line. Include every origin the task may navigate to.</small>
              <textarea
                rows={2}
                required
                value={config.allowedOrigins.join("\n")}
                onChange={(e) =>
                  setConfig({ ...config, allowedOrigins: e.target.value.split("\n") })
                }
              />
            </label>
            <div className="task-form-grid">
              <label>
                Ready when visible <small>Optional CSS selector</small>
                <div className="task-selector-row">
                  <input
                    value={config.source.ready?.selector ?? ""}
                    onChange={(e) =>
                      setSource({
                        ready: updateConditionSelector(config.source.ready, e.target.value),
                      })
                    }
                  />
                  {humanPickSession && (
                    <button
                      type="button"
                      className="button small secondary"
                      onClick={(event) => openPicker({ kind: "ready" }, event.currentTarget)}
                    >
                      <Crosshair size={13} /> Pick
                    </button>
                  )}
                </div>
                {locatorBadgeText(config.source.ready) && (
                  <small className="muted">{locatorBadgeText(config.source.ready)}</small>
                )}
              </label>
              <label>
                Ask for login when visible <small>Optional CSS selector</small>
                <div className="task-selector-row">
                  <input
                    value={config.source.authAttention?.selector ?? ""}
                    onChange={(e) =>
                      setSource({
                        authAttention: updateConditionSelector(
                          config.source.authAttention,
                          e.target.value,
                        ),
                      })
                    }
                  />
                  {humanPickSession && (
                    <button
                      type="button"
                      className="button small secondary"
                      onClick={(event) =>
                        openPicker({ kind: "authAttention" }, event.currentTarget)
                      }
                    >
                      <Crosshair size={13} /> Pick
                    </button>
                  )}
                </div>
                {locatorBadgeText(config.source.authAttention) && (
                  <small className="muted">{locatorBadgeText(config.source.authAttention)}</small>
                )}
              </label>
            </div>
          </fieldset>
          <fieldset>
            <legend>Records</legend>
            <label>
              Row selector
              <div className="task-selector-row">
                <input
                  required
                  value={rowSelector(config.collection.rows)}
                  placeholder="article.result"
                  onChange={(e) =>
                    setCollection({
                      rows: {
                        ...toTaskLocator(config.collection.rows),
                        selector: e.target.value,
                      },
                    })
                  }
                />
                <button
                  type="button"
                  className="button small secondary"
                  disabled={!humanPickSession}
                  title={
                    humanPickSession
                      ? "Pick row container from preview"
                      : "Open a human-controlled session for this profile to pick elements"
                  }
                  onClick={(event) => openPicker({ kind: "rows" }, event.currentTarget)}
                >
                  <Crosshair size={13} /> Pick element
                </button>
              </div>
              {locatorBadgeText(toTaskLocator(config.collection.rows)) && (
                <small className="muted">
                  {locatorBadgeText(toTaskLocator(config.collection.rows))}
                </small>
              )}
            </label>
            <p className="task-hint">
              Each field is read within a row. Select stable key fields to match the same record
              across runs. Missing or conflicting keys remain visible.
            </p>
            <div className="task-fields">
              {config.collection.fields.map((value, index) => (
                <div className="task-field" key={index}>
                  <div className="task-form-grid">
                    <label>
                      Field {index + 1} name
                      <input
                        required
                        value={value.name}
                        onChange={(e) => field(index, { name: e.target.value })}
                      />
                    </label>
                    <label>
                      Selector within row
                      <div className="task-selector-row">
                        <input
                          value={value.source.selector ?? ""}
                          placeholder="Blank reads the row itself"
                          onChange={(e) =>
                            field(index, {
                              source: {
                                ...value.source,
                                selector: e.target.value,
                                shadow: e.target.value ? value.source.shadow : undefined,
                              },
                            })
                          }
                        />
                        {humanPickSession && (
                          <button
                            type="button"
                            className="button small secondary"
                            aria-label={`Pick field ${index + 1}`}
                            onClick={(event) =>
                              openPicker({ kind: "field", index }, event.currentTarget)
                            }
                          >
                            <Crosshair size={13} /> Pick
                          </button>
                        )}
                      </div>
                      {locatorBadgeText(value.source) && (
                        <small className="muted">{locatorBadgeText(value.source)}</small>
                      )}
                    </label>
                  </div>
                  <div className="task-form-grid">
                    <label>
                      Read
                      <select
                        value={value.source.read}
                        onChange={(e) =>
                          field(index, {
                            source: {
                              ...value.source,
                              read: e.target.value as FieldSpec["source"]["read"],
                              attribute:
                                e.target.value === "attribute" ? value.source.attribute : undefined,
                            },
                          })
                        }
                      >
                        <option value="text">Visible text</option>
                        <option value="value">Input value</option>
                        <option value="attribute">Attribute</option>
                      </select>
                    </label>
                    {value.source.read === "attribute" && (
                      <label>
                        Attribute
                        <input
                          required
                          value={value.source.attribute ?? ""}
                          onChange={(e) =>
                            field(index, { source: { ...value.source, attribute: e.target.value } })
                          }
                        />
                      </label>
                    )}
                    <label>
                      Value type
                      <select
                        value={value.type}
                        onChange={(e) =>
                          field(index, { type: e.target.value as FieldSpec["type"] })
                        }
                      >
                        {["string", "url", "decimal", "date", "boolean"].map((type) => (
                          <option key={type}>{type}</option>
                        ))}
                      </select>
                    </label>
                  </div>
                  <div className="task-checks">
                    <label>
                      <input
                        type="checkbox"
                        checked={config.collection.identity.includes(value.name) && !!value.name}
                        onChange={(e) =>
                          setCollection({
                            identity: e.target.checked
                              ? [...new Set([...config.collection.identity, value.name])]
                              : config.collection.identity.filter((name) => name !== value.name),
                          })
                        }
                        disabled={!value.name}
                      />
                      Stable key
                    </label>
                    <label>
                      <input
                        type="checkbox"
                        checked={value.required}
                        onChange={(e) => field(index, { required: e.target.checked })}
                      />
                      Required
                    </label>
                    <label>
                      <input
                        type="checkbox"
                        checked={value.normalize === "trim"}
                        onChange={(e) =>
                          field(index, { normalize: e.target.checked ? "trim" : "none" })
                        }
                      />
                      Trim outer spaces
                    </label>
                    <button
                      className="button quiet"
                      type="button"
                      aria-label={`Remove field ${index + 1}`}
                      onClick={() =>
                        setCollection({
                          fields: config.collection.fields.filter((_, at) => at !== index),
                          identity: config.collection.identity.filter(
                            (name) => name !== value.name,
                          ),
                        })
                      }
                    >
                      <Trash2 size={14} />
                      Remove
                    </button>
                  </div>
                </div>
              ))}
            </div>
            <button
              className="button secondary"
              type="button"
              disabled={config.collection.fields.length >= defaults.maxFields}
              onClick={() =>
                setCollection({
                  fields: [
                    ...config.collection.fields,
                    {
                      name: "",
                      type: "string",
                      source: { read: "text" },
                      required: true,
                      normalize: "none",
                    },
                  ],
                })
              }
            >
              <Plus size={14} />
              Add field
            </button>
            <label>
              Verified empty state{" "}
              <small>Optional selector shown only when the search has no results</small>
              <div className="task-selector-row">
                <input
                  value={config.collection.empty?.selector ?? ""}
                  onChange={(e) =>
                    setCollection({
                      empty: updateConditionSelector(config.collection.empty, e.target.value),
                    })
                  }
                />
                {humanPickSession && (
                  <button
                    type="button"
                    className="button small secondary"
                    onClick={(event) => openPicker({ kind: "empty" }, event.currentTarget)}
                  >
                    <Crosshair size={13} /> Pick
                  </button>
                )}
              </div>
              {locatorBadgeText(config.collection.empty) && (
                <small className="muted">{locatorBadgeText(config.collection.empty)}</small>
              )}
            </label>
          </fieldset>
          <fieldset>
            <legend>Pagination and limits</legend>
            <div className="task-form-grid">
              <label>
                Next page
                <select
                  value={pagination.kind}
                  onChange={(e) => {
                    const kind = e.target.value as TaskConfig["collection"]["next"]["kind"];
                    setCollection({
                      next:
                        kind === "none"
                          ? { kind }
                          : {
                              kind,
                              selector: "selector" in pagination ? pagination.selector : "",
                            },
                    });
                  }}
                >
                  <option value="none">One page</option>
                  <option value="next-link">Next link</option>
                  <option value="next-button">Next button</option>
                  <option value="load-more">Load more</option>
                </select>
              </label>
              {pagination.kind !== "none" && (
                <label>
                  Next control selector
                  <div className="task-selector-row">
                    <input
                      required
                      value={pagination.selector}
                      onChange={(e) =>
                        setCollection({
                          next: {
                            ...pagination,
                            selector: e.target.value,
                          },
                        })
                      }
                    />
                    {humanPickSession && (
                      <button
                        type="button"
                        className="button small secondary"
                        onClick={(event) => openPicker({ kind: "next" }, event.currentTarget)}
                      >
                        <Crosshair size={13} /> Pick
                      </button>
                    )}
                  </div>
                  {locatorBadgeText(pagination) && (
                    <small className="muted">{locatorBadgeText(pagination)}</small>
                  )}
                </label>
              )}
            </div>
            <div className="task-form-grid">
              {(Object.keys(defaults.limits) as (keyof TaskConfig["limits"])[]).map((key) => (
                <label key={key}>
                  {limitLabels[key]}
                  <input
                    type="number"
                    required
                    min={1}
                    max={defaults.maximumLimits[key]}
                    value={config.limits[key]}
                    onChange={(e) =>
                      setConfig({
                        ...config,
                        limits: { ...config.limits, [key]: e.target.valueAsNumber },
                      })
                    }
                  />
                </label>
              ))}
            </div>
            <label>
              Input pacing
              <select
                value={config.inputMode}
                onChange={(e) =>
                  setConfig({ ...config, inputMode: e.target.value as TaskConfig["inputMode"] })
                }
              >
                <option value="rules">Use website and profile rules</option>
                <option value="instant">Fast</option>
                <option value="natural">Paced</option>
              </select>
            </label>
          </fieldset>
          <fieldset>
            <legend>Automatic response evidence</legend>
            <label>
              Response evidence mode
              <select
                value={captureMode(config.capture)}
                aria-describedby={captureHelpId}
                onChange={(event) => setCaptureMode(event.target.value as CaptureMode)}
              >
                {Object.entries(captureModeLabels).map(([mode, label]) => (
                  <option key={mode} value={mode}>
                    {label}
                  </option>
                ))}
              </select>
            </label>
            <p id={captureHelpId} className="task-hint">
              Aperture saves evidence to private Artifacts after successful completion. Capture only
              covers eligible public responses from the task’s Allowed origins. Enter each exact
              HTTP or HTTPS origin with its scheme, host and port if needed. Use origins without
              paths, queries, fragments or wildcards. Signed-in content is excluded. Archiving and
              accessing the archive require administrator authorization.
            </p>
          </fieldset>
        </>
      ) : (
        <label>
          Full task configuration{" "}
          <small>
            For parameters, exact-value bindings, detail pages and advanced readiness rules. Strict
            validation runs on save. Keep secrets in the browser profile.
          </small>
          <textarea
            className="task-json"
            rows={22}
            spellCheck={false}
            value={advanced}
            onChange={(e) => setAdvanced(e.target.value)}
          />
        </label>
      )}
      <div className="task-actions">
        <button
          type="button"
          className="button secondary"
          onClick={() => {
            setAdvanced(advanced === null ? JSON.stringify(config, null, 2) : null);
            setError("");
          }}
        >
          {advanced === null ? "Advanced JSON / import" : "Discard JSON changes"}
        </button>
        <button
          type="button"
          className="button secondary"
          onClick={() => {
            const value = applyJSON();
            if (!value) return;
            const blob = new Blob([JSON.stringify(value, null, 2)], { type: "application/json" });
            download(blob, "task-config.json");
          }}
        >
          Export configuration
        </button>
      </div>
      <fieldset ref={previewPane} className="task-sample">
        <legend>Preview the open page</legend>
        <p className="task-hint">
          Open the source in this profile first. Preview reads the current page without navigating,
          applying filters, typing values or saving response evidence.
        </p>
        {openSessions.length > 0 ? (
          <div className="task-actions">
            <label>
              Open session
              <select
                disabled={busy}
                value={selectedPreviewSession?.id ?? ""}
                onChange={(e) => setPreviewSessionId(e.target.value)}
              >
                {openSessions.map((session) => (
                  <option key={session.id} value={session.id}>
                    {session.pages.find((page) => page.id === session.activePageId)?.title ||
                      session.id}
                  </option>
                ))}
              </select>
            </label>
          </div>
        ) : (
          <p className="task-notice">
            No running session for this profile. Open it from Browser, then return to preview.
          </p>
        )}
        {preview ? (
          <TaskSample capture={preview} />
        ) : (
          sample && (
            <p role="status" className="task-notice">
              The page or task changed. Preview again to check the current fields.
            </p>
          )
        )}
      </fieldset>
      <div className="task-actions task-editor-footer">
        <button className="button primary" disabled={busy || !profiles.length}>
          {stillWorking ? "Still working" : busy ? "Working…" : "Save task"}
        </button>
        {selectedPreviewSession && (
          <button
            type="button"
            className="button secondary"
            disabled={busy}
            onClick={() => void inspect()}
          >
            Preview open page
          </button>
        )}
        <button type="button" className="button secondary" disabled={busy} onClick={onClose}>
          Cancel
        </button>
      </div>
      {pickTarget && humanPickSession && (
        <ElementPickerModal
          sessionId={humanPickSession.id}
          mode={
            pickTarget.kind === "rows" ? "rows" : pickTarget.kind === "field" ? "field" : "element"
          }
          within={pickTarget.kind === "field" ? toTaskLocator(config.collection.rows) : undefined}
          allowedOrigins={config.allowedOrigins.map((o) => o.trim()).filter(Boolean)}
          onSelect={(locator) => applyPickedLocator(pickTarget, locator)}
          onSelectRowWithFields={pickTarget.kind === "rows" ? applyRowSuggestion : undefined}
          onClose={() => setPickTarget(null)}
        />
      )}
    </form>
  );
}

function TaskSample({ capture }: { capture: PageCapture }) {
  const rows = capture.records.slice(0, 3);
  const fields = Object.keys(rows[0]?.fields ?? {});
  return (
    <div className="task-preview">
      <p role="status">
        <strong>
          {capture.records.length} {capture.records.length === 1 ? "record" : "records"} on this
          page
        </strong>
        {" · "}
        {capture.schemaMatched ? "Fields matched" : "Check the field selectors"}
        {capture.truncated && " · Preview limit reached"}
      </p>
      <p className="task-hint">{capture.url}</p>
      {capture.emptyVerified && <p>The source reported no matches.</p>}
      {capture.issues.map((issue) => (
        <p key={issue}>{issue.replaceAll("_", " ")}</p>
      ))}
      {rows.length > 0 && (
        <>
          <div className="run-table-scroll" tabIndex={0} role="region" aria-label="Sample records">
            <table className="run-table">
              <thead>
                <tr>
                  {fields.map((field) => (
                    <th scope="col" key={field}>
                      {field}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.id}>
                    {fields.map((key) => {
                      const field = row.fields[key];
                      return (
                        <td key={key}>
                          {field?.value == null ? (
                            <span className="missing-value">
                              Missing · {field?.missingReason || "not captured"}
                            </span>
                          ) : (
                            <span className="exact-value">{field.value}</span>
                          )}
                          {field?.truncated && <small>Truncated at capture limit</small>}
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <details>
            <summary>
              Inspect sample JSON ({rows.length} of {capture.records.length})
            </summary>
            <pre>
              {JSON.stringify(
                rows.map((record) => record.fields),
                null,
                2,
              )}
            </pre>
          </details>
        </>
      )}
    </div>
  );
}

const limitLabels: Record<keyof TaskConfig["limits"], string> = {
  activeSeconds: "Active time (seconds)",
  stepSeconds: "Step timeout (seconds)",
  attentionSeconds: "Human response window (seconds)",
  authorizationSeconds: "Run authorization (seconds)",
  maxPages: "Maximum pages",
  maxRecords: "Maximum records",
  maxDetails: "Maximum detail pages",
  maxBytes: "Maximum captured bytes",
};

function updateConditionSelector(
  current: PageCondition | undefined,
  selector: string,
): PageCondition | undefined {
  if (!selector) return undefined;
  return {
    ...(current?.frames ? { frames: current.frames } : {}),
    ...(current?.shadow ? { shadow: current.shadow } : {}),
    selector,
    state: current?.state ?? "visible",
    ...(current?.textIncludes ? { textIncludes: current.textIncludes } : {}),
    ...(current?.timeoutMs ? { timeoutMs: current.timeoutMs } : {}),
  };
}
