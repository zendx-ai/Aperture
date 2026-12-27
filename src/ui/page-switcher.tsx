import { Check, type Monitor, Search, X } from "lucide-react";
import { type KeyboardEvent, useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { View } from "./client";
import "./page-switcher.css";

type PageSwitcherProps = {
  pages: readonly { id: View; label: string; icon: typeof Monitor }[];
  view: View;
  onSelect: (id: View) => void;
};

const searchHints: Record<View, string> = {
  browser: "profile profiles tabs session quick import cookies",
  windows:
    "voice microphone speak dictate assistant multiple windows grid side by side batch collect",
  tasks: "task run recipe repeat pagination comparison",
  proxies: "proxy ip address static connection route endpoint pool",
  attention: "review approval handoff attention login",
  templates: "template preset reusable profile",
  checkpoints: "backup restore snapshot checkpoint",
  trash: "trash recover deleted",
  collections: "records collected export csv data capture",
  artifacts: "download files screenshot recording",
  operations: "activity logs history actions error",
  settings: "preferences defaults language permissions storage engines retention",
  connections: "agents api cli mcp token access client setup connect credentials",
};
const openDialog = 'dialog[open], [role="dialog"][aria-modal="true"]:not([hidden])';
const editingControl =
  'input, textarea, select, [role="textbox"], [role="searchbox"], [role="combobox"]';

export function PageSwitcher({ pages, view, onSelect }: PageSwitcherProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const id = useId();
  const [query, setQuery] = useState("");
  const [highlighted, setHighlighted] = useState<View | null>(null);
  const apple = /Mac|iPhone|iPad|iPod/.test(navigator.platform);
  const terms = query.toLowerCase().trim().split(/\s+/);
  const results = pages.filter(({ label, id }) =>
    terms.every(
      (term) =>
        label.toLowerCase().includes(term) ||
        id.includes(term) ||
        (term.length >= 2 && searchHints[id].split(" ").some((word) => word.startsWith(term))),
    ),
  );
  const preferred = highlighted ?? (query.trim() ? null : view);
  const active = results.find((page) => page.id === preferred) ?? results[0];
  const activeId = active && `${id}-${active.id}`;

  const show = useCallback(() => {
    if (!dialog.current || document.querySelector(openDialog)) return;
    setQuery("");
    setHighlighted(null);
    dialog.current.showModal();
    search.current?.focus();
    document.getElementById(`${id}-${view}`)?.scrollIntoView({ block: "nearest" });
  }, [id, view]);

  useEffect(() => {
    function onShortcut(event: globalThis.KeyboardEvent) {
      if (
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        !(event.metaKey || event.ctrlKey) ||
        event.altKey ||
        event.shiftKey ||
        event.key.toLowerCase() !== "k" ||
        document.querySelector(openDialog)
      )
        return;

      if (
        event
          .composedPath()
          .some(
            (node) =>
              node instanceof HTMLElement &&
              (node.isContentEditable || node.matches(editingControl)),
          )
      )
        return;

      event.preventDefault();
      show();
    }

    window.addEventListener("keydown", onShortcut);
    return () => window.removeEventListener("keydown", onShortcut);
  }, [show]);

  useEffect(() => {
    dialog.current?.close();
  }, [view]);

  useEffect(() => {
    if (activeId && dialog.current?.open) {
      document.getElementById(activeId)?.scrollIntoView({ block: "nearest" });
    }
  }, [activeId, query]);

  function select(page: View) {
    dialog.current?.close();
    onSelect(page);
  }

  function onSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || !active) return;

    if (event.key === "Enter") {
      event.preventDefault();
      select(active.id);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const direction = event.key === "ArrowDown" ? 1 : -1;
      const index = results.indexOf(active);
      setHighlighted(results[(index + direction + results.length) % results.length].id);
    }
  }

  return (
    <>
      <button
        type="button"
        className="page-switcher-trigger"
        aria-haspopup="dialog"
        aria-controls={id}
        aria-keyshortcuts="Meta+K Control+K"
        onClick={show}
      >
        <Search size={15} aria-hidden="true" />
        <span>Find a page</span>
        <kbd aria-hidden="true">{apple ? "⌘ K" : "Ctrl K"}</kbd>
      </button>
      {createPortal(
        <dialog ref={dialog} id={id} className="page-switcher" aria-label="Find a page">
          <div className="page-switcher-search">
            <Search size={18} aria-hidden="true" />
            <input
              ref={search}
              role="combobox"
              aria-label="Search pages"
              aria-autocomplete="list"
              aria-expanded="true"
              aria-controls={`${id}-results`}
              aria-activedescendant={activeId}
              autoComplete="off"
              placeholder="Search pages or actions, like voice or export…"
              value={query}
              onChange={(event) => {
                setQuery(event.target.value);
                setHighlighted(null);
              }}
              onKeyDown={onSearchKeyDown}
            />
            <button
              type="button"
              aria-label="Close page switcher"
              onClick={() => dialog.current?.close()}
            >
              <X size={16} aria-hidden="true" />
            </button>
          </div>
          <ul
            id={`${id}-results`}
            className="page-switcher-results"
            role="listbox"
            aria-label="Pages"
          >
            {results.map(({ id: page, label, icon: Icon }) => (
              <li
                key={page}
                id={`${id}-${page}`}
                role="option"
                aria-selected={page === active?.id}
                aria-current={page === view ? "page" : undefined}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => select(page)}
              >
                <Icon size={16} aria-hidden="true" />
                <span>{label}</span>
                {page === view && (
                  <span className="page-switcher-current">
                    <Check size={14} aria-hidden="true" /> Current
                  </span>
                )}
              </li>
            ))}
          </ul>
          {!results.length && (
            <p className="page-switcher-empty" role="status">
              No pages match your search.
            </p>
          )}
          <div className="page-switcher-keys">
            <span>
              <kbd>↑ ↓</kbd> Move
            </span>
            <span>
              <kbd>Enter</kbd> Open
            </span>
            <span>
              <kbd>Esc</kbd> Close
            </span>
          </div>
        </dialog>,
        document.body,
      )}
    </>
  );
}
