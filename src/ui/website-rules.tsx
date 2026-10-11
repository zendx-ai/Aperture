import { PendingLabel } from "./pending-label";
import { useId, useRef, useState, useEffect, type FormEvent } from "react";
import { Plus, Pencil, Trash2 } from "lucide-react";
import type { InputRule, InteractionMode } from "../shared/types";
import type { Execute } from "./client";

export function pacingLabel(mode: InteractionMode) {
  return mode === "natural" ? "Natural" : "Fast";
}

export async function saveWebsiteRule(
  execute: Execute,
  expectedInputRules: InputRule[],
  previousHostname: string | undefined,
  rule: InputRule,
  onError: (message: string) => void,
) {
  const result = await execute(
    {
      type: "settings.update",
      input: {
        inputRules: [
          ...expectedInputRules.filter((item) => item.hostname !== previousHostname),
          rule,
        ],
        expectedInputRules,
      },
    },
    { success: "Website rule saved.", onError: onError },
  );
  return !!result;
}

interface EditorProps {
  initial: InputRule;
  fixedHostname?: boolean;
  busy: boolean;
  onSave: (rule: InputRule, onError: (message: string) => void) => Promise<boolean>;
  onCancel: () => void;
}

type RuleEditing =
  | { kind: "new"; expectedInputRules: InputRule[] }
  | { kind: "edit"; rule: InputRule; expectedInputRules: InputRule[] };

export function WebsiteRuleEditor({ initial, fixedHostname, busy, onSave, onCancel }: EditorProps) {
  const id = useId();
  const hostnameInput = useRef<HTMLInputElement>(null);
  const modeInput = useRef<HTMLSelectElement>(null);
  const [hostname, setHostname] = useState(initial.hostname);
  const [mode, setMode] = useState(initial.mode);
  const [includeSubdomains, setIncludeSubdomains] = useState(initial.includeSubdomains);
  const [error, setError] = useState("");

  useEffect(() => {
    (fixedHostname ? modeInput.current : hostnameInput.current)?.focus();
  }, [fixedHostname]);

  async function save(event: FormEvent) {
    event.preventDefault();
    setError("");
    if (!hostname.trim()) {
      setError("Enter a website, such as example.com.");
      hostnameInput.current?.focus();
      return;
    }
    await onSave({ hostname: hostname.trim(), includeSubdomains, mode }, setError);
  }

  return (
    <form className="website-rule-editor" onSubmit={(event) => void save(event)}>
      <div className="website-rule-fields">
        <label className="field">
          Website
          {fixedHostname ? (
            <span className="rule-hostname">{hostname}</span>
          ) : (
            <input
              ref={hostnameInput}
              value={hostname}
              onChange={(event) => {
                setHostname(event.target.value);
                setError("");
              }}
              placeholder="example.com or https://example.com"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              disabled={busy}
              required
              aria-describedby={`${id}-scope${error ? ` ${id}-error` : ""}`}
              aria-invalid={!!error}
            />
          )}
        </label>
        <label className="field">
          Website pacing
          <select
            ref={modeInput}
            aria-label="Website pacing"
            value={mode}
            onChange={(event) => setMode(event.target.value as InteractionMode)}
            disabled={busy}
          >
            <option value="instant">Fast</option>
            <option value="natural">Natural</option>
          </select>
        </label>
      </div>
      <label className="checkbox-field">
        <input
          type="checkbox"
          checked={includeSubdomains}
          onChange={(event) => setIncludeSubdomains(event.target.checked)}
          disabled={busy}
          aria-describedby={`${id}-scope`}
        />
        <span>Also apply to subdomains</span>
      </label>
      <p id={`${id}-scope`} className="field-help">
        {includeSubdomains
          ? "Includes subdomains such as shop.example.com. "
          : "This exact website only. "}
        Applies across profiles when using website rules.
      </p>
      {error && (
        <p id={`${id}-error`} className="inline-error" role="alert">
          {error}
        </p>
      )}
      <div className="button-row">
        <button className="button small primary" disabled={busy}>
          <PendingLabel type="settings.update" target={{ settings: true }}>
            {busy ? "Saving…" : "Save website rule"}
          </PendingLabel>
        </button>
        <button type="button" className="button small secondary" onClick={onCancel} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}

export function WebsiteRules({
  rules,
  execute,
  busy,
}: {
  rules: InputRule[];
  execute: Execute;
  busy: boolean;
}) {
  const [editing, setEditing] = useState<RuleEditing | null>(null);
  const addButton = useRef<HTMLButtonElement>(null);
  const restoreFocus = useRef(false);

  useEffect(() => {
    if (!editing && !busy && restoreFocus.current) {
      addButton.current?.focus();
      restoreFocus.current = false;
    }
  });

  function closeEditor() {
    restoreFocus.current = true;
    setEditing(null);
  }

  async function save(rule: InputRule, onError: (message: string) => void) {
    if (!editing) return false;
    const previousHostname = editing.kind === "edit" ? editing.rule.hostname : undefined;
    const saved = await saveWebsiteRule(
      execute,
      editing.expectedInputRules,
      previousHostname,
      rule,
      onError,
    );
    if (saved) closeEditor();
    return saved;
  }

  return (
    <section
      className="settings-section website-rules-section"
      aria-labelledby="website-rules-title"
    >
      <div className="settings-description">
        <h2 id="website-rules-title">Website rules</h2>
        <p>
          Set pacing once for a website, across all profiles. An explicit Fast or Natural choice
          takes priority.
        </p>
      </div>
      <div className="settings-controls">
        {rules.length ? (
          <ul className="website-rule-list" aria-label="Saved website rules">
            {rules.map((rule) => (
              <li className="website-rule-row" key={rule.hostname}>
                <div className="website-rule-summary">
                  <strong>{rule.hostname}</strong>
                  <span>{rule.includeSubdomains ? "Includes subdomains" : "Exact website"}</span>
                </div>
                <span className="rule-mode">{pacingLabel(rule.mode)}</span>
                <button
                  className="icon-button"
                  aria-label={`Edit rule for ${rule.hostname}`}
                  title="Edit website rule"
                  disabled={busy || editing !== null}
                  onClick={() =>
                    setEditing({ kind: "edit", rule, expectedInputRules: rules.slice() })
                  }
                >
                  <Pencil size={14} />
                </button>
                <button
                  className="icon-button"
                  aria-label={`Remove rule for ${rule.hostname}`}
                  title="Remove website rule"
                  disabled={busy || editing !== null}
                  onClick={() => {
                    void execute(
                      {
                        type: "settings.update",
                        input: {
                          inputRules: rules.filter((item) => item.hostname !== rule.hostname),
                          expectedInputRules: rules,
                        },
                      },
                      { success: `Rule for ${rule.hostname} removed.` },
                    ).then((result) => {
                      if (result) closeEditor();
                    });
                  }}
                >
                  <Trash2 size={14} />
                </button>
              </li>
            ))}
          </ul>
        ) : (
          <p className="website-rules-empty">
            No website rules yet. Sessions use their profile's input pacing unless you choose an
            override.
          </p>
        )}
        <button
          ref={addButton}
          className="button small secondary"
          disabled={busy || editing !== null}
          onClick={() => setEditing({ kind: "new", expectedInputRules: rules.slice() })}
        >
          <Plus size={14} /> Add website rule
        </button>
        {editing && (
          <WebsiteRuleEditor
            key={editing.kind === "new" ? "new" : editing.rule.hostname}
            initial={
              editing.kind === "new"
                ? { hostname: "", includeSubdomains: false, mode: "natural" }
                : editing.rule
            }
            busy={busy}
            onSave={save}
            onCancel={closeEditor}
          />
        )}
        <p className="field-help">
          The closest matching website wins. Without a match, the profile default applies.
        </p>
      </div>
    </section>
  );
}
