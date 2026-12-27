import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Code2, RotateCw, X } from "lucide-react";
import type {
  OverridePreview,
  OverrideRequest,
  OverrideResource,
  PageOverrides,
} from "../shared/loading.types";
import type { CommandResult } from "../shared/types";
import { bytes, errorMessage } from "./common";
import { requestJson } from "./request";
import { useClient } from "./client";
import "./page-overrides.css";

interface Props {
  sessionId: string;
  origin: string;
  human: boolean;
  activeCount: number;
}
export function PageOverrideButton({ sessionId, origin, human, activeCount }: Props) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const { connectionError } = useClient();
  return (
    <>
      <button
        type="button"
        ref={trigger}
        className="button secondary overrides-button"
        disabled={!human || !!connectionError}
        onClick={() => setOpen(true)}
      >
        <Code2 size={16} />
        Page overrides
      </button>
      {activeCount > 0 && (
        <p className="field-help" role="status">
          {activeCount} {activeCount === 1 ? "override" : "overrides"} enabled
        </p>
      )}
      {!human && (
        <p className="field-help">Only the current controller can review this test site.</p>
      )}
      {open &&
        human &&
        !connectionError &&
        createPortal(
          <OverrideEditor
            sessionId={sessionId}
            origin={origin}
            close={() => {
              setOpen(false);
              requestAnimationFrame(() => trigger.current?.focus({ preventScroll: true }));
            }}
          />,
          document.body,
        )}
    </>
  );
}

function sourceLabel(source: OverrideResource) {
  const status = source.enabled ? " · Enabled" : source.state === "changed" ? " · Changed" : "";
  return (
    (source.resource === "script" ? "Script" : "HTML") +
    " · " +
    new URL(source.url).pathname +
    status
  );
}

// Exact matches share one set of unchanged spans. Render the complete source
// as plain text for very large edit counts instead of mounting thousands of marks.
function comparison(preview: OverridePreview, find: string, replacement: string) {
  const { before, after, matches } = preview;
  if (preview.mode === "replace" && find && matches <= 512) {
    const parts = before.split(find);
    if (parts.length === matches + 1 && parts.join(replacement) === after) {
      const render = (value: string) =>
        parts.map((part, i) => (
          <span key={i}>
            {i > 0 && <mark>{value}</mark>}
            {part}
          </span>
        ));
      return { before: render(find), after: render(replacement) };
    }
  }
  if (preview.mode === "map") {
    const lines = (text: string) => text.match(/[^\n]*\n|[^\n]+$/g) ?? [];
    const left = lines(before),
      right = lines(after);
    // Only highlight aligned changes. For insertions and deletions a positional
    // comparison can imply that an entire unchanged suffix has been rewritten.
    if (left.length === right.length && left.length > 1 && left.length <= 512) {
      const render = (side: string[]) =>
        side.map((line, i) => (left[i] === right[i] ? line : <mark key={i}>{line}</mark>));
      return { before: render(left), after: render(right) };
    }
    // Focus the changed range for minified or differently sized files.
    // Iterate by code point to avoid tearing Unicode characters.
    const a = Array.from(before),
      b = Array.from(after);
    let start = 0,
      tail = 0;
    const shared = Math.min(a.length, b.length);
    while (start < shared && a[start] === b[start]) start++;
    while (tail < shared - start && a.at(-1 - tail) === b.at(-1 - tail)) tail++;
    const range = (data: string[]) => {
      const end = data.length - tail;
      return (
        <>
          {data.slice(0, start).join("")}
          <mark>{data.slice(start, end).join("")}</mark>
          {data.slice(end).join("")}
        </>
      );
    };
    return { before: range(a), after: range(b) };
  }
  return { before, after };
}

function CodeBlock({ children, title }: { children: ReactNode; title: string }) {
  const pre = useRef<HTMLPreElement>(null);
  useLayoutEffect(() => {
    const el = pre.current,
      mark = el?.querySelector("mark");
    if (el && mark) el.scrollTop = Math.max(0, mark.offsetTop - 36);
  }, []);
  return (
    <div>
      <h4>{title}</h4>
      <pre tabIndex={0} dir="ltr" ref={pre} aria-label={title}>
        {children}
      </pre>
    </div>
  );
}

function OverrideEditor({
  sessionId,
  origin,
  close,
}: {
  sessionId: string;
  origin: string;
  close: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const { refresh } = useClient();
  const review = useRef<HTMLElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const [catalog, setCatalog] = useState<PageOverrides>();
  const [selected, setSelected] = useState("");
  const [mode, setMode] = useState<"map" | "replace">("replace");
  const [find, setFind] = useState("");
  const [replacement, setReplacement] = useState("");
  const [file, setFile] = useState<File>();
  const [preview, setPreview] = useState<OverridePreview>();
  const [original, setOriginal] = useState<string>();
  const [activeText, setActiveText] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const active = useRef<AbortController>(null);
  const source = catalog?.resources.find((s) => s.id === selected);
  const enabled = catalog?.resources.filter((item) => item.enabled).length ?? 0;
  const diff = preview && comparison(preview, find, replacement);
  function clearPreview() {
    setPreview(undefined);
    setError("");
    setMessage("");
  }
  function choose(id: string) {
    clearPreview();
    setOriginal(undefined);
    setActiveText(undefined);
    setSelected(id);
    setFile(undefined);
    setFind("");
    setReplacement("");
  }
  async function run(input: OverrideRequest, view?: "active" | "original") {
    if (active.current) return;
    const request = new AbortController();
    active.current = request;
    setBusy(true);
    clearPreview();
    try {
      const response = await requestJson<CommandResult>(
        "/api/command",
        {
          method: "POST",
          body: JSON.stringify({ type: "session.overrides", input, sessionId, omitState: true }),
          signal: request.signal,
        },
        { kind: input.operation === "list" || input.operation === "source" ? "read" : "command" },
      );
      if (request.signal.aborted) return;
      const data = response.data.overrides;
      if (!data || data.origin !== origin)
        throw new Error("This test site changed. Reopen the review.");
      const current = data.resources.find((s) => s.id === selected);
      if (!current) {
        const same = data.resources.find(
          (s) => s.url === source?.url && s.resource === source.resource,
        );
        choose(same?.id ?? data.resources[0]?.id ?? "");
        if (source && !same)
          setMessage("The selected resource is no longer available. Check the new selection.");
      }
      setCatalog({ origin: data.origin, full: data.full, resources: data.resources });
      setActiveText(undefined);
      setOriginal(undefined);
      if (input.operation === "source" && current) {
        if (view === "active") setActiveText(data.active);
        else setOriginal(data.original);
      }
      if (input.operation === "preview") {
        if (!current || !data.preview || data.preview.sourceId !== current.id)
          throw new Error("The selected source changed. Refresh the list.");
        setPreview(data.preview);
      }
      if (
        input.operation === "enable" ||
        input.operation === "disable" ||
        input.operation === "clear"
      ) {
        void refresh();
        setMessage(
          (input.operation === "enable"
            ? "Override enabled. "
            : input.operation === "clear"
              ? "All overrides disabled. "
              : "Override disabled. ") + "Reload the test page to see the change.",
        );
        setFind("");
        setReplacement("");
        setFile(undefined);
      }
    } catch (err) {
      if (!request.signal.aborted)
        setError(errorMessage(err, "Could not update the override. Refresh before retrying."));
    } finally {
      if (active.current === request) {
        setBusy(false);
        active.current = null;
      }
    }
  }
  useEffect(() => {
    dialog.current?.showModal();
    void run({ operation: "list" });
    return () => {
      active.current?.abort();
      active.current = null;
    };
  }, [sessionId]);
  useLayoutEffect(() => {
    if (!preview) return;
    review.current?.focus({ preventScroll: true });
    review.current?.scrollIntoView({ block: "nearest", behavior: "instant" });
  }, [preview]);
  useEffect(() => {
    if (!preview) return;
    const timer = window.setTimeout(
      () => {
        setPreview(undefined);
        setError("Preview expired. Preview the changes again.");
      },
      Math.max(0, Date.parse(preview.expiresAt) - Date.now()),
    );
    return () => clearTimeout(timer);
  }, [preview]);
  async function prepare() {
    if (!source || busy) return;
    if (mode === "replace") {
      await run({ operation: "preview", sourceId: source.id, mode, find, content: replacement });
      return;
    }
    if (!file) return;
    if (file.size > 128 * 1024) {
      setError("Select a UTF-8 file up to 128 KiB.");
      return;
    }
    setBusy(true);
    try {
      const bytes = await file.arrayBuffer();
      let content: string;
      try {
        content = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes);
      } catch {
        setError("Select a UTF-8 text file.");
        return;
      }
      if (!dialog.current?.open) return;
      await run({ operation: "preview", sourceId: source.id, mode, content });
    } catch {
      clearPreview();
      setError("The file changed or cannot be read. Select it again.");
    } finally {
      setBusy(false);
    }
  }
  return (
    <dialog
      ref={dialog}
      className="overrides-dialog"
      aria-labelledby="overrides-title"
      onCancel={(event) => {
        if (event.target === event.currentTarget) close();
      }}
      onClose={close}
    >
      <div className="overrides-shell">
        <header className="dialog-heading">
          <div>
            <h2 id="overrides-title">Page overrides</h2>
            <p>
              <bdi>{origin}</bdi> · This session only
            </p>
          </div>
          <button
            type="button"
            aria-label="Close overrides"
            className="button quiet small"
            onClick={close}
          >
            <X size={18} />
          </button>
        </header>
        <div className="dialog-body">
          <div className="override-between">
            <strong>
              {catalog
                ? catalog.resources.length +
                  (catalog.resources.length === 1 ? " test resource" : " test resources")
                : "Test resources"}
              {!!enabled && " · " + enabled + " enabled"}
            </strong>
            <div className="button-row wrap">
              {enabled > 0 && (
                <button
                  type="button"
                  className="button secondary small"
                  disabled={busy}
                  onClick={() => void run({ operation: "clear" })}
                >
                  Disable all
                </button>
              )}
              <button
                type="button"
                disabled={busy}
                className="button secondary small"
                onClick={() => void run({ operation: "list" })}
              >
                <RotateCw size={14} />
                Refresh
              </button>
            </div>
          </div>
          {catalog?.full && (
            <p className="inline-error" role="alert">
              The session already holds 16 test resources. Narrow the server’s selection before
              restarting.
            </p>
          )}
          {catalog && !catalog.resources.length && (
            <div className="override-empty">
              <h3>No eligible resources yet</h3>
              <p>
                Load a page on this test site, then refresh this list. Serve small, public HTML or
                JavaScript files with both response headers.
              </p>
              <code>
                X-Aperture-Overrides: allow
                <br />
                Cache-Control: no-store
              </code>
              <p>
                Use UTF-8, an explicit content length up to 128 KiB and a URL without a query.
                Authenticated or compressed responses are excluded.
              </p>
            </div>
          )}
          {source && (
            <>
              <label className="field">
                Test resource
                <select
                  aria-label="Test resource"
                  value={selected}
                  disabled={busy}
                  onChange={(e) => choose(e.target.value)}
                >
                  {catalog?.resources.map((s) => (
                    <option key={s.id} value={s.id}>
                      {sourceLabel(s)}
                    </option>
                  ))}
                </select>
              </label>
              <div className="override-between">
                <span className="field-help">
                  {bytes(source.bytes)} ·{" "}
                  {source.enabled
                    ? "Enabled · " + source.applied + " applied"
                    : source.state === "changed"
                      ? "Source changed · Review again"
                      : "Original response"}
                </span>
                <div className="button-row wrap">
                  <button
                    type="button"
                    className="button secondary small"
                    disabled={busy}
                    onClick={() =>
                      original === undefined
                        ? void run({ operation: "source", sourceId: selected })
                        : setOriginal(undefined)
                    }
                  >
                    {original === undefined ? "View original" : "Hide original"}
                  </button>
                  {source.enabled && (
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy}
                      onClick={() =>
                        activeText === undefined
                          ? void run({ operation: "source", sourceId: selected }, "active")
                          : setActiveText(undefined)
                      }
                    >
                      {activeText === undefined ? "View active version" : "Hide active version"}
                    </button>
                  )}
                  {source.enabled && (
                    <button
                      type="button"
                      className="button secondary small"
                      disabled={busy}
                      onClick={() => void run({ operation: "disable", sourceId: selected })}
                    >
                      Disable override
                    </button>
                  )}
                </div>
              </div>
              {original !== undefined && !preview && (
                <pre aria-label="Original source" dir="ltr" tabIndex={0}>
                  {original}
                </pre>
              )}
              {activeText !== undefined && !preview && (
                <pre aria-label="Active version" dir="ltr" tabIndex={0}>
                  {activeText || "(Empty file)"}
                </pre>
              )}
              <div className="override-modes" role="group" aria-label="Replacement type">
                <button
                  type="button"
                  className="button small"
                  aria-pressed={mode === "replace"}
                  disabled={busy}
                  onClick={() => {
                    setMode("replace");
                    setFile(undefined);
                    clearPreview();
                  }}
                >
                  Find and replace
                </button>
                <button
                  type="button"
                  className="button small"
                  aria-pressed={mode === "map"}
                  disabled={busy}
                  onClick={() => {
                    setMode("map");
                    clearPreview();
                  }}
                >
                  Map local file
                </button>
              </div>
              {mode === "map" ? (
                <div className="field">
                  <span>Replacement file</span>
                  <input
                    type="file"
                    ref={picker}
                    hidden
                    key={source.id + "-" + source.enabled}
                    aria-label="Replacement file"
                    disabled={busy}
                    onChange={(e) => {
                      const selectedFile = e.target.files?.[0];
                      if (!selectedFile) return;
                      e.target.value = "";
                      clearPreview();
                      setFile(selectedFile);
                    }}
                  />
                  <div className="button-row wrap override-file">
                    <button
                      type="button"
                      disabled={busy}
                      className="button secondary small"
                      onClick={() => picker.current?.click()}
                    >
                      Choose file
                    </button>
                    <span role="status">
                      <bdi>{file?.name ?? "No file selected"}</bdi>
                    </span>
                  </div>
                  <span className="field-help">
                    The preview uses a copy of this file. Select it again after changing it on disk.
                  </span>
                </div>
              ) : (
                <div className="override-pair">
                  <label className="field">
                    Find text
                    <textarea
                      aria-label="Find text"
                      rows={3}
                      spellCheck={false}
                      value={find}
                      disabled={busy}
                      onChange={(e) => {
                        clearPreview();
                        setFind(e.target.value);
                      }}
                    />
                  </label>
                  <label className="field">
                    Replace with
                    <textarea
                      aria-label="Replace with"
                      rows={3}
                      spellCheck={false}
                      value={replacement}
                      disabled={busy}
                      onChange={(e) => {
                        clearPreview();
                        setReplacement(e.target.value);
                      }}
                    />
                  </label>
                </div>
              )}
              <p className="field-help">
                {source.enabled && <strong>This replaces the current override. </strong>}
                {mode === "replace" ? "Replaces every exact match in the original. " : ""}Only
                enable code you trust. A changed response needs a new preview.
              </p>
              {preview && diff && (
                <section
                  aria-label="Preview changes"
                  className="override-preview"
                  ref={review}
                  tabIndex={-1}
                >
                  <h3>
                    {preview.mode === "map"
                      ? "Full file replacement"
                      : preview.matches + (preview.matches === 1 ? " match" : " matches")}
                  </h3>
                  <p>
                    <bdi>{source.url}</bdi>
                  </p>
                  <div className="override-pair" key={preview.id}>
                    <CodeBlock title="Before">{diff.before}</CodeBlock>
                    <CodeBlock title="After">{diff.after}</CodeBlock>
                  </div>
                </section>
              )}
            </>
          )}
          {busy && <p role="status">Checking this session…</p>}
        </div>
        <footer className="overrides-footer">
          {error && (
            <p role="alert" className="inline-error">
              {error}
            </p>
          )}
          {message && <p role="status">{message}</p>}
          <div className="button-row wrap">
            <button type="button" className="button quiet" onClick={close}>
              Done
            </button>
            {source && (
              <>
                <button
                  type="button"
                  className="button secondary"
                  disabled={busy || (mode === "replace" ? !find : !file)}
                  onClick={() => void prepare()}
                >
                  Preview changes
                </button>
                <button
                  type="button"
                  className="button primary"
                  disabled={busy || !preview || preview.sourceId !== source.id}
                  onClick={() => {
                    if (preview) void run({ operation: "enable", previewId: preview.id });
                  }}
                >
                  {source.enabled ? "Replace override" : "Enable override"}
                </button>
              </>
            )}
          </div>
        </footer>
      </div>
    </dialog>
  );
}
