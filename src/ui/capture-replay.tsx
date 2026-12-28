import { useLayoutEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowRight, BookOpen, FileText, Search, WifiOff } from "lucide-react";
import type { CaptureLookup, CaptureReplay } from "../shared/capture.types";
import { query } from "./client";
import { bytes } from "./common";
import { ApiError } from "./request";
import "./capture-replay.css";

type Inventory = Pick<CaptureReplay, "entries" | "variant">;
type ReplayDocument = NonNullable<CaptureReplay["document"]>;
type Navigation = { history: CaptureLookup[]; position: number };
type ReplayResult = {
  navigation: Navigation;
  document?: ReplayDocument;
  error?: string;
};

function address(url: string) {
  const origin = URL.parse(url)?.origin ?? "";
  const pathStart = url.indexOf("/", url.indexOf("://") + 3);
  const path = pathStart === -1 ? "/" : url.slice(pathStart);
  let readablePath = path;
  try {
    readablePath = decodeURI(path);
  } catch {
    // Keep the escaped path if it contains bytes that cannot be displayed as UTF-8.
  }
  const name = readablePath.split("/").filter(Boolean).at(-1) ?? "/";
  return { origin, path, readablePath, name };
}

function entryKey(entry: Pick<CaptureLookup, "resource" | "url">) {
  return `${entry.resource} ${entry.url}`;
}

function replayError(error: unknown) {
  switch (error instanceof ApiError ? error.code : undefined) {
    case "SCOPE_REQUIRED":
      return "Administrator access is required to read response evidence.";
    case "AUTH_REQUIRED":
      return "Open the local application to read this response evidence.";
    case "artifact_not_found":
      return "This response evidence artifact is no longer available.";
    case "capture_unavailable":
    case "capture_archive_invalid":
    case "capture_archive_limit":
      return "The saved response archive could not be read or verified.";
    case "cache_miss":
      return "This exact response is unavailable in the archive.";
    case "cache_ambiguous":
      return "The archive contains conflicting captures for this response.";
    default:
      return "Could not read the archive. Try again.";
  }
}

function DocumentIndex({
  inventory,
  selection,
  onOpen,
}: {
  inventory: Inventory | undefined;
  selection: CaptureLookup | undefined;
  onOpen: (input: CaptureLookup) => void;
}) {
  const searchInput = useRef<HTMLInputElement>(null);
  const [search, setSearch] = useState("");
  const filter = search.trim().toLowerCase();
  const entries = (inventory?.entries ?? [])
    .map((entry) => ({ entry, ...address(entry.url) }))
    .filter(({ entry, readablePath }) =>
      `${entry.url}\n${readablePath}`.toLowerCase().includes(filter),
    );

  return (
    <aside className="capture-replay-index" aria-labelledby="capture-index-title">
      <div className="capture-replay-index-head">
        <div className="capture-replay-index-title">
          <h3 id="capture-index-title">Document index</h3>
          {inventory && (
            <span aria-live="polite">
              {entries.length} of {inventory.entries.length}
            </span>
          )}
        </div>
        <label className="search-field capture-replay-search">
          <Search size={15} aria-hidden="true" />
          <input
            ref={searchInput}
            type="search"
            aria-label="Search archived documents"
            placeholder="Search filenames or paths"
            value={search}
            disabled={!inventory?.entries.length}
            onChange={(event) => setSearch(event.currentTarget.value)}
          />
        </label>
      </div>
      {entries.length > 0 ? (
        <ul className="capture-replay-entries">
          {entries.map(({ entry, origin, path, name }) => {
            const selected = selection && entryKey(selection) === entryKey(entry);
            const details = (
              <>
                <FileText size={16} aria-hidden="true" />
                <span className="capture-replay-entry-details">
                  <strong>{name}</strong>
                  <span className="capture-replay-entry-path">{path}</span>
                  <span className="capture-replay-entry-origin">{origin}</span>
                  <small>
                    {entry.resource} ·{" "}
                    {entry.ambiguous ? "Conflicting captures" : bytes(entry.bytes)}
                  </small>
                </span>
              </>
            );
            return (
              <li key={entryKey(entry)}>
                {entry.ambiguous ? (
                  <div className="capture-replay-entry">{details}</div>
                ) : (
                  <button
                    type="button"
                    className="capture-replay-entry"
                    aria-current={selected ? "page" : undefined}
                    onClick={() =>
                      onOpen({
                        method: "GET",
                        url: entry.url,
                        resource: entry.resource,
                        variant: inventory?.variant,
                      })
                    }
                  >
                    {details}
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      ) : inventory ? (
        <div className="capture-replay-index-empty">
          <p>{filter ? "No matching documents." : "No documents in this archive."}</p>
          {filter && (
            <button
              type="button"
              className="text-button"
              onClick={() => {
                setSearch("");
                searchInput.current?.focus();
              }}
            >
              Clear search
            </button>
          )}
        </div>
      ) : null}
    </aside>
  );
}

function DocumentText({
  document,
  inventory,
  onOpen,
}: {
  document: ReplayDocument;
  inventory: Inventory | undefined;
  onOpen: (input: CaptureLookup) => void;
}) {
  const available = new Set(inventory?.entries.filter((entry) => !entry.ambiguous).map(entryKey));
  return (
    <div className="capture-replay-text">
      {document.truncated && (
        <p className="capture-replay-notice">Only the beginning of this response is shown.</p>
      )}
      {document.blocks.length === 0 && <p className="muted">This response has no readable text.</p>}
      {document.blocks.map(({ kind, text, target }, index) => {
        switch (kind) {
          case "heading":
            return <h4 key={index}>{text}</h4>;
          case "pre":
            return <pre key={index}>{text}</pre>;
          case "list": {
            if (document.blocks[index - 1]?.kind === "list") return null;
            const items = [text];
            for (let next = index + 1; document.blocks[next]?.kind === "list"; next++) {
              items.push(document.blocks[next].text);
            }
            return (
              <ul key={index}>
                {items.map((item, position) => (
                  <li key={position}>{item}</li>
                ))}
              </ul>
            );
          }
          case "link":
            if (
              target?.method === "GET" &&
              target.variant === inventory?.variant &&
              available.has(entryKey(target))
            ) {
              return (
                <p key={index}>
                  <button
                    type="button"
                    className="capture-replay-link"
                    onClick={() => onOpen(target)}
                  >
                    {text}
                  </button>
                </p>
              );
            }
            return <p key={index}>{text}</p>;
          case "paragraph":
            return <p key={index}>{text}</p>;
        }
      })}
    </div>
  );
}

// Canonicalize the origin and empty path while preserving the saved escaped
// path. Resolving the whole URL could collapse dot segments into a different key.
function savedDocumentURL(input: string) {
  const parts = /^(https?:\/\/[^/?#@\\\s]+)(\/[^?#\\\s]*)?$/iu.exec(input.trim());
  if (!parts) return;
  const host = URL.parse(parts[1]);
  if (!host || host.username || host.password) return;
  return host.origin + (parts[2] ?? "/");
}

function ArchivedAddress({
  selection,
  inventory,
  onOpen,
}: {
  selection?: CaptureLookup;
  inventory?: Inventory;
  onOpen: (input: CaptureLookup) => void;
}) {
  const [draft, setDraft] = useState(selection?.url ?? "");
  const [error, setError] = useState("");
  return (
    <form
      className="capture-replay-address"
      onSubmit={(event) => {
        event.preventDefault();
        const requested = savedDocumentURL(draft);
        const entry = inventory?.entries.find(
          ({ resource, url }) => resource === "document" && url === requested,
        );
        if (!entry || entry.ambiguous) {
          setError(
            entry
              ? "This URL has conflicting captures."
              : "No saved document for this exact URL. Nothing was fetched.",
          );
          return;
        }
        setError("");
        setDraft(entry.url);
        onOpen({
          method: "GET",
          resource: entry.resource,
          url: entry.url,
          variant: inventory?.variant,
        });
      }}
    >
      <input
        type="text"
        aria-label="Archived URL"
        placeholder="Enter a saved document URL"
        autoComplete="off"
        spellCheck={false}
        maxLength={2048}
        disabled={!inventory}
        value={draft}
        aria-invalid={!!error}
        onChange={(event) => {
          setError("");
          setDraft(event.currentTarget.value);
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape" && (draft !== (selection?.url ?? "") || error)) {
            event.preventDefault();
            event.stopPropagation();
            setDraft(selection?.url ?? "");
            setError("");
          }
        }}
      />
      <button
        className="button small secondary"
        type="submit"
        disabled={!inventory || !draft.trim()}
      >
        Open saved page
      </button>
      {error && (
        <span role="alert" className="form-error">
          {error}
        </span>
      )}
    </form>
  );
}

type ReplayProps = {
  artifactId: string;
  artifactName: string;
  onClose: () => void;
};

export function RunReplayDialog(props: ReplayProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const node = dialog.current;
    node?.showModal();
    return () => node?.close();
  }, []);
  return (
    <dialog
      className="capture-replay-dialog"
      aria-label="Offline reader"
      ref={dialog}
      onCancel={props.onClose}
    >
      <CaptureReplayPage {...props} returnLabel="Back to run" />
    </dialog>
  );
}

export function CaptureReplayPage({
  artifactId,
  artifactName,
  onClose,
  returnLabel = "Back to Artifacts",
}: ReplayProps & { returnLabel?: string }) {
  const title = useRef<HTMLHeadingElement>(null);
  const readingTitle = useRef<HTMLHeadingElement>(null);
  const readingPane = useRef<HTMLElement>(null);
  const focusReading = useRef(false);
  const [navigation, setNavigation] = useState<Navigation>({ history: [], position: -1 });
  const [inventory, setInventory] = useState<Inventory>();
  const [result, setResult] = useState<ReplayResult>();
  const selection = navigation.history[navigation.position];
  const reply = result?.navigation === navigation ? result : undefined;
  const selectedAddress = selection && address(selection.url);

  useLayoutEffect(() => {
    title.current?.focus();
  }, []);

  useLayoutEffect(() => {
    if (readingPane.current) readingPane.current.scrollTop = 0;
    if (focusReading.current) {
      readingTitle.current?.focus();
      focusReading.current = false;
    }
    const abort = new AbortController();
    void query(
      {
        type: "capture.replay",
        artifactId,
        omitState: true,
        ...(selection ? { input: selection } : {}),
      },
      abort.signal,
    )
      .then(({ data }) => {
        if (abort.signal.aborted) return;
        const replay = data.captureReplay;
        const record = replay?.document?.record;
        if (
          replay?.artifactId !== artifactId ||
          replay.cacheOnly !== true ||
          !Array.isArray(replay.entries) ||
          (selection &&
            (record?.url !== selection.url ||
              record.resource !== selection.resource ||
              record.method !== selection.method ||
              replay.variant !== selection.variant ||
              !Array.isArray(replay.document?.blocks)))
        ) {
          throw new Error("Unexpected offline response");
        }
        setInventory({ entries: replay.entries, variant: replay.variant });
        setResult({ navigation, document: selection ? replay.document : undefined });
      })
      .catch((error: unknown) => {
        if (abort.signal.aborted) return;
        if (!(
          error instanceof ApiError &&
          (error.code === "cache_miss" || error.code === "cache_ambiguous")
        )) {
          setInventory(undefined);
        }
        setResult({ navigation, error: replayError(error) });
      });
    return () => abort.abort();
  }, [artifactId, navigation, selection]);

  function retry() {
    focusReading.current = true;
    setNavigation((current) => ({ ...current }));
  }

  function open(input: CaptureLookup) {
    if (selection && entryKey(selection) === entryKey(input)) {
      if (reply?.error) retry();
      else readingTitle.current?.focus();
      return;
    }
    focusReading.current = true;
    setNavigation((current) => {
      const history = [...current.history.slice(0, current.position + 1), input].slice(-100);
      return { history, position: history.length - 1 };
    });
  }

  function move(offset: number) {
    const position = navigation.position + offset;
    if (position < 0 || position >= navigation.history.length) return;
    focusReading.current = position === 0 || position === navigation.history.length - 1;
    setNavigation({ ...navigation, position });
  }

  return (
    <section className="library-page capture-replay" aria-labelledby="capture-replay-title">
      <header className="capture-replay-header">
        <button type="button" className="button small quiet" onClick={onClose}>
          <ArrowLeft size={15} aria-hidden="true" />
          {returnLabel}
        </button>
        <div className="capture-replay-heading">
          <h2 id="capture-replay-title" ref={title} tabIndex={-1}>
            Offline reader
          </h2>
          <p>{artifactName}</p>
        </div>
      </header>
      <div className="capture-replay-frame">
        <div className="capture-replay-toolbar">
          <nav className="capture-replay-history" aria-label="Offline history">
            <button
              type="button"
              className="button small secondary"
              disabled={navigation.position <= 0}
              onClick={() => move(-1)}
            >
              <ArrowLeft size={15} aria-hidden="true" />
              Back
            </button>
            <button
              type="button"
              className="button small secondary"
              disabled={navigation.position + 1 >= navigation.history.length}
              onClick={() => move(1)}
            >
              Forward
              <ArrowRight size={15} aria-hidden="true" />
            </button>
          </nav>
          <span className="capture-replay-offline">
            <WifiOff size={15} aria-hidden="true" />
            Offline
          </span>
          <ArchivedAddress
            key={navigation.position + ":" + (selection ? entryKey(selection) : "")}
            inventory={inventory}
            selection={selection}
            onOpen={open}
          />
        </div>
        <div className="capture-replay-layout">
          <DocumentIndex inventory={inventory} selection={selection} onOpen={open} />
          <article
            className="capture-replay-reader"
            ref={readingPane}
            aria-labelledby="capture-reading-title"
            tabIndex={0}
          >
            <div className="capture-replay-sheet">
              <div className="capture-replay-document-head">
                <BookOpen size={19} aria-hidden="true" />
                <h3 id="capture-reading-title" ref={readingTitle} tabIndex={-1}>
                  {selectedAddress?.name ?? "Archived responses"}
                </h3>
              </div>
              {reply?.error ? (
                <div className="capture-replay-message">
                  <p role="alert">{reply.error}</p>
                  <button type="button" className="button small secondary" onClick={retry}>
                    Retry
                  </button>
                </div>
              ) : !reply ? (
                <p className="capture-replay-message" role="status">
                  {selection ? "Loading archived response…" : "Loading archive…"}
                </p>
              ) : reply.document ? (
                <>
                  <p className="capture-replay-metadata">
                    {reply.document.record.mimeType} · {reply.document.record.resource}
                  </p>
                  <DocumentText document={reply.document} inventory={inventory} onOpen={open} />
                </>
              ) : (
                <p className="capture-replay-message">
                  {inventory?.entries.some((entry) => !entry.ambiguous)
                    ? "Select a document from the index to read its saved response."
                    : "This archive has no complete, unambiguous responses to read."}
                </p>
              )}
            </div>
          </article>
        </div>
      </div>
    </section>
  );
}
