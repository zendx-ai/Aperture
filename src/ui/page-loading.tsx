import { ArrowDown, ArrowUp, Gauge, Plus, RotateCcw, Trash2 } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type {
  DirectStaticPolicy,
  DirectStaticResource,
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
  ["other", "Other files"],
];

export function minimalSSRLoading(config: PageLoading = {}): PageLoading {
  return {
    ...config,
    images: "placeholder",
    blockMedia: true,
    blockAnalytics: true,
    rules: [
      ...(config.rules ?? []),
      ...(["script", "stylesheet", "font"] as const).map((resource) => ({
        action: "block" as const,
        resource,
        pattern: "*",
      })),
    ],
  };
}

const directStaticKinds: [DirectStaticResource, string][] = [
  ["image", "Images"],
  ["media", "Video and audio"],
  ["font", "Fonts"],
  ["stylesheet", "Stylesheets"],
  ["script", "Scripts"],
];
const defaultDirectStaticKinds: DirectStaticResource[] = ["image", "media", "font", "stylesheet"];

function cleanDirectStatic(input?: DirectStaticPolicy): DirectStaticPolicy | undefined {
  if (!input?.enabled) return undefined;
  const hosts = input.hosts?.map((h) => h.trim().toLowerCase()).filter(Boolean);
  const resources = input.resources?.length ? input.resources : undefined;
  return {
    enabled: true,
    ...(resources ? { resources } : {}),
    ...(hosts?.length ? { hosts } : {}),
  };
}

export function cleanLoading(input: PageLoading): PageLoading | null {
  const hide = input.hide?.map((s) => s.trim()).filter(Boolean);
  const rules = input.rules?.map((rule) => ({
    ...rule,
    site: rule.site?.trim().replace(/^(https?:\/\/[^/?#]+)\/$/i, "$1") || undefined,
    pattern: rule.pattern.trim(),
  }));
  const origin = input.overrideOrigin?.trim().replace(/^(https?:\/\/[^/?#]+)\/$/i, "$1");
  const directStatic = cleanDirectStatic(input.directStatic);
  const policy: PageLoading = {
    ...(input.images && input.images !== "load" ? { images: input.images } : {}),
    ...(input.blockMedia ? { blockMedia: true } : {}),
    ...(input.blockAnalytics ? { blockAnalytics: true } : {}),
    ...(directStatic ? { directStatic } : {}),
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
  if (value.blockAnalytics) parts.push("Analytics blocked");
  if (value.directStatic?.enabled) parts.push("Direct static");
  if (count) parts.push(count + (count === 1 ? " rule" : " rules"));
  if (value.overrideOrigin) parts.push("Test\u00a0site");
  return parts.join(" · ") || "Custom";
}

function PasteFileRule({
  onAdd,
  disabled,
}: {
  onAdd: (r: ResourceRule) => void;
  disabled: boolean;
}) {
  const [text, change] = useState("");
  const [error, report] = useState("");
  const details = useRef<HTMLDetailsElement>(null);
  function insert() {
    try {
      const raw = JSON.parse(text) as ResourceRule;
      const resource = kinds.find(([key]) => key === raw.resource)?.[0];
      const site = typeof raw.site === "string" ? URL.parse(raw.site) : null;
      const file = typeof raw.pattern === "string" ? URL.parse(raw.pattern) : null;
      if (
        !site ||
        !file ||
        !resource ||
        raw.action !== "block" ||
        raw.site !== site.origin ||
        !["https:", "http:"].includes(site.protocol) ||
        !["https:", "http:"].includes(file.protocol) ||
        file.origin + file.pathname !== raw.pattern ||
        raw.pattern.includes("*") ||
        raw.pattern.length > 320 ||
        Object.keys(raw).length !== 4
      )
        throw new Error();
      onAdd({ action: "block", resource, pattern: raw.pattern, site: raw.site });
      change("");
      report("");
      if (details.current) details.current.open = false;
    } catch {
      report("Paste one exact block rule copied from Page files.");
    }
  }
  return (
    <details className="paste-file-rule" ref={details}>
      <summary>Paste file rule</summary>
      <p>
        Copy a rule in Browser → Details → Page files. Review the website and address before saving.
        The new rule goes first.
      </p>
      <textarea
        aria-label="Copied file rule"
        placeholder="Paste the copied rule here"
        value={text}
        onChange={(e) => {
          change(e.target.value);
          report("");
        }}
        autoComplete="off"
        rows={2}
        spellCheck={false}
      />
      <button
        className="button secondary small"
        type="button"
        disabled={disabled || !text.trim()}
        onClick={insert}
      >
        Insert rule
      </button>
      {error && (
        <p role="alert" className="inline-error">
          {error}
        </p>
      )}
    </details>
  );
}

function TrafficPreview({ config }: { config: PageLoading }) {
  const [resource, setResource] = useState<ResourceType>("image");
  const [sample, setSample] = useState("");
  const [testSite, setTestSite] = useState<string>();
  const firstSite = config.rules?.find((rule) => rule.site?.trim())?.site;
  useLayoutEffect(() => setTestSite(undefined), [firstSite]);
  const site = firstSite ? (testSite ?? firstSite).trim() : undefined;
  const [result, setResult] = useState<LoadingDecision>();
  const [error, setError] = useState("");
  const [checking, setChecking] = useState(false);
  const current = useRef<AbortController>(null);
  useEffect(() => {
    setResult(undefined);
    setError("");
    setChecking(false);
    return () => current.current?.abort();
  }, [config, resource, sample, site]);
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
    if (site !== undefined) {
      const parsed = URL.parse(site);
      if (
        !parsed ||
        !["http:", "https:"].includes(parsed.protocol) ||
        (site !== parsed.origin && site !== parsed.origin + "/")
      ) {
        setError(
          "Enter an exact HTTP or HTTPS website origin, for example https://news.example.org.",
        );
        return;
      }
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
            site,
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
      {firstSite && (
        <label className="field">
          Website loading the file
          <input
            aria-label="Test website"
            value={testSite ?? firstSite}
            onChange={(e) => setTestSite(e.target.value)}
            placeholder="https://news.example.org"
            spellCheck={false}
            autoComplete="off"
          />
        </label>
      )}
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
                : result.action === "direct"
                  ? "Load directly (bypass proxy)"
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
  strictProxy,
}: {
  config: PageLoading;
  change: (draft: PageLoading) => void;
  strictProxy?: boolean;
}) {
  const rules = config.rules ?? [];
  const [keys, setKeys] = useState(() => rules.map((_, i) => i));
  const serial = useRef(rules.length);
  const area = useRef<HTMLDetailsElement>(null);
  const target = useRef<string | null>(null);
  const [notice, setNotice] = useState("");
  const [preset, setPreset] = useState<{
    before: PageLoading;
    added: ResourceRule[];
  } | null>(null);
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
  function addRule(copied?: ResourceRule) {
    target.current = '[aria-label="Rule ' + (copied ? 1 : rules.length + 1) + ' pattern"]';
    setNotice("");
    const key = serial.current++;
    setKeys(copied ? [key, ...keys] : [...keys, key]);
    update({
      rules: copied
        ? [copied, ...rules]
        : [...rules, { action: "block", resource: "any", pattern: "" }],
    });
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
        <h4>Defaults for all sites in this profile</h4>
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
        <button
          type="button"
          className="loading-preset"
          aria-label={preset ? "Undo Minimal SSR" : "Minimal SSR"}
          disabled={!preset && rules.length > 21}
          onClick={() => {
            if (preset) {
              const retained = rules.filter((rule) => !preset.added.includes(rule));
              const order = keys.filter((_, i) => !preset.added.includes(rules[i]));
              change({
                ...config,
                images: config.images === "placeholder" ? preset.before.images : config.images,
                blockMedia:
                  config.blockMedia === true ? preset.before.blockMedia : config.blockMedia,
                blockAnalytics: config.blockAnalytics
                  ? preset.before.blockAnalytics
                  : config.blockAnalytics,
                rules: retained,
              });
              setKeys(order);
              setPreset(null);
              setNotice("Minimal SSR additions removed. Other rule edits are kept.");
            } else {
              const next = minimalSSRLoading(config);
              setPreset({ before: config, added: next.rules!.slice(rules.length) });
              setKeys([...keys, ...[0, 1, 2].map(() => serial.current++)]);
              change(next);
              setNotice("Minimal SSR applied after existing rules.");
            }
          }}
        >
          <Gauge size={19} aria-hidden="true" />
          <span>
            <strong>{preset ? "Undo Minimal SSR" : "Minimal SSR"}</strong>
            <small>
              Use image placeholders and skip media, scripts, stylesheets, fonts and common
              analytics. Existing rules take priority. Keep documents and data requests.
            </small>
          </span>
        </button>
        <p className="field-help">
          For server-rendered pages. Interactive sites and verification challenges may stop working.
          All settings stay editable. Undo before closing this editor, or remove the added rules and
          adjust image and media defaults later. Edited preset rules are kept by Undo.
          {rules.length > 21 && !preset && " Make room for three rules to apply this preset."}
        </p>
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
        <label className="checkbox-field">
          <input
            type="checkbox"
            checked={!!config.blockAnalytics}
            onChange={(event) => update({ blockAnalytics: event.target.checked })}
          />
          Block common analytics requests
        </label>
        <p className="field-help">
          Applies to GET requests for Google Analytics, Tag Manager, DoubleClick statistics and
          WordPress statistics. Existing allow rules take priority. Placeholders preserve sizes set
          by the site. To limit a block to one site, use Request rules below. Streams fetched as
          data may need a Fetch and XHR rule.
        </p>
        <h4>Direct static assets (bypass proxy)</h4>
        <label className="checkbox-field">
          <input
            type="checkbox"
            checked={!!config.directStatic?.enabled}
            disabled={!!strictProxy}
            onChange={(e) =>
              update({
                directStatic: e.target.checked
                  ? {
                      enabled: true,
                      resources: config.directStatic?.resources?.length
                        ? config.directStatic.resources
                        : [...defaultDirectStaticKinds],
                      hosts: config.directStatic?.hosts,
                    }
                  : undefined,
              })
            }
          />
          Load selected static assets directly (bypass proxy)
        </label>
        <p className="field-help">
          {strictProxy
            ? "Disabled while strictProxy is enabled because direct static fetches reveal the host IP."
            : "Off by default. Asset servers and CDNs see your host IP instead of the proxy IP. Documents, fetch/XHR, WebSockets, and cookies remain on the assigned proxy. Explicit allow rules keep matched assets on the proxy."}
        </p>
        {config.directStatic?.enabled && !strictProxy && (
          <div className="details-fields">
            <div className="loading-pair">
              {directStaticKinds.map(([kind, label]) => {
                const selected = config.directStatic?.resources?.length
                  ? config.directStatic.resources
                  : defaultDirectStaticKinds;
                const checked = selected.includes(kind);
                return (
                  <label className="checkbox-field" key={kind}>
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) => {
                        const next = e.target.checked
                          ? [...selected.filter((r) => r !== kind), kind]
                          : selected.filter((r) => r !== kind);
                        update({
                          directStatic: {
                            ...config.directStatic!,
                            enabled: true,
                            resources: next,
                          },
                        });
                      }}
                    />
                    {label}
                  </label>
                );
              })}
            </div>
            <label className="field">
              Optional host allowlist (comma or newline separated)
              <textarea
                aria-label="Direct static host allowlist"
                placeholder="*.cdn.example.org, images.example.com"
                rows={2}
                spellCheck={false}
                value={(config.directStatic?.hosts ?? []).join("\n")}
                onChange={(e) => {
                  const hosts = e.target.value
                    .split(/[\s,]+/)
                    .map((h) => h.trim())
                    .filter(Boolean);
                  update({
                    directStatic: {
                      ...config.directStatic!,
                      enabled: true,
                      hosts: hosts.length ? hosts : undefined,
                    },
                  });
                }}
              />
            </label>
          </div>
        )}
        <div className="loading-rule-header">
          <h4>Request rules</h4>
          <button
            type="button"
            className="button secondary small"
            disabled={rules.length >= 24}
            onClick={() => addRule()}
          >
            <Plus size={14} />
            Add rule
          </button>
        </div>
        <span className="sr-only" aria-live="polite">
          {notice}
        </span>
        <p className="field-help">
          First match wins. Use * for any path text. Only GET requests match. Leave the website
          field blank for all sites. Leave out queries and private data.
        </p>
        <PasteFileRule onAdd={addRule} disabled={rules.length >= 24} />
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
                  onChange={(e) =>
                    setRule(i, { resource: e.target.value as ResourceRule["resource"] })
                  }
                >
                  <option value="any">Any file type</option>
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
              <label className="field">
                File URL or pattern
                <input
                  aria-label={label + " pattern"}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="https://assets.example.org/promos/*"
                  value={rule.pattern}
                  maxLength={320}
                  onChange={(e) => setRule(i, { pattern: e.target.value })}
                />
              </label>
              <label className="field">
                Only on this website (optional)
                <input
                  aria-label={label + " website"}
                  value={rule.site ?? ""}
                  maxLength={260}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="All websites, or https://news.example.org"
                  onChange={(e) => setRule(i, { site: e.target.value })}
                />
              </label>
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
            setPreset(null);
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
