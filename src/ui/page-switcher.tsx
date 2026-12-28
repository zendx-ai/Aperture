import { Check, Globe2, type Monitor, Search, X } from "lucide-react";
import { type KeyboardEvent, useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useClient, type View } from "./client";
import { useAccountSearch } from "./account-search";
import type { Profile } from "../shared/types";
import "./page-switcher.css";

type PageSwitcherProps = {
  pages: readonly { id: View; label: string; icon: typeof Monitor }[];
  view: View;
  onSelect: (id: View) => void;
  profiles: readonly Profile[];
  onProfile: (id: string) => void;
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

type Destination =
  | PageSwitcherProps["pages"][number]
  | { id: string; label: string; icon: typeof Globe2; profile: Profile };

function destinations(
  pages: PageSwitcherProps["pages"],
  profiles: readonly Profile[],
  query: string,
  limit: number,
  accountPlatforms: ReadonlyMap<string, string>,
) {
  const text = query.trim().toLowerCase();
  if (!text) return { results: pages as readonly Destination[], remaining: 0 };
  const terms = text.split(/\s+/);
  const direct: Destination[] = [];
  const related: Destination[] = [];
  for (const page of pages) {
    const label = page.label.toLowerCase();
    if (terms.every((term) => label.includes(term))) direct.push(page);
    else if (
      terms.every(
        (term) =>
          label.includes(term) ||
          page.id.includes(term) ||
          (term.length >= 2 &&
            searchHints[page.id].split(" ").some((word) => word.startsWith(term))),
      )
    )
      related.push(page);
  }
  const matches: Destination[] = [];
  const byAccount: Destination[] = [];
  for (const profile of profiles) {
    if (profile.trashedAt || profile.disposable) continue;
    const name = profile.name.toLowerCase();
    const byName = terms.every((term) => name.includes(term));
    if (!byName && !accountPlatforms.has(profile.id)) continue;
    const choice = { id: "profile-" + profile.id, label: profile.name, profile, icon: Globe2 };
    if (name === text) direct.push(choice);
    else if (byName) matches.push(choice);
    else byAccount.push(choice);
  }
  // A late account reply should not move a name match down the list.
  byAccount.sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
  const candidates = [...matches, ...byAccount];
  return {
    results: [...direct, ...candidates.slice(0, limit), ...related],
    remaining: Math.max(0, candidates.length - limit),
  };
}
const pageSize = 12;

export function PageSwitcher({ pages, view, onSelect, profiles, onProfile }: PageSwitcherProps) {
  const { profileLabels } = useClient();
  const dialog = useRef<HTMLDialogElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const pendingChoice = useRef<Destination | null>(null);
  const id = useId();
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(pageSize);
  const [highlighted, setHighlighted] = useState<string | null>(null);
  const apple = /Mac|iPhone|iPad|iPod/.test(navigator.platform);
  const accounts = useAccountSearch(query);
  const { results, remaining } = destinations(pages, profiles, query, limit, accounts.platforms);
  const preferred = highlighted ?? (query.trim() ? null : view);
  const active = results.find((page) => page.id === preferred) ?? results[0];
  const activeId = active && `${id}-${active.id}`;

  const show = useCallback(() => {
    if (!dialog.current || pendingChoice.current || document.querySelector(openDialog)) return;
    setQuery("");
    setLimit(pageSize);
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

  function select(choice: Destination) {
    if (!dialog.current?.open) return;
    pendingChoice.current = choice;
    dialog.current.close();
  }

  function finishClose() {
    if (dialog.current?.open) return;
    setQuery("");
    setHighlighted(null);
    // WebKit can keep the old dialog modal until it delivers the close event.
    // Only then can the destination heading or selected row accept focus.
    const choice = pendingChoice.current;
    pendingChoice.current = null;
    if (!choice) return;
    if ("profile" in choice) onProfile(choice.profile.id);
    else onSelect(choice.id);
  }

  function onSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || !active) return;

    if (event.key === "Enter") {
      event.preventDefault();
      select(active);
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
        title="Find a page or saved profile"
        onClick={show}
      >
        <Search size={15} aria-hidden="true" />
        <span>Pages &amp; profiles</span>
        <kbd aria-hidden="true">{apple ? "⌘ K" : "Ctrl K"}</kbd>
      </button>
      {createPortal(
        <dialog
          ref={dialog}
          id={id}
          className="page-switcher"
          aria-label="Pages and profiles"
          onClose={finishClose}
        >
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
              placeholder="Search pages, profiles or accounts…"
              spellCheck={false}
              value={query}
              onChange={(event) => {
                setQuery(event.target.value);
                setLimit(pageSize);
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
            aria-label="Pages and profiles"
          >
            {results.map((choice) => {
              const { id: page, label, icon: Icon } = choice;
              const platform = "profile" in choice && accounts.platforms.get(choice.profile.id);
              return (
                <li
                  key={page}
                  id={`${id}-${page}`}
                  role="option"
                  aria-selected={page === active?.id}
                  aria-current={page === view ? "page" : undefined}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => select(choice)}
                >
                  <Icon size={16} aria-hidden="true" />
                  <span className="page-switcher-label">
                    {"profile" in choice
                      ? (profileLabels.get(choice.profile.id)?.title ?? label)
                      : label}
                    {platform && <small className="account-match">{platform} account</small>}
                  </span>
                  {"profile" in choice && <span className="page-switcher-current">Profile</span>}
                  {page === view && (
                    <span className="page-switcher-current">
                      <Check size={14} aria-hidden="true" /> Current
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
          {remaining > 0 && (
            <button
              className="text-button page-switcher-more"
              type="button"
              onClick={() => {
                setLimit((n) => n + pageSize);
                search.current?.focus();
              }}
            >
              Show more profiles ({remaining} remaining)
            </button>
          )}
          {accounts.notice && (
            <p className="page-switcher-empty" role="status">
              {accounts.notice}{" "}
              {accounts.retry && (
                <button className="text-button" type="button" onClick={accounts.retry}>
                  Retry
                </button>
              )}
            </p>
          )}
          {!results.length && !accounts.notice && (
            <p className="page-switcher-empty" role="status">
              {accounts.loading
                ? "Searching accounts…"
                : "No pages match. Try another page, profile or account."}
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
