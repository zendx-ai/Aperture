import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import type { WorkspaceState } from "../shared/types";
import type { Tile } from "./window-model";
import { sameWindow } from "./window-command";
import {
  collectionPresets,
  collectionSelectors,
  type CollectionPreset,
} from "./collection-presets";
import { managementExamples } from "./voice-templates";
import { englishShortcuts, shortcutExamples } from "./voice-shortcuts";
import { occupied } from "./common";
import { windowCollectionLimit } from "./window-actions";

type Close = { close: () => void };
type Choose = { choose: (line: string) => void };
function ToolHeading({ title, close }: Close & { title: string }) {
  return (
    <div className="window-between">
      <h3>{title}</h3>
      <button type="button" className="button quiet small" onClick={close}>
        Done
      </button>
    </div>
  );
}

export function PlanSetup({
  close,
  choose,
  canTry,
  reason,
}: Close & Choose & { canTry: boolean; reason?: string }) {
  const [copy, setCopy] = useState<"idle" | "copied" | "failed">("idle");
  const commands = "npm run setup:assistant && npm run start:assistant";
  async function copySetup() {
    try {
      await navigator.clipboard.writeText(commands);
      setCopy("copied");
    } catch {
      setCopy("failed");
    }
  }
  return (
    <section className="window-tray" aria-label="Set up the assistant">
      <ToolHeading title="Set up the assistant" close={close} />
      <p>
        Describe a goal in your own words and the assistant will suggest steps for you to review.
        You can already type direct commands or link steps with “then”.
      </p>
      {canTry && (
        <div>
          <button
            type="button"
            className="button secondary small"
            onClick={() => choose("All windows, scroll down then collect articles")}
          >
            Try a plan without a model
          </button>
        </div>
      )}
      {reason && reason.startsWith("Check ") && (
        <p role="alert" className="inline-error">
          {reason}
        </p>
      )}
      <p>
        <strong>Local setup on macOS or Linux</strong>
        <br />
        From an Aperture source checkout, stop the existing service and run these commands in a
        terminal. Setup downloads about 3.2 GB of models plus local speech tools.
      </p>
      <div className="window-setup">
        <code>{commands}</code>
        <button type="button" className="button secondary small" onClick={() => void copySetup()}>
          {copy === "copied" ? <Check size={14} /> : <Copy size={14} />}
          {copy === "copied" ? "Copied" : "Copy commands"}
        </button>
      </div>
      {copy === "failed" && (
        <p role="alert">Select the command above and copy it from your browser.</p>
      )}
    </section>
  );
}

function labelFor(item: { name: string; id: string } | undefined) {
  if (!item) return undefined;
  return /[@\\/:;\r\n]|\bthen\b|[\u202a-\u202e\u2066-\u2069]/iu.test(item.name)
    ? item.id
    : item.name;
}

export function profileExample(state: WorkspaceState) {
  const sessions = new Set(state.sessions.filter(occupied).map((s) => s.profileId));
  return state.profiles.find(
    (p) => !p.trashedAt && !p.disposable && !p.purging && !sessions.has(p.id),
  );
}

export function Examples({
  state,
  tiles,
  language,
  choose,
  close,
}: Close & Choose & { state: WorkspaceState; tiles: Tile[]; language: string }) {
  const profile = labelFor(profileExample(state));
  const task = labelFor(state.tasks.find((t) => !t.archived));
  const proxy = labelFor(state.proxies.find((p) => !p.legacy));
  const saved = managementExamples(language, { profile, task, proxy });
  const quick = shortcutExamples(language) ?? englishShortcuts;
  const second = tiles[1]?.number;
  const practice = tiles.find((t) => URL.parse(t.url)?.pathname === "/lab/tasks");
  const commands = [
    second ? quick.numbered(second) : quick.down,
    quick.up,
    quick.controls,
    quick.articles,
    quick.links,
    ...(second && quick.language === "en" ? ["Next window"] : []),
    ...(practice ? ["Window " + practice.number + ", type apples into Search products"] : []),
  ];
  function group(title: string, items: string[], help: string) {
    return (
      <section className="window-example-section" key={title} aria-label={title}>
        <h4>{title}</h4>
        <p>{help}</p>
        <div className="window-examples">
          {[...new Set(items)].map((line) => (
            <button
              type="button"
              key={line}
              className="button secondary small"
              onClick={() => choose(line)}
            >
              <bdi>{line}</bdi>
            </button>
          ))}
        </div>
      </section>
    );
  }
  const sessions = group(
    "Live windows",
    commands,
    tiles.length
      ? "Use the selected window or say its number."
      : "Open a browser first. The practice pages work without an account.",
  );
  const plans = group(
    "Across windows",
    [
      quick.allArticles,
      quick.scrollCollect,
      quick.collectBoth,
      ...(quick.language === "en" ? ["All windows, collect headings then collect links"] : []),
    ],
    "Link up to eight steps with “" + quick.connector + "”. Review the windows before running.",
  );
  const settings = group(
    "Profiles and tasks",
    [saved[0], saved[1]],
    "Start a stopped profile or run a saved collection task. Replace any sample names.",
  );
  const addresses = group(
    "Saved connections",
    [saved[2], saved[3]],
    "Use your saved profile and proxy names. Replace the sample IP with the address from your provider.",
  );
  return (
    <section className="window-tray" aria-label="Command examples">
      <ToolHeading title="Choose a command to edit" close={close} />
      <p>
        Choose an example, check the names and press Enter. Never include passwords or verification
        codes.
      </p>
      <div className="window-example-groups">
        {tiles.length
          ? [sessions, plans, settings, addresses]
          : [settings, addresses, sessions, plans]}
      </div>
    </section>
  );
}

export function CollectFromWindows({
  tiles,
  selected,
  close,
  prepare,
  highlight,
  picked,
}: Close & {
  picked?: { id: string };
  tiles: Tile[];
  selected?: Tile;
  highlight: (chosen: Tile[]) => void;
  prepare: (text: string, tiles: Tile[]) => void;
}) {
  const [opened] = useState(tiles);
  const [menu, setMenu] = useState({ value: selected?.id ?? "all", picked });
  const target = menu.picked === picked ? menu.value : picked?.id;
  useEffect(() => {
    highlight(target === "all" ? opened : opened.filter((t) => t.id === target));
  }, [target, opened, highlight]);
  const [preset, setPreset] = useState<CollectionPreset>("articles");
  const chosen = target === "all" ? opened : opened.filter((t) => t.id === target);
  const changed =
    !chosen.length ||
    (target === "all" && opened.length !== tiles.length) ||
    chosen.some(
      (before) =>
        !sameWindow(
          before,
          tiles.find((t) => t.id === before.id),
        ),
    );
  const blocked = chosen.some((t) => !t.eligible);
  const name = target === "all" ? "All windows" : "Window " + chosen[0]?.number;
  const presets = [
    ...collectionPresets,
    {
      name: "Headings",
      selector: collectionSelectors.headings,
      help: "Visible headings in document order.",
    },
  ];
  const selectedPreset = presets.find((item) => item.selector === collectionSelectors[preset]);
  return (
    <section className="window-tray" aria-label="Collect from windows">
      <ToolHeading title="Collect page content" close={close} />
      <form
        className="window-collect"
        onSubmit={(e) => {
          e.preventDefault();
          if (!changed && !blocked) prepare(name + ", collect " + preset, opened);
        }}
      >
        <label className="field">
          Collect from
          <select
            value={target}
            onChange={(event) => {
              const id = event.target.value;
              setMenu({ value: id, picked });
            }}
          >
            {opened.map((tile) => (
              <option key={tile.id} value={tile.id}>
                Window {tile.number} · {tile.name}
              </option>
            ))}
            {opened.length > 1 && <option value="all">All {opened.length} windows</option>}
          </select>
        </label>
        <label className="field">
          Content to collect
          <select
            value={preset}
            onChange={(event) => setPreset(event.target.value as CollectionPreset)}
          >
            {Object.entries(collectionSelectors).map(([value, selector]) => (
              <option value={value} key={value}>
                {presets.find((item) => item.selector === selector)?.name ?? value}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" className="button primary" disabled={changed || blocked}>
          Review collection
        </button>
      </form>
      {changed || blocked ? (
        <p className="inline-error" role="alert">
          {changed
            ? "The windows changed. Reopen Collect to refresh the list."
            : "Open Browser to resolve control or attention for the selected windows."}
        </p>
      ) : (
        <p>
          {selectedPreset?.help} Saves up to {windowCollectionLimit} records per window in
          Collections.
        </p>
      )}
    </section>
  );
}
