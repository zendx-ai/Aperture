import { useCommand } from "./client";
import { download, errorMessage } from "./common";
import { useState, type FormEvent } from "react";
import { Plus, Trash2, X } from "lucide-react";
import type { Profile, Session } from "../shared/types";
import type {
  FieldSpec,
  PageCapture,
  PageCondition,
  Task,
  TaskConfig,
  TaskDefaults,
} from "../shared/task.types";

export function newTaskConfig(profileId: string, defaults: TaskDefaults): TaskConfig {
  return {
    recipe: { kind: "portal-collect", version: 1 },
    profileId,
    parameters: {},
    source: { url: "" },
    collection: { rows: "", identity: [], fields: [], next: { kind: "none" } },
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
      (command.type === "task.preview" && command.sessionId === previewSessionId),
  );
  const [preview, setPreview] = useState<PageCapture | null>(null);
  const [previewSessionId, setPreviewSessionId] = useState("");
  const pagination = config.collection.next;
  let previewProfileId = config.profileId;
  if (advanced !== null) {
    try {
      previewProfileId = JSON.parse(advanced)?.profileId ?? "";
    } catch {
      previewProfileId = "";
    }
  }
  const openSessions = sessions.filter(
    (session) => session.profileId === previewProfileId && session.status === "running",
  );
  const selectedPreviewSession =
    openSessions.find((session) => session.id === previewSessionId) ?? openSessions[0];

  function setCollection(patch: Partial<TaskConfig["collection"]>) {
    setConfig({ ...config, collection: { ...config.collection, ...patch } });
  }
  function setSource(patch: Partial<TaskConfig["source"]>, allowedOrigins = config.allowedOrigins) {
    setConfig({ ...config, source: { ...config.source, ...patch }, allowedOrigins });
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
      };
    try {
      // Keep imported values out of the controls; the workspace validates the
      // full schema on save or preview.
      const value = JSON.parse(advanced) as TaskConfig;
      if (
        value.recipe?.kind !== "portal-collect" ||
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
    if (!value || !sessionId) return;
    setError("");
    setPreview(null);
    const result = await runCommand(
      { type: "task.preview", sessionId, input: { config: value } },
      { onError: setError },
    );
    if (result?.data.preview) setPreview(result.data.preview);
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
                <input
                  value={config.source.ready?.selector ?? ""}
                  onChange={(e) =>
                    setSource({
                      ready: selectorCondition(e.target.value),
                    })
                  }
                />
              </label>
              <label>
                Ask for login when visible <small>Optional CSS selector</small>
                <input
                  value={config.source.authAttention?.selector ?? ""}
                  onChange={(e) =>
                    setSource({
                      authAttention: selectorCondition(e.target.value),
                    })
                  }
                />
              </label>
            </div>
          </fieldset>
          <fieldset>
            <legend>Records</legend>
            <label>
              Row selector
              <input
                required
                value={config.collection.rows}
                placeholder="article.result"
                onChange={(e) => setCollection({ rows: e.target.value })}
              />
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
                      <input
                        value={value.source.selector ?? ""}
                        placeholder="Blank reads the row itself"
                        onChange={(e) =>
                          field(index, { source: { ...value.source, selector: e.target.value } })
                        }
                      />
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
              <input
                value={config.collection.empty?.selector ?? ""}
                onChange={(e) =>
                  setCollection({
                    empty: selectorCondition(e.target.value),
                  })
                }
              />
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
      <fieldset>
        <legend>Preview the open page</legend>
        <p className="task-hint">
          Preview reads the current page. It does not navigate, apply filters or type values. Open
          the source in this profile first.
        </p>
        {openSessions.length > 0 ? (
          <div className="task-actions">
            <label>
              Open session
              <select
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
            <button
              type="button"
              className="button secondary"
              disabled={busy}
              onClick={() => void inspect()}
            >
              {stillWorking ? "Still working" : "Preview open page"}
            </button>
          </div>
        ) : (
          <p className="task-notice">
            No running session for this profile. Open it from Browser, then return to preview.
          </p>
        )}
        {preview && (
          <div className="task-preview" role="status">
            <strong>{preview.records.length} records captured</strong>
            <p>{preview.url}</p>
            <p>
              {preview.schemaMatched ? "Field schema matched." : "Field schema did not match."}{" "}
              {preview.emptyVerified ? "Empty state verified." : ""}{" "}
              {preview.truncated ? "Preview reached its limit." : ""}
            </p>
            {preview.issues.map((issue) => (
              <p key={issue}>{issue}</p>
            ))}
            <pre>
              {JSON.stringify(
                preview.records.slice(0, 3).map((record) => record.fields),
                null,
                2,
              )}
            </pre>
          </div>
        )}
      </fieldset>
      <div className="task-actions task-editor-footer">
        <button className="button primary" disabled={busy || !profiles.length}>
          {stillWorking ? "Still working" : busy ? "Working…" : "Save task"}
        </button>
        <button type="button" className="button secondary" disabled={busy} onClick={onClose}>
          Cancel
        </button>
      </div>
    </form>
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

function selectorCondition(selector: string): PageCondition | undefined {
  return selector ? { selector, state: "visible" } : undefined;
}
