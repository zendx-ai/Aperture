import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyEvent,
} from "react";
import { createPortal } from "react-dom";
import {
  ArrowUpRight,
  Camera,
  Check,
  Circle,
  Clipboard,
  ContactRound,
  Copy,
  CopyPlus,
  Ellipsis,
  Download,
  Files,
  FolderOpen,
  Monitor,
  Pause,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Scissors,
  Search,
  Settings2,
  Square,
  TextSelect,
  Trash2,
  Zap,
  type LucideIcon,
} from "lucide-react";
import type { Profile, WorkspaceState } from "../shared/types";
import { useClient, type View } from "./client";
import { occupied } from "./common";
import { resolveProfileEngine } from "./profile-engine";
import "./context-menu.css";

type MenuItem = {
  label: string;
  icon: LucideIcon;
  run: () => void;
  disabled?: boolean;
  danger?: boolean;
};
type Popup = {
  target: HTMLElement;
  identity: string;
  anchor: HTMLElement;
  host: HTMLElement;
  x: number;
  y: number;
  selection: string;
  range?: [number, number];
};
type Props = {
  view: View;
  title: string;
  onEdit: (profile: Profile) => void;
  onTrash: (profile: Profile) => void;
  onSelect: (id: string) => void;
  onAccounts: (id: string) => void;
  onSession: (id: string, profileId: string) => void;
  onStart: (profile: Profile) => Promise<void>;
  onCreate: () => void;
  onQuick: () => void;
  quickDisabled: boolean;
  atCapacity: boolean;
  go: (page: View) => void;
};

function inputField(el: HTMLElement): el is HTMLInputElement | HTMLTextAreaElement {
  return (
    el instanceof HTMLTextAreaElement ||
    (el instanceof HTMLInputElement &&
      ["text", "search", "password", "url", "tel", "number"].includes(el.type))
  );
}

// A desk may still display a stopped session. Bind the profile's controls
// and the open menu to the exact session that View and Stop will use.
export function profileMenuTarget(state: WorkspaceState, profileId?: string) {
  const session = state.sessions.find((s) => s.profileId === profileId && occupied(s));
  return {
    session,
    attributes: {
      "data-menu-profile": profileId,
      "data-menu-owner": session && [session.id, session.generation].join("/"),
    },
  };
}

function menuIdentity(el: HTMLElement) {
  const owner = el.closest<HTMLElement>("[data-menu-owner]")?.dataset.menuOwner;
  const item = el.closest<HTMLElement>("[data-menu-profile],[data-copy-id]")?.dataset;
  return JSON.stringify([owner, item?.menuProfile, item?.copyId]);
}
function bound(popup: Popup) {
  return popup.target.isConnected && popup.identity === menuIdentity(popup.target);
}
function getPopup(target: HTMLElement, x?: number, y?: number): Popup {
  const host = target.closest<HTMLElement>("dialog[open]") ?? document.body;
  const anchor =
    target.closest<HTMLElement>("button, a, input, textarea, select, summary, [tabindex]") ??
    target.closest<HTMLElement>("[data-menu-scope]")?.querySelector<HTMLElement>("button") ??
    target;
  const rect = anchor.getBoundingClientRect();
  const text = window.getSelection();
  const selection =
    text && !text.isCollapsed && text.rangeCount && text.getRangeAt(0).intersectsNode(target)
      ? text.toString()
      : "";
  const range: [number, number] | undefined =
    inputField(target) && target.selectionStart !== null
      ? [target.selectionStart, target.selectionEnd ?? target.selectionStart]
      : undefined;
  return {
    target,
    identity: menuIdentity(target),
    anchor,
    host,
    x: x ?? rect.left + 10,
    y: y ?? rect.bottom,
    selection,
    range,
  };
}

const actionIcons = new Map<string, LucideIcon>([
  ["Restore", RotateCcw],
  ["Restore as new profile", RotateCcw],
  ["Pause preview", Pause],
  ["Resume preview", Play],
  ["Capture screenshot", Camera],
  ["Start recording", Circle],
  ["Stop recording", Square],
  ["Show window", Monitor],
  ["Reopen in a window", Monitor],
  ["View session", FolderOpen],
  ["Select window", Check],
  ["Open collection", FolderOpen],
  ["Export collection", Download],
  ["Download file", Download],
  ["Page files", Files],
  ["Rename group", Pencil],
  ["New task", Plus],
  ["Edit task", Pencil],
  ["Run task", Play],
  ["New template", Plus],
  ["Edit template", Pencil],
  ["Create profiles from template", CopyPlus],
  ["Check proxy", RefreshCw],
  ["Add proxy", Plus],
  ["Edit proxy", Pencil],
]);

// Only controls explicitly marked by the trusted UI can supply a menu command.
// Their existing handlers own navigation, confirmation and pending state.
function controls(root: HTMLElement, attribute: "data-menu-action" | "data-view-action") {
  const selector = "[" + attribute + "]";
  const nodes = Array.from(root.querySelectorAll<HTMLElement>(selector));
  if (root.matches(selector)) nodes.unshift(root);
  return nodes
    .filter(
      (el) =>
        el.getClientRects().length > 0 &&
        (attribute === "data-view-action" || el.closest("[data-menu-scope]") === root),
    )
    .map((el) => {
      const label = el.getAttribute(attribute)!;
      const danger = el.hasAttribute("data-menu-danger");
      const icon = danger
        ? Trash2
        : el.hasAttribute("data-menu-copy")
          ? Copy
          : (actionIcons.get(label) ?? ArrowUpRight);
      return {
        label,
        icon,
        danger,
        disabled: el.matches(":disabled, [aria-disabled=true]"),
        run: () => {
          if (
            el.isConnected &&
            el.getClientRects().length &&
            el.getAttribute(attribute) === label &&
            !el.matches(":disabled,[aria-disabled=true]")
          ) {
            el.focus({ preventScroll: true });
            el.click();
          }
        },
      };
    });
}

function editing(popup: Popup, notify: (message: string) => void): MenuItem[] {
  const field = popup.target;
  if (!inputField(field) || field.disabled) return [];
  const selected = popup.range ? popup.range[1] > popup.range[0] : !!popup.selection;
  const editable = !field.readOnly;
  const restore = () => {
    field.focus({ preventScroll: true });
    if (popup.range) field.setSelectionRange(...popup.range);
  };
  const edit = (action: string) => {
    restore();
    if (!document.execCommand(action)) notify("Use the keyboard shortcut for this field.");
  };
  const items: MenuItem[] = [];
  if (field.type !== "password") {
    if (editable)
      items.push({ label: "Cut", icon: Scissors, disabled: !selected, run: () => edit("cut") });
    items.push({ label: "Copy", icon: Copy, disabled: !selected, run: () => edit("copy") });
  }
  if (editable)
    items.push({
      label: "Paste",
      icon: Clipboard,
      run: async () => {
        restore();
        try {
          const text = await navigator.clipboard.readText();
          if (
            !field.isConnected ||
            document.activeElement !== field ||
            field.disabled ||
            field.readOnly
          )
            return;
          if (!document.execCommand("insertText", false, text))
            notify("Use the paste shortcut in this field.");
        } catch {
          notify("Clipboard access is unavailable. Use the paste shortcut in this field.");
        }
      },
    });
  items.push({
    label: "Select all",
    icon: TextSelect,
    run: () => {
      field.focus();
      field.select();
    },
  });
  return items;
}

export function AppContextMenu(props: Props) {
  const { state, refresh, execute, notify, connectionError, pendingTarget, profileLabels } =
    useClient();
  const [popup, setPopup] = useState<Popup>();
  const menu = useRef<HTMLDivElement>(null);
  function close(restore = false) {
    if (restore && popup?.anchor.isConnected) popup.anchor.focus({ preventScroll: true });
    setPopup(undefined);
  }
  useEffect(() => {
    setPopup(undefined);
    function request(event: MouseEvent | KeyboardEvent) {
      if (event.defaultPrevented || !(event.target instanceof Element)) return;
      const el =
        event.target instanceof HTMLElement
          ? event.target
          : event.target.closest<HTMLElement>("button, a, [data-menu-scope], .app-shell");
      if (!el) return;
      // Live website clicks are handled by the preview surface itself.
      if (el.closest(".preview-frame,.screencast-stage")) {
        if (event instanceof MouseEvent) event.preventDefault();
        return;
      }
      event.preventDefault();
      if (el.closest(".aperture-menu")) return;
      const mouse = event instanceof MouseEvent && (event.clientX !== 0 || event.clientY !== 0);
      setPopup(mouse ? getPopup(el, event.clientX, event.clientY) : getPopup(el));
    }
    function key(event: KeyboardEvent) {
      if (event.key === "ContextMenu" || (event.key === "F10" && event.shiftKey)) {
        request(event);
      }
    }
    function trigger(event: MouseEvent) {
      const button =
        event.target instanceof Element && event.target.closest<HTMLElement>("[data-open-menu]");
      if (button)
        setPopup((previous) => (previous?.anchor === button ? undefined : getPopup(button)));
    }
    document.addEventListener("contextmenu", request);
    document.addEventListener("keydown", key);
    document.addEventListener("click", trigger);
    return () => {
      document.removeEventListener("contextmenu", request);
      document.removeEventListener("keydown", key);
      document.removeEventListener("click", trigger);
    };
  }, [props.view]);
  useLayoutEffect(() => {
    if (
      popup &&
      (!bound(popup) ||
        !menu.current ||
        (popup.host instanceof HTMLDialogElement && !popup.host.open))
    ) {
      setPopup(undefined);
    }
  });
  useLayoutEffect(() => {
    const panel = menu.current;
    const layer = panel?.parentElement;
    if (!popup || !panel || !layer) return;
    const anchorAtOpen = popup.anchor.getBoundingClientRect();
    const dismiss = () => setPopup(undefined);
    const outside = (e: Event) => {
      if (!(e.target instanceof Node) || panel.contains(e.target)) return;
      // A scroll that revealed the target can be delivered after the menu opens.
      if (e.type === "scroll" && bound(popup)) {
        const current = popup.anchor.getBoundingClientRect();
        if (current.top === anchorAtOpen.top && current.left === anchorAtOpen.left) return;
      }
      // Keep the backdrop in place through pointerup. Dismissing a menu
      // over a browser preview must never send input into the website.
      if (e.target === layer) {
        e.preventDefault();
        e.stopPropagation();
        if (e.type === "pointerdown") return;
      }
      if (
        (e.type === "pointerdown" || e.type === "focusin") &&
        popup.anchor.hasAttribute("data-open-menu") &&
        popup.anchor.contains(e.target)
      )
        return;
      dismiss();
    };
    const trigger = popup.anchor.hasAttribute("data-open-menu") ? popup.anchor : null;
    trigger?.setAttribute("aria-expanded", "true");
    layer.showPopover();
    const bounds = panel.getBoundingClientRect();
    panel.style.left = Math.max(8, Math.min(popup.x, innerWidth - bounds.width - 8)) + "px";
    panel.style.top = Math.max(8, Math.min(popup.y, innerHeight - bounds.height - 8)) + "px";
    (panel.querySelector<HTMLButtonElement>("button:enabled") ?? panel).focus({
      preventScroll: true,
    });
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("click", outside, true);
    document.addEventListener("contextmenu", outside, true);
    document.addEventListener("focusin", outside, true);
    popup.host.addEventListener("close", dismiss);
    document.addEventListener("scroll", outside, true);
    window.addEventListener("blur", dismiss);
    window.addEventListener("resize", dismiss);
    return () => {
      trigger?.setAttribute("aria-expanded", "false");
      if (layer.matches(":popover-open")) layer.hidePopover();
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("click", outside, true);
      document.removeEventListener("contextmenu", outside, true);
      document.removeEventListener("focusin", outside, true);
      popup.host.removeEventListener("close", dismiss);
      document.removeEventListener("scroll", outside, true);
      window.removeEventListener("blur", dismiss);
      window.removeEventListener("resize", dismiss);
    };
  }, [popup]);
  if (!popup || !bound(popup)) return null;
  const { target, host } = popup;
  const modal = host instanceof HTMLDialogElement;
  if (modal && !host.open) return null;
  const profileId = target.closest<HTMLElement>("[data-menu-profile]")?.dataset.menuProfile;
  const profile = profileId
    ? state?.profiles.find((p) => p.id === profileId && !p.trashedAt)
    : undefined;
  if (profileId && !profile) return null;
  const groups: MenuItem[][] = [];
  let title = props.title;
  let hint = "";
  const copy = async (value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      notify("Copied.");
    } catch {
      notify("Clipboard access is unavailable. Select and copy the text instead.", "error");
    }
  };
  const edit = editing(popup, (message) => notify(message, "error"));
  if (edit.length) {
    title = "Edit text";
    groups.push(edit);
  } else if (profile && state) {
    title = profileLabels.get(profile.id)?.title ?? profile.name;
    const { session: live } = profileMenuTarget(state, profile.id);
    const busy = !!connectionError || pendingTarget({ profileId: profile.id, sessionId: live?.id });
    const unavailable = busy || !!live;
    const engine = resolveProfileEngine(state.engines, profile, state.profileEngines);
    if (live)
      hint = live.cleanupPending
        ? "Wait for cleanup before changing this profile."
        : profile.disposable
          ? "Choose Save as profile before stopping to keep this Quick session."
          : live.control !== "human"
            ? "Choose View session to review who has control before stopping the browser."
            : "Stop this browser before editing or moving it to Trash.";
    else if (connectionError) hint = "Reconnect to the local service to start a browser.";
    else if (state.capacity?.unavailable) hint = "Review the session limit in Settings.";
    else if (props.atCapacity) hint = "Session limit reached. Stop a browser to free a slot.";
    else if (!engine?.available)
      hint = "This browser engine is unavailable. Check Settings → Browser engines.";
    const main: MenuItem[] = live
      ? [
          {
            label: "View session",
            icon: FolderOpen,
            run: () => props.onSession(live.id, profile.id),
          },
        ]
      : [
          {
            label: "Start session",
            icon: Play,
            disabled: busy || props.atCapacity || !engine?.available,
            run: () => void props.onStart(profile),
          },
        ];
    if (live && live.control === "human" && !profile.disposable && !live.cleanupPending)
      main.push({
        label: "Stop session",
        icon: Square,
        disabled: busy || live.status !== "running",
        run: () => void execute({ type: "session.stop", sessionId: live.id }),
      });
    groups.push(main);
    if (!profile.disposable)
      groups.push([
        {
          label: "Edit profile",
          icon: Pencil,
          disabled: unavailable,
          run: () => props.onEdit(profile),
        },
        {
          label: "Website accounts",
          icon: ContactRound,
          disabled: busy || profile.purging,
          run: () => props.onAccounts(profile.id),
        },
        {
          label: "Duplicate profile",
          icon: CopyPlus,
          disabled: unavailable,
          run: async () => {
            const response = await execute(
              { type: "profile.duplicate", profileId: profile.id },
              { success: "Profile duplicated." },
            );
            if (response?.data.profile) props.onSelect(response.data.profile.id);
          },
        },
        {
          label: "Save checkpoint",
          icon: RotateCcw,
          disabled: unavailable,
          run: () =>
            void execute(
              { type: "checkpoint.create", profileId: profile.id },
              { success: "Checkpoint saved. Review it in Checkpoints." },
            ),
        },
      ]);
    groups.push([{ label: "Copy profile ID", icon: Copy, run: () => void copy(profile.id) }]);
    if (!profile.disposable)
      groups.push([
        {
          label: "Move to Trash",
          icon: Trash2,
          danger: true,
          disabled: unavailable,
          run: () => props.onTrash(profile),
        },
      ]);
  } else {
    if (popup.selection)
      groups.push([{ label: "Copy", icon: Copy, run: () => void copy(popup.selection) }]);
    const scope = target.closest<HTMLElement>("[data-menu-scope]");
    const scopeItems = scope ? controls(scope, "data-menu-action") : [];
    if (scope && scopeItems.length) {
      title = scope.dataset.menuScope || props.title;
      groups.push(scopeItems.filter((item) => !item.danger));
      if (scope.dataset.copyId)
        groups.push([
          { label: "Copy ID", icon: Copy, run: () => void copy(scope.dataset.copyId!) },
        ]);
      groups.push(scopeItems.filter((item) => item.danger));
    } else if (modal) {
      title = host.querySelector("h2")?.textContent ?? host.getAttribute("aria-label") ?? "Dialog";
      const sections = Array.from(
        host.querySelectorAll<HTMLButtonElement>(".profile-section-links button"),
      );
      if (sections.length)
        groups.push(
          sections.map((s) => ({ label: s.innerText, icon: ArrowUpRight, run: () => s.click() })),
        );
      groups.push([{ label: "Return to dialog", icon: Check, run: () => popup.anchor.focus() }]);
    } else {
      const local = controls(document.body, "data-view-action");
      if (local.length) groups.push(local.slice(0, 6));
      if (props.view === "settings" || props.view === "connections") {
        const jump = Array.from(
          document.querySelectorAll<HTMLButtonElement>(".section-jump button"),
        ).filter((b) => b.getClientRects().length);
        groups.push(
          jump.map((b) => ({ label: b.innerText, icon: ArrowUpRight, run: () => b.click() })),
        );
      }
      if (props.view === "browser" || props.view === "windows")
        groups.push([
          { label: "New profile", icon: Plus, disabled: !state, run: props.onCreate },
          { label: "Quick session", icon: Zap, disabled: props.quickDisabled, run: props.onQuick },
          { label: "Open Trash", icon: Trash2, run: () => props.go("trash") },
        ]);
      groups.push([
        {
          label: "Pages and profiles",
          icon: Search,
          run: () => document.querySelector<HTMLButtonElement>(".page-switcher-trigger")?.click(),
        },
        { label: "Refresh workspace", icon: RefreshCw, run: () => void refresh() },
        ...(props.view !== "settings"
          ? [{ label: "Settings", icon: Settings2, run: () => props.go("settings") }]
          : []),
      ]);
    }
  }
  function navigate(e: ReactKeyEvent<HTMLDivElement>) {
    if (e.key === "Escape" || e.key === "Tab") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
      return;
    }
    const options = Array.from(
      e.currentTarget.querySelectorAll<HTMLButtonElement>("button:enabled"),
    );
    const current = options.indexOf(document.activeElement as HTMLButtonElement);
    if (!options.length) return;
    const length = options.length;
    const index = (
      {
        Home: 0,
        End: length - 1,
        ArrowDown: (current + 1) % length,
        ArrowUp: (current - 1 + length) % length,
      } as Record<string, number>
    )[e.key];
    if (typeof index === "number") {
      e.preventDefault();
      e.stopPropagation();
      options[index].focus();
    }
  }
  return createPortal(
    <div className="aperture-menu-layer" popover="manual">
      <div
        ref={menu}
        tabIndex={-1}
        className="aperture-menu"
        role="menu"
        aria-label={title + " actions"}
        onKeyDown={navigate}
      >
        <div className="menu-caption">
          <bdi>{title}</bdi>
        </div>
        {groups
          .filter((g) => g.length)
          .map((items, index) => (
            <div className="menu-actions" role="group" key={index}>
              {items.map(({ icon: Icon, ...a }, i) => (
                <button
                  key={a.label + "-" + i}
                  type="button"
                  role="menuitem"
                  disabled={a.disabled}
                  tabIndex={-1}
                  className={a.danger ? "destructive-text" : undefined}
                  onClick={() => {
                    if (!bound(popup) || a.disabled) return;
                    close(true);
                    a.run();
                  }}
                >
                  <Icon size={15} aria-hidden="true" />
                  {a.label}
                </button>
              ))}
            </div>
          ))}
        {hint && <p className="menu-note">{hint}</p>}
      </div>
    </div>,
    host,
  );
}

export function ProfileMenuTrigger({ name }: { name: string }) {
  return (
    <button
      type="button"
      data-open-menu=""
      className="icon-button profile-more"
      aria-label={"Profile actions for " + name}
      aria-haspopup="menu"
      aria-expanded="false"
      title="Profile actions · Edit, duplicate or move to Trash"
    >
      <Ellipsis size={17} />
    </button>
  );
}
