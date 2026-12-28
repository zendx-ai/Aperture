import { useEffect, useRef, useState } from "react";
import { CircleHelp } from "lucide-react";
import type { InputMode, InputRule, Session } from "../shared/types";
import type { Execute } from "./client";
import { pacingLabel, saveWebsiteRule, WebsiteRuleEditor } from "./website-rules";

interface Props {
  session: Session;
  rules: InputRule[];
  execute: Execute;
  busy: boolean;
  onManageRules: () => void;
}

interface RuleEditing {
  rule: InputRule;
  expectedInputRules: InputRule[];
}

export function InputPacing({ session, rules, execute, busy, onManageRules }: Props) {
  const [editing, setEditing] = useState<RuleEditing | null>(null);
  const [error, setError] = useState("");
  const rememberButton = useRef<HTMLButtonElement>(null);
  const [helpOpen, setHelpOpen] = useState(false);
  const restoreFocus = useRef(false);
  const human = session.control === "human";
  const { pacing } = session;
  const hostname = pacing.hostname;
  const existingRule = rules.find((rule) => rule.hostname === hostname);
  const source =
    pacing.source === "task"
      ? "temporary override"
      : pacing.source === "website"
        ? "website rule"
        : "profile default";

  useEffect(() => {
    if (!editing && !busy && restoreFocus.current) {
      rememberButton.current?.focus();
      restoreFocus.current = false;
    }
  });

  function closeEditor() {
    restoreFocus.current = true;
    setEditing(null);
  }

  async function saveRule(rule: InputRule, onError: (message: string) => void) {
    if (!editing) return false;
    const saved = await saveWebsiteRule(
      execute,
      editing.expectedInputRules,
      rule.hostname,
      rule,
      onError,
    );
    if (saved) closeEditor();
    return saved;
  }

  return (
    <section className="input-pacing" aria-label="Input pacing controls">
      <div className="pacing-toolbar">
        <label className="pacing-choice">
          Pacing
          <select
            value={session.inputMode}
            aria-label="Input pacing"
            aria-describedby={`pacing-help${error ? " pacing-error" : ""}`}
            aria-invalid={!!error}
            disabled={busy || !human}
            onChange={(event) => {
              setError("");
              void execute(
                {
                  type: "session.pacing",
                  sessionId: session.id,
                  inputMode: event.target.value as InputMode,
                },
                { onError: setError },
              );
            }}
          >
            <option value="rules">Use website rules</option>
            <option value="instant">Fast</option>
            <option value="natural">Natural</option>
          </select>
        </label>
        <output className="pacing-effective" aria-live="polite" aria-label="Effective input pacing">
          <strong>{pacingLabel(pacing.mode)}</strong>
          <span> · {source}</span>
        </output>
        <button
          type="button"
          className="icon-button pacing-about"
          aria-label="About input pacing"
          title="About input pacing"
          aria-controls="pacing-help"
          aria-expanded={helpOpen}
          onClick={() => setHelpOpen(!helpOpen)}
        >
          <CircleHelp size={14} />
        </button>
        <button
          ref={rememberButton}
          className="text-button pacing-remember"
          disabled={busy || !hostname}
          title={
            hostname
              ? `Save pacing for ${hostname}`
              : "Open an HTTP or HTTPS website to save a rule"
          }
          aria-expanded={!!editing}
          aria-controls="current-website-rule"
          onClick={() =>
            editing
              ? closeEditor()
              : hostname &&
                setEditing({
                  rule: existingRule
                    ? { ...existingRule }
                    : { hostname, mode: pacing.mode, includeSubdomains: false },
                  expectedInputRules: rules.slice(),
                })
          }
        >
          {existingRule ? "Edit website rule" : "Remember for this site"}
        </button>
      </div>
      <p id="pacing-help" className="pacing-help" hidden={!helpOpen}>
        {!human ? "Take control to change pacing. " : ""}
        {session.inputMode === "rules"
          ? "Fast skips added delays. Natural varies mouse and keyboard timing."
          : "Overrides website rules until this session stops or control changes."}{" "}
        Changes apply between actions.
      </p>
      {error && (
        <p id="pacing-error" className="inline-error" role="alert">
          {error}
        </p>
      )}
      {editing && (
        <div className="current-website-rule" id="current-website-rule">
          <WebsiteRuleEditor
            key={editing.rule.hostname}
            initial={editing.rule}
            fixedHostname
            busy={busy}
            onSave={saveRule}
            onCancel={closeEditor}
          />
          {session.inputMode !== "rules" && (
            <p className="field-help">
              Your current {pacingLabel(pacing.mode)} override stays active. Choose Use website
              rules to follow the saved rule.
            </p>
          )}
          <button className="text-button" onClick={onManageRules}>
            Manage all website rules
          </button>
        </div>
      )}
    </section>
  );
}
