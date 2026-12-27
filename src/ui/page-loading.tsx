import { ArrowDown, ArrowUp, Gauge, Plus, RotateCcw, Trash2 } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type {
  LoadingDecision,
  PageLoading,
  ResourceRule,
  ResourceType,
} from "../shared/loading.types";
import { query } from "./client";
import { errorMessage } from "./common";
import "./page-loading.css";

const kinds: [ResourceType, string][] = [
  ["image", "Images"],
  ["media", "Video and audio"],
  ["script", "Scripts"],
  ["stylesheet", "Stylesheets"],
  ["font", "Fonts"],
  ["fetch", "Fetch and XHR"],
];

export function cleanLoading(input: PageLoading): PageLoading | null {
  const hide = input.hide?.map((s) => s.trim()).filter(Boolean);
  const rules = input.rules?.map((rule) => ({ ...rule, pattern: rule.pattern.trim() }));
  const origin = input.overrideOrigin?.trim().replace(/^(https?:\/\/[^/?#]+)\/$/i, "$1");
  const policy: PageLoading = {
    ...(input.images && input.images !== "load" ? { images: input.images } : {}),
    ...(input.blockMedia ? { blockMedia: true } : {}),
    ...(rules?.length ? { rules } : {}),
    ...(hide?.length ? { hide } : {}),
    ...(origin ? { overrideOrigin: origin } : {}),
  };
  return Object.keys(policy).length ? policy : null;
}

export function describeLoading(value?: PageLoading | null) {
  if (!value) return "Normal";
  const count = value.rules?.length ?? 0;
  const parts = [];
  if (value.images === "placeholder" && value.blockMedia) parts.push("Save bandwidth");
  if (count) parts.push(count + (count === 1 ? " rule" : " rules"));
  if (value.overrideOrigin) parts.push("Test site");
  return parts.join(" · ") || "Custom";
}

function TrafficPreview({ config }: { config: PageLoading }) {
  const [resource, setResource] = useState<ResourceType>("image");
  const [sample, setSample] = useState("");
  const [result, setResult] = useState<LoadingDecision>();
  const [error, setError] = useState("");
  const [checking, setChecking] = useState(false);
  const current = useRef<AbortController>(null);
  useEffect(() => {
    setResult(undefined);
    setError("");
    setChecking(false);
    return () => current.current?.abort();
  }, [config, resource, sample]);
  async function preview() {
    current.current?.abort();
    const request = new AbortController();
    current.current = request;
    setResult(undefined);
    setError("");
    const url = URL.parse(sample.trim());
    if (!url || url.username || url.password || !["https:", "http:"].includes(url.protocol)) {
      setError("Enter an HTTP or HTTPS address without credentials.");
      return;
    }
    setChecking(true);
    try {
      const answer = await query(
        {
          type: "pageLoading.preview",
          omitState: true,
          input: {
            pageLoading: cleanLoading(config) ?? undefined,
            resource,
            url: url.origin + url.pathname,
          },
        },
        request.signal,
      );
      if (request.signal.aborted) return;
      if (!answer.data.decision) throw new Error("No preview returned. Check the local service.");
      setResult(answer.data.decision);
    } catch (err) {
      if (!request.signal.aborted) setError(errorMessage(err, "Could not preview this rule."));
    } finally {
      if (!request.signal.aborted) setChecking(false);
    }
  }
  return (
    <div className="loading-try">
      <h4>Test a request</h4>
      <div className="loading-sample">
        <select
          aria-label="Test resource type"
          value={resource}
          onChange={(e) => setResource(e.target.value as ResourceType)}
        >
          {kinds.map(([key, text]) => (
            <option key={key} value={key}>
              {text}
            </option>
          ))}
        </select>
        <input
          placeholder="https://example.org/photo"
          value={sample}
          aria-label="Test URL"
          autoComplete="off"
          spellCheck={false}
          maxLength={8192}
          onChange={(e) => setSample(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.nativeEvent.isComposing) {
              e.preventDefault();
              void preview();
            }
          }}
        />
      </div>
      <div className="button-row wrap">
        <button
          type="button"
          className="button secondary small"
          disabled={checking || !sample.trim()}
          onClick={() => void preview()}
        >
          {checking ? "Checking…" : "Preview request"}
        </button>
        {result ? (
          <span className="loading-result" role="status">
            {result.action === "allow"
              ? "Allow"
              : result.action === "block"
                ? "Block"
                : "Show placeholder"}{" "}
            · {result.rule ? "Rule " + result.rule : "Profile default"}
          </span>
        ) : (
          <span className="field-help">No site request is sent.</span>
        )}
      </div>
      {error && (
        <div className="inline-error" role="alert">
          {error}
        </div>
      )}
    </div>
  );
}

export function PageLoadingFields({
  config,
  change,
}: {
  config: PageLoading;
  change: (draft: PageLoading) => void;
}) {
  const rules = config.rules ?? [];
  const [keys, setKeys] = useState(() => rules.map((_, i) => i));
  const serial = useRef(rules.length);
  const area = useRef<HTMLDetailsElement>(null);
  const target = useRef<string | null>(null);
  const [notice, setNotice] = useState("");
  useLayoutEffect(() => {
    if (!target.current) return;
    area.current?.querySelector<HTMLElement>(target.current)?.focus();
    target.current = null;
  }, [keys]);
  const save = config.images === "placeholder" && !!config.blockMedia;
  const policy = cleanLoading(config);
  const update = (fields: Partial<PageLoading>) => change({ ...config, ...fields });
  function setRule(i: number, fields: Partial<ResourceRule>) {
    update({ rules: rules.map((row, index) => (index === i ? { ...row, ...fields } : row)) });
  }
  function move(i: number, by: number) {
    const to = i + by;
    const next = [...rules];
    const order = [...keys];
    [next[i], next[to]] = [next[to], next[i]];
    [order[i], order[to]] = [order[to], order[i]];
    const down = to === 0 || (by > 0 && to < rules.length - 1);
    target.current = '[aria-label="Move rule ' + (to + 1) + (down ? " down" : " up") + '"]';
    setNotice("Rule moved to position " + (to + 1) + ".");
    setKeys(order);
    update({ rules: next });
  }
  function addRule() {
    target.current = '[aria-label="Rule ' + (rules.length + 1) + ' pattern"]';
    setNotice("");
    setKeys([...keys, serial.current++]);
    update({ rules: [...rules, { action: "block", resource: "image", pattern: "" }] });
  }
  function removeRule(i: number) {
    target.current =
      rules.length === 1
        ? ".loading-rule-header button"
        : '[aria-label="Rule ' + Math.min(i + 1, rules.length - 1) + ' pattern"]';
    setNotice("Rule " + (i + 1) + " removed.");
    setKeys(keys.filter((_, j) => j !== i));
    update({ rules: rules.filter((_, j) => j !== i) });
  }
  return (
    <details className="form-details loading-options" id="profile-loading" ref={area}>
      <summary>
        Page loading <span className="badge neutral">{describeLoading(policy)}</span>
      </summary>
      <div className="details-fields">
        <button
          type="button"
          className="loading-preset"
          aria-label="Save bandwidth"
          aria-pressed={save}
          onClick={() =>
            update(
              save
                ? { images: "load", blockMedia: false }
                : { images: "placeholder", blockMedia: true },
            )
          }
        >
          <Gauge size={19} aria-hidden="true" />
          <span>
            <strong>Save bandwidth</strong>
            <small>Use image placeholders and skip video and audio.</small>
          </span>
          <span aria-hidden="true" className="loading-switch" />
        </button>
        <div className="loading-pair">
          <label className="field">
            Images
            <select
              aria-label="Images"
              value={config.images ?? "load"}
              onChange={(e) => update({ images: e.target.value as PageLoading["images"] })}
            >
              <option value="load">Load images</option>
              <option value="placeholder">Show placeholders</option>
              <option value="block">Block images</option>
            </select>
          </label>
          <label className="checkbox-field">
            <input
              type="checkbox"
              checked={!!config.blockMedia}
              onChange={(e) => update({ blockMedia: e.target.checked })}
            />
            Skip video and audio
          </label>
        </div>
        <p className="field-help">
          Placeholders keep sizes set by the site. Streams fetched as data may need a Fetch and XHR
          rule.
        </p>
        <div className="loading-rule-header">
          <h4>Request rules</h4>
          <button
            type="button"
            className="button secondary small"
            disabled={rules.length >= 24}
            onClick={addRule}
          >
            <Plus size={14} />
            Add rule
          </button>
        </div>
        <span className="sr-only" aria-live="polite">
          {notice}
        </span>
        <p className="field-help">
          The first match wins, before the defaults above. Use * for any path text. Only GET
          requests match. Leave out queries and private data.
        </p>
        {rules.map((rule, i) => {
          const label = "Rule " + (i + 1);
          return (
            <fieldset className="loading-rule" key={keys[i]}>
              <legend>{label}</legend>
              <div className="loading-rule-controls">
                <select
                  aria-label={label + " action"}
                  value={rule.action}
                  onChange={(e) => setRule(i, { action: e.target.value as ResourceRule["action"] })}
                >
                  <option value="allow">Allow</option>
                  <option value="block">Block</option>
                </select>
                <select
                  aria-label={label + " resource"}
                  value={rule.resource === "xhr" ? "fetch" : rule.resource}
                  onChange={(e) => setRule(i, { resource: e.target.value as ResourceType })}
                >
                  {kinds.map(([key, text]) => (
                    <option key={key} value={key}>
                      {text}
                    </option>
                  ))}
                </select>
                <div className="loading-rule-actions">
                  <button
                    type="button"
                    className="button quiet small"
                    aria-label={"Move rule " + (i + 1) + " up"}
                    disabled={!i}
                    onClick={() => move(i, -1)}
                  >
                    <ArrowUp size={15} />
                  </button>
                  <button
                    type="button"
                    className="button quiet small"
                    aria-label={"Move rule " + (i + 1) + " down"}
                    disabled={i === rules.length - 1}
                    onClick={() => move(i, 1)}
                  >
                    <ArrowDown size={15} />
                  </button>
                  <button
                    type="button"
                    className="button quiet small"
                    aria-label={"Remove rule " + (i + 1)}
                    onClick={() => removeRule(i)}
                  >
                    <Trash2 size={14} />
                  </button>
                </div>
              </div>
              <input
                aria-label={label + " pattern"}
                spellCheck={false}
                autoComplete="off"
                placeholder="https://assets.example.org/promos/*"
                value={rule.pattern}
                maxLength={320}
                onChange={(e) => setRule(i, { pattern: e.target.value })}
              />
            </fieldset>
          );
        })}
        <TrafficPreview config={config} />
        <label className="field">
          Hide elements
          <textarea
            aria-label="Hide elements"
            rows={2}
            spellCheck={false}
            placeholder={".sponsor\n#newsletter"}
            value={config.hide?.join("\n") ?? ""}
            onChange={(e) => update({ hide: e.target.value.split("\n") })}
          />
          <span className="field-help">
            One class, ID or data attribute per line, such as <code>aside[data-ad]</code>. Hiding an
            element does not stop its download.
          </span>
        </label>
        <label className="field">
          Test site for page overrides
          <input
            aria-label="Test site for page overrides"
            value={config.overrideOrigin ?? ""}
            autoComplete="off"
            placeholder="https://test.example.org"
            spellCheck={false}
            maxLength={260}
            onChange={(e) => update({ overrideOrigin: e.target.value })}
          />
          <span className="field-help">
            Optional. Use an exact HTTPS or local origin. Your test server must opt in. Preview HTML
            and script edits in Browser → Details after launch.
          </span>
        </label>
        {config.overrideOrigin?.trim() && (
          <details className="loading-setup">
            <summary>How to offer a test response</summary>
            <p className="field-help">
              Use these response headers on the HTML or script you want to test. Serve public,
              uncompressed UTF-8 text with a content length of up to 128 KiB.
            </p>
            <code>
              X-Aperture-Overrides: allow
              <br />
              Cache-Control: no-store
            </code>
          </details>
        )}
        <button
          className="button quiet small"
          type="button"
          disabled={!policy}
          onClick={() => {
            setNotice("");
            setKeys([]);
            change({});
            area.current?.querySelector<HTMLButtonElement>(".loading-preset")?.focus();
          }}
        >
          <RotateCcw size={14} />
          Reset page loading
        </button>
      </div>
    </details>
  );
}
