import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ArrowDown, Copy, Files, RefreshCw, Search, X } from "lucide-react";
import type { PageFile, PageFiles, ResourceRule, TransferTotals } from "../shared/loading.types";
import { bytes, errorMessage } from "./common";
import { query, useClient } from "./client";
import "./page-files.css";

type Props = { sessionId: string; pageId: string; revision?: number; disposable: boolean };

export function PageFilesButton(props: Props) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const { connectionError } = useClient();
  return (
    <>
      <button
        ref={button}
        className="button secondary files-open"
        data-menu-scope="Current page"
        data-menu-action="Page files"
        disabled={!!connectionError}
        aria-haspopup="dialog"
        onClick={() => setOpen(true)}
        type="button"
      >
        <Files size={15} />
        Page files
      </button>
      {open &&
        !connectionError &&
        createPortal(
          <FilesDialog
            {...props}
            close={() => {
              setOpen(false);
              button.current?.focus({ preventScroll: true });
            }}
          />,
          document.body,
        )}
    </>
  );
}
const labels: Record<PageFile["outcome"], string> = {
  loaded: "Loaded",
  direct: "Direct",
  blocked: "Blocked",
  placeholder: "Placeholder",
  cached: "Cached",
  pending: "Pending",
  unconfirmed: "Unconfirmed",
  failed: "Failed",
  redirect: "Redirect",
  "http-error": "HTTP error",
  "service-worker": "Service worker",
};
type SortKey = "transferBytes" | "bodyBytes";
function Size({ amount }: { amount: number | null }) {
  return (
    <span
      className="file-size"
      title={amount == null ? "Size unavailable" : amount.toLocaleString() + " bytes"}
    >
      {amount == null ? "—" : bytes(amount)}
    </span>
  );
}
function encodingLabel(encoding?: string) {
  if (!encoding) return "Unavailable";
  if (encoding === "identity") return "identity (uncompressed)";
  if (encoding === "unknown") return "Unknown coding";
  return encoding;
}
function TransferGroups({
  label,
  groups,
}: {
  label: string;
  groups?: Record<string, TransferTotals>;
}) {
  if (!groups) return <p>{label} breakdown unavailable.</p>;
  return (
    <table>
      <caption>Whole page · {label}</caption>
      <thead>
        <tr>
          <th scope="col">{label}</th>
          <th scope="col">Requests</th>
          <th scope="col">Transfer</th>
          <th scope="col">Body</th>
          <th scope="col">Coverage</th>
        </tr>
      </thead>
      <tbody>
        {Object.entries(groups)
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([key, totals]) => (
            <tr key={key}>
              <th scope="row">
                {label === "Encoding"
                  ? key === "unknown"
                    ? "Unknown / unavailable"
                    : encodingLabel(key)
                  : key}
              </th>
              <td>
                {totals.encoded.knownCount +
                  totals.encoded.pendingCount +
                  totals.encoded.unknownFinishedCount}
              </td>
              <td>
                <Size amount={totals.encoded.knownBytes} />
                {!totals.encoded.complete && " +"}
              </td>
              <td>
                <Size
                  amount={
                    totals.decoded.measuredCount > 0 || totals.decoded.unknownCount === 0
                      ? totals.decoded.measuredBytes
                      : null
                  }
                />
              </td>
              <td>
                {totals.encoded.complete ? "Complete transfer" : "Partial transfer"}
                {!!totals.encoded.pendingCount && " · " + totals.encoded.pendingCount + " pending"}
                {!!totals.encoded.unknownFinishedCount &&
                  " · " + totals.encoded.unknownFinishedCount + " unknown"}
                {" · "}
                {totals.decoded.measuredCount} of{" "}
                {totals.decoded.measuredCount + totals.decoded.unknownCount} body sizes
              </td>
            </tr>
          ))}
      </tbody>
    </table>
  );
}
function TrafficSummary({ report }: { report: PageFiles }) {
  const transfer = report.totalEncodedBytes;
  const complete = transfer?.complete ?? report.totals.encoded.complete;
  const dropped = (report.droppedEvents ?? 0) > 0 || report.droppedBefore > 0;
  return (
    <details className="files-traffic">
      <summary>
        Whole page traffic · {report.total} {report.total === 1 ? "request" : "requests"} ·{" "}
        {bytes(transfer?.known ?? report.totals.encoded.knownBytes)} transferred
        {!complete && " (lower bound)"} ·{" "}
        {complete && !dropped ? "Transfer complete" : "Incomplete evidence"}
        {report.truncated && " · Request list truncated"}
      </summary>
      <div
        className="files-traffic-body"
        role="region"
        aria-label="Whole page traffic breakdown"
        tabIndex={0}
      >
        <p>
          Transfer includes response headers. Body shows decoded bytes. A plus sign marks a lower
          bound.
        </p>
        <p>
          {transfer?.pending ?? report.totals.encoded.pendingCount} pending ·{" "}
          {transfer?.unknown ?? report.totals.encoded.unknownFinishedCount} unknown transfers ·{" "}
          {report.totals.decoded.unknownCount} unknown body sizes ·{" "}
          {report.droppedEvents == null
            ? "Drop count unavailable"
            : report.droppedEvents +
              (report.droppedEvents === 1 ? " dropped event" : " dropped events")}
          {report.droppedBefore > 0 && " · Earlier events unavailable"}
          {report.truncated &&
            " Totals include all recorded requests, including rows outside the list."}
        </p>
        <TransferGroups label="Encoding" groups={report.byContentEncoding} />
        <TransferGroups label="Resource" groups={report.byResource} />
        {report.byContentKind && <TransferGroups label="Content" groups={report.byContentKind} />}
        {report.byHttpStatus && <TransferGroups label="HTTP status" groups={report.byHttpStatus} />}
      </div>
    </details>
  );
}
function FilesDialog({
  sessionId,
  pageId,
  revision,
  disposable,
  close,
}: Props & { close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [snapshot, setSnapshot] = useState({ pageId, revision });
  const [stale, markStale] = useState(false);
  const changed = stale || pageId !== snapshot.pageId || revision !== snapshot.revision;
  const [report, setReport] = useState<PageFiles>();
  const [kind, setKind] = useState("");
  const [filter, search] = useState("");
  const [order, sort] = useState<SortKey>("transferBytes");
  const [error, setError] = useState("");
  const [copied, setCopied] = useState<{ rule: ResourceRule; ok: boolean }>();
  const lastCopy = useRef(0);
  const pendingCopy = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    return () => {
      pendingCopy.current?.abort();
      lastCopy.current++;
    };
  }, [sessionId, pageId, revision, snapshot]);
  useEffect(() => {
    dialog.current?.showModal();
    const abort = new AbortController();
    setError("");
    setReport(undefined);
    markStale(false);
    setCopied(undefined);
    lastCopy.current++;
    void query(
      { type: "session.files", sessionId, pageId: snapshot.pageId, limit: 500, omitState: true },
      abort.signal,
    )
      .then((res) => {
        if (abort.signal.aborted) return;
        const listing = res.data.files;
        if (!listing || listing.pageId !== snapshot.pageId)
          throw new Error("The page changed. Refresh the list.");
        setKind((prev) => (listing.items.some((file) => file.resource === prev) ? prev : ""));
        setReport(listing);
      })
      .catch((err) => {
        if (!abort.signal.aborted)
          setError(errorMessage(err, "Could not read page files. Try refreshing."));
      });
    return () => abort.abort();
  }, [sessionId, snapshot]);
  async function copy(rule: ResourceRule) {
    if (!report || changed) return;
    // A website can navigate itself without a workspace event. Recheck the
    // live document and the proposed rule at the point of use.
    pendingCopy.current?.abort();
    const abort = new AbortController();
    pendingCopy.current = abort;
    const attempt = ++lastCopy.current;
    try {
      const fresh = (
        await query(
          {
            type: "session.files",
            sessionId,
            find: rule.pattern,
            limit: 500,
            omitState: true,
          },
          abort.signal,
        )
      ).data.files;
      if (abort.signal.aborted) return;
      if (
        !fresh ||
        fresh.revision !== report.revision ||
        fresh.pageId !== report.pageId ||
        fresh.url !== report.url ||
        !fresh.items.some(
          ({ blockRule: candidate }) =>
            candidate?.pattern === rule.pattern &&
            candidate.site === rule.site &&
            candidate.resource === rule.resource,
        )
      ) {
        markStale(true);
        return;
      }
    } catch {
      if (!abort.signal.aborted) markStale(true);
      return;
    }
    let ok = false;
    try {
      await navigator.clipboard.writeText(JSON.stringify(rule));
      ok = true;
    } catch {
      /* Show the exact rule for manual copying. */
    }
    if (attempt === lastCopy.current) setCopied({ rule, ok });
  }
  const kinds = Array.from(new Set(report?.items.map((f) => f.resource))).sort();
  const match = filter.trim().toLowerCase();
  const shown = (report?.items ?? []).filter(
    (f) =>
      (!kind || f.resource === kind) &&
      (!match ||
        f.url.toLowerCase().includes(match) ||
        f.outcome.includes(match) ||
        labels[f.outcome].toLowerCase().includes(match) ||
        (f.outcome !== "placeholder" && f.status?.toString().includes(match))),
  );
  if (order === "bodyBytes") shown.sort((a, b) => (b.bodyBytes ?? -1) - (a.bodyBytes ?? -1));
  const total = shown.reduce((n, f) => n + (f.transferBytes ?? 0), 0);
  const unknown = shown.filter((f) => f.transferBytes === null).length;
  function heading(label: string, key: SortKey) {
    return (
      <th aria-sort={order === key ? "descending" : "none"}>
        <button
          type="button"
          onClick={() => sort(key)}
          title={"Largest " + label.toLowerCase() + " first"}
        >
          {label}
          {order === key && <ArrowDown size={12} />}
        </button>
      </th>
    );
  }
  return (
    <dialog
      ref={dialog}
      className="files-dialog"
      aria-labelledby="files-title"
      onCancel={close}
      onClose={close}
    >
      <div className="files-panel">
        <header className="dialog-heading">
          <div>
            <h2 id="files-title">Page files</h2>
            <p>
              <bdi>{report?.url || "Current page load"}</bdi>
            </p>
          </div>
          <div className="button-row">
            <button
              className="button secondary small"
              disabled={!changed && !report && !error}
              type="button"
              onClick={() => {
                setSnapshot({ pageId, revision });
              }}
            >
              <RefreshCw size={14} /> Refresh
            </button>
            <button
              className="icon-button"
              type="button"
              aria-label="Close page files"
              onClick={close}
            >
              <X size={17} />
            </button>
          </div>
        </header>
        {changed && (
          <p role="alert" className="files-warning">
            The page changed. Refresh to see the current files.
          </p>
        )}
        {error ? (
          <p className="files-empty inline-error" role="alert">
            {error}
          </p>
        ) : !report ? (
          <p className="files-empty" role="status">
            Reading file sizes…
          </p>
        ) : (
          <>
            <TrafficSummary report={report} />
            <div className="files-tools">
              <label className="files-filter">
                <Search size={15} />
                <input
                  type="search"
                  aria-label="Filter page files"
                  placeholder="Find a URL or status"
                  value={filter}
                  onChange={(e) => search(e.target.value)}
                  spellCheck={false}
                  autoComplete="off"
                />
              </label>
              <select aria-label="File type" value={kind} onChange={(e) => setKind(e.target.value)}>
                <option value="">All file types</option>
                {kinds.map((k) => (
                  <option key={k} value={k}>
                    {k}
                  </option>
                ))}
              </select>
              <span className="files-summary" role="status">
                {filter || kind ? "Filtered · " : ""}
                {shown.length === report.total
                  ? report.total
                  : shown.length + " of " + report.total}{" "}
                {report.total === 1 ? "request" : "requests"} · {bytes(total)} transferred
                {unknown > 0 ? " · " + unknown + " unknown" : ""}
              </span>
            </div>
            {(report.droppedBefore > 0 || report.redaction === "degraded") && (
              <p className="files-warning" role="alert">
                {report.droppedBefore > 0
                  ? "Some session events are no longer available. This list may be incomplete. "
                  : ""}
                {report.redaction === "degraded"
                  ? "Redaction is limited. Copying rules is disabled."
                  : ""}
              </p>
            )}
            <div className="files-scroll" role="region" aria-label="File sizes" tabIndex={0}>
              <table>
                <thead>
                  <tr>
                    <th>File</th>
                    <th>Type / encoding</th>
                    <th>Result</th>
                    {heading("Transfer", "transferBytes")}
                    {heading("Body", "bodyBytes")}
                    <th>Site rule</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((file) => {
                    const u = URL.parse(file.url);
                    const name = u?.pathname.split("/").at(-1) || u?.hostname || file.url;
                    return (
                      <tr key={file.id} data-menu-scope={name}>
                        <td title={file.url}>
                          <strong>
                            <bdi>{name}</bdi>
                          </strong>
                          <span>
                            <bdi>{file.url}</bdi>
                          </span>
                        </td>
                        <td>
                          {file.resource}
                          <small className="file-encoding" title="Response content encoding">
                            {encodingLabel(file.contentEncoding)}
                          </small>
                        </td>
                        <td>
                          <span className={"file-result " + file.outcome}>
                            {labels[file.outcome]}
                          </span>
                          {!!file.status && file.outcome !== "placeholder" && (
                            <small>{file.status}</small>
                          )}
                          {file.outcome === "blocked" && (
                            <small>
                              {file.rule
                                ? "Rule " + file.rule
                                : file.resource === "media"
                                  ? "Media setting"
                                  : "Image setting"}
                            </small>
                          )}
                        </td>
                        <td>
                          <Size amount={file.transferBytes} />
                        </td>
                        <td>
                          <Size amount={file.bodyBytes} />
                        </td>
                        <td>
                          {file.blockRule && file.outcome !== "blocked" ? (
                            <button
                              type="button"
                              className="button quiet small"
                              data-menu-action="Copy block rule"
                              data-menu-copy=""
                              disabled={changed}
                              aria-label={"Copy block rule for " + name}
                              title={
                                "Block this path on " +
                                file.blockRule.site +
                                " including all query variants"
                              }
                              onClick={() => void copy(file.blockRule!)}
                            >
                              <Copy size={13} />
                              Copy rule
                            </button>
                          ) : (
                            <span className="muted">—</span>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
              {!shown.length && (
                <p className="files-empty">
                  {report.total
                    ? "No files match these filters."
                    : "No HTTP requests recorded for this page. Load a site and refresh."}
                </p>
              )}
            </div>
            <footer>
              {copied && !changed ? (
                <div role="status">
                  <strong>{copied.ok ? "Block rule copied." : "Select and copy this rule."}</strong>{" "}
                  {disposable && (
                    <>
                      Choose <b>Save as profile</b> first to keep this Quick session.{" "}
                    </>
                  )}
                  Stop the saved profile, then choose{" "}
                  <b>⋯ → Edit profile → Page loading → Paste file rule</b>. All query variants for
                  this path on <bdi>{copied.rule.site}</bdi> match.
                  {!copied.ok && (
                    <textarea
                      aria-label="Block rule to copy"
                      readOnly
                      value={JSON.stringify(copied.rule)}
                      onFocus={(e) => e.currentTarget.select()}
                    />
                  )}
                </div>
              ) : (
                <div>
                  This page load only. Session resources cover all pages and tabs. Transfer includes
                  headers. Body shows decoded bytes. A dash means unknown. URLs omit queries.
                </div>
              )}
              <button type="button" className="button secondary" onClick={close}>
                Done
              </button>
            </footer>
          </>
        )}
      </div>
    </dialog>
  );
}
