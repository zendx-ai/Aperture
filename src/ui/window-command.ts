import type { CollectionPreset } from "./collection-presets.ts";
import type { ElementReference } from "../shared/types.ts";

export type Slot = { id: string; number: number };
export type WindowKey = Slot & {
  generation: number;
  pageId: string;
  revision: number;
  url: string;
  eligible: boolean;
};
export type WindowScope = { selected: number | null; numbers: number[] };
export type CommandSource = "typed" | "voice";

export function assignNumbers(previous: Slot[], ids: string[]): Slot[] {
  const remaining = new Set(ids);
  const next = previous.filter((item) => remaining.delete(item.id));
  if (!remaining.size && next.length === previous.length) return previous;
  const taken = new Set(next.map((item) => item.number));
  let n = 1;
  for (const id of remaining) {
    while (taken.has(n)) n++;
    next.push({ id, number: n++ });
  }
  return next.sort((a, b) => a.number - b.number);
}

export function sameWindow(before: WindowKey, current: WindowKey | undefined) {
  return (
    !!current &&
    before.id === current.id &&
    before.number === current.number &&
    before.pageId === current.pageId &&
    before.revision === current.revision &&
    before.url === current.url &&
    before.generation === current.generation &&
    before.eligible === current.eligible
  );
}

export type WindowIntent =
  | { kind: "focus" }
  | { kind: "inspect" }
  | { kind: "back" | "forward" | "reload" | "nextTab" | "previousTab" | "newTab" }
  | { kind: "scroll"; x: number; y: number }
  | { kind: "navigate"; url: string }
  | { kind: "collect"; source: CollectionPreset }
  | { kind: "wait"; text: string }
  | { kind: "check"; text: string }
  | { kind: "click"; label: string }
  | { kind: "hover"; label: string }
  | { kind: "select"; label: string; option: string }
  | { kind: "fill"; label: string; text: string };

export type WindowPlan = { numbers: number[]; action: WindowIntent };

const names = [
  "zero",
  "one",
  "two",
  "three",
  "four",
  "five",
  "six",
  "seven",
  "eight",
  "nine",
  "ten",
  "eleven",
  "twelve",
  "thirteen",
  "fourteen",
  "fifteen",
  "sixteen",
  "seventeen",
  "eighteen",
  "nineteen",
  "twenty",
];
const ordinals = [
  "first",
  "second",
  "third",
  "fourth",
  "fifth",
  "sixth",
  "seventh",
  "eighth",
  "ninth",
  "tenth",
];
const chinese = [..."零一二三四五六七八九十"];
function windowNumber(value: string) {
  const word = value.toLowerCase().trim().replace(/^#/, "");
  if (/^\d{1,3}$/.test(word)) return Number(word);
  const english = names.indexOf(word);
  return english > 0 ? english : chinese.indexOf(word);
}
const allWindows = /^(?:all windows|every window|所有窗口|全部窗口|所有視窗|全部視窗)$/i;
function targets(value: string, scope: WindowScope) {
  const clean = value.toLowerCase();
  if (allWindows.test(clean)) return scope.numbers;
  const ordinal = /^([a-z]+) window$/.exec(clean);
  if (ordinal) return [ordinals.indexOf(ordinal[1]) + 1];
  return clean
    .replace(/^第?([0-9零一二三四五六七八九十]+)(?:个|個|号|號)?(?:窗口|視窗)$/, "$1")
    .split(/\s*(?:\band\b|和|、)\s*/)
    .map((part) => windowNumber(part.replace(/^(?:windows?\s+(?:number\s+)?|窗口|視窗)\s*/, "")));
}

const identifier = String.raw`#?(?:\d{1,3}|[a-z]+|[零一二三四五六七八九十])`;
const windowWord = String.raw`(?:windows?\s+(?:number\s+)?|(?:窗口|視窗)\s*)`;
const numbered =
  windowWord +
  identifier +
  String.raw`(?:\s*(?:and\s+|和|、)` +
  windowWord +
  "?" +
  identifier +
  ")*";
const targetWords = [
  "all windows|every window|(?:所有|全部)(?:窗口|視窗)",
  "第?[0-9零一二三四五六七八九十]{1,3}(?:个|個|号|號)?(?:窗口|視窗)",
  "(?:" + ordinals.join("|") + ") window",
  numbered,
].join("|");
const prefix = new RegExp(
  String.raw`^(?:(?:switch to|select|focus(?: on)?|show|in)\s+|(?:切换到?|切換到?|选择|選擇|在)\s*)?(` +
    targetWords +
    String.raw`)(?=$|[ ,.：:，。]|[一-龥])[,，:：。. ]*(?:[-–—]\s+)?(.*)$`,
  "i",
);
const suffix = new RegExp("^(.+?)\\s+(?:in|on|for)\\s+(" + targetWords + ")$", "i");

function destination(value: string): string {
  const address = value
    .trim()
    .replace(/\s+dot\s+/gi, ".")
    .replace(/\s+slash\s+/gi, "/");
  if (
    !address ||
    /[\s\\]/.test(address) ||
    (!/^https?:\/\//i.test(address) && !/^([\w-]+\.)+[a-z]{2,}(?::\d+)?(?:[/?#]|$)/i.test(address))
  )
    throw new Error("Use an HTTP or HTTPS website address.");
  const url = URL.parse(/^https?:\/\//i.test(address) ? address : "https://" + address);
  if (!url || !["http:", "https:"].includes(url.protocol) || url.username || url.password)
    throw new Error("Use a website address without credentials.");
  return url.href;
}

function intent(raw: string): WindowIntent {
  // Punctuation from a recognizer can follow a verb. Never silently edit a
  // dictated URL, label or a field value to make it match a different target.
  const value = raw.replace(/[.!?。！？]+$/, "").trim();
  if (!raw) return { kind: "focus" };
  if (/^(?:(?:go|navigate) )?back$|^后退$/i.test(value)) return { kind: "back" };
  if (/^(?:go )?forward$|^前[进進]$/i.test(value)) return { kind: "forward" };
  if (/^(reload|refresh)( the page| page)?$|^刷新$/i.test(value)) return { kind: "reload" };
  if (/^(?:open (?:a )?)?new tab$|^新建(?:标签页|標籤頁)$/i.test(value)) return { kind: "newTab" };
  if (/^(?:switch to )?next tab$|^下一[个個](?:标签页|標籤頁)$/i.test(value))
    return { kind: "nextTab" };
  if (/^(?:switch to )?(previous|last) tab$|^上一[个個](?:标签页|標籤頁)$/i.test(value))
    return { kind: "previousTab" };
  if (/^(inspect|show controls|list controls|查看控件|列出操作)$/i.test(value))
    return { kind: "inspect" };
  const scroll =
    /^(?:scroll|page) (up|down|left|right)$|^(?:向|往)?(上|下|左|右)(?:滚动|滾動|翻页|翻頁|滚|滾)$/i.exec(
      value,
    );
  if (scroll) {
    const dir = (scroll[1] ?? scroll[2]).toLowerCase();
    const x = dir === "right" || dir === "右" ? 500 : dir === "left" || dir === "左" ? -500 : 0;
    return { kind: "scroll", x, y: x ? 0 : dir === "up" || dir === "上" ? -500 : 500 };
  }
  const wait = /^(wait for |check for |等待|检查|檢查)(.{1,140})$/i.exec(raw);
  if (wait) return { kind: /^(wait|等待)/i.test(wait[1]) ? "wait" : "check", text: wait[2].trim() };
  const open = /^(?:(?:go to|open|visit|navigate to)\s+|(?:打开|打開)\s*)(.+)$/i.exec(raw);
  if (open) return { kind: "navigate", url: destination(open[1]) };
  const collect =
    /^(?:collect|save|extract)(?: the)?(?: (articles|links|headings|rows|content|page))?$|^(?:采集|採集)(文章|链接|鏈接|連結|标题|標題|列表|内容|內容)?$/i.exec(
      value,
    );
  if (collect) {
    switch ((collect[1] ?? collect[2] ?? "").toLowerCase()) {
      case "links":
      case "链接":
      case "鏈接":
      case "連結":
        return { kind: "collect", source: "links" };
      case "articles":
      case "文章":
        return { kind: "collect", source: "articles" };
      case "headings":
      case "标题":
      case "標題":
        return { kind: "collect", source: "headings" };
      case "rows":
      case "列表":
        return { kind: "collect", source: "rows" };
      default:
        return { kind: "collect", source: "content" };
    }
  }
  const hover = /^(?:hover (?:over )?|(?:悬停在|懸停在)\s*)(.{1,140})$/i.exec(raw);
  if (hover) return { kind: "hover", label: hover[1].trim() };
  const choose = /^(?:choose|select) (.{1,140}?) (?:in|from) (.{1,140})$/i.exec(raw);
  if (choose) {
    if (/\s(?:in|from)\s/i.test(choose[2]))
      throw new Error("Use one option and one exact field name.");
    return { kind: "select", option: choose[1], label: choose[2].trim() };
  }
  const cnChoose = /^在(.{1,140}?)(?:选择|選擇)\s*(.{1,140})$/.exec(raw);
  if (cnChoose) return { kind: "select", label: cnChoose[1].trim(), option: cnChoose[2] };
  const click = /^(?:click\s+|(?:点击|點擊)\s*)(.{1,140})$/i.exec(raw);
  if (click) return { kind: "click", label: click[1].trim() };
  const fill = /^type\s+(.{1,1000})\s+into\s+(.{1,140})$/i.exec(raw);
  if (fill) return { kind: "fill", text: fill[1], label: fill[2].trim() };
  const chineseFill = /^在(.{1,140}?)(?:输入|輸入)\s*(.{1,1000})$/.exec(raw);
  if (chineseFill) return { kind: "fill", text: chineseFill[2], label: chineseFill[1].trim() };
  throw new Error("Command not recognized. Edit the text or choose a command from Examples.");
}

function trailingTarget(text: string) {
  return suffix.exec(text.replace(/[.!?。！？]+$/, "").trim());
}

// Only a complete destination can disambiguate a spoken website from a
// saved name such as “Dot Com Research”. Target availability is checked later.
export function opensSpokenAddress(step: string) {
  if (!/^open\s+[\w-]+\s+dot\s+/i.test(step)) return false;
  try {
    return intent(trailingTarget(step)?.[1] ?? step).kind === "navigate";
  } catch {
    return false;
  }
}

// Parsing creates data only. Workflow proposals require separate human review.
export function parseCommand(raw: string, scope: WindowScope, inherited?: number[]): WindowPlan {
  let text = raw.trim();
  const bare = text.replace(/[.!?。！？]+$/, "").trim();
  if (!bare || text.length > 1400) throw new Error("Enter one short command.");
  if (!scope.numbers.length) throw new Error("Start a window first.");
  let numbers = inherited ?? (scope.selected === null ? [] : [scope.selected]);
  const step = /^(?:switch to )?(next|previous) window$|^(下一|上一)[个個]?(?:窗口|視窗)$/i.exec(
    bare,
  );
  if (step) {
    const delta = /^(next|下一)$/i.test(step[1] ?? step[2]) ? 1 : -1;
    const index = scope.numbers.indexOf(scope.selected ?? -1);
    return {
      numbers: [
        scope.numbers[(Math.max(0, index) + delta + scope.numbers.length) % scope.numbers.length],
      ],
      action: { kind: "focus" },
    };
  }
  const leading = prefix.exec(text);
  const trailing = trailingTarget(text);
  if (leading && trailing) throw new Error("Use only one window selection per command.");
  if (leading) {
    numbers = targets(leading[1], scope);
    text = leading[2].trim();
  } else if (trailing) {
    numbers = targets(trailing[2], scope);
    text = trailing[1].trim();
  }
  if (
    !numbers.length ||
    numbers.some((n) => !scope.numbers.includes(n)) ||
    new Set(numbers).size !== numbers.length
  )
    throw new Error("Choose a current window number.");
  const action = intent(text);
  // An explicit “all” resolves to the scope's array itself. Preserve that
  // distinction through inherited steps even if only one window is open.
  const group = numbers.length > 1 || numbers === scope.numbers;
  if (group && !["scroll", "collect", "inspect", "wait", "check"].includes(action.kind))
    throw new Error(
      "Choose one window for this action. Use a group for scrolling, checks, inspection or collection.",
    );
  return { numbers, action };
}

type NamedControl = Pick<ElementReference, "ref" | "role" | "name" | "tag" | "type" | "sensitive">;
export function resolveControl<E extends NamedControl>(
  elements: E[],
  label: string,
  action: "click" | "fill" | "hover" | "select",
  source: CommandSource = "typed",
) {
  const clean = (s: string) => s.trim().toLowerCase().replace(/\s+/g, " ");
  const requested = clean(label);
  // Speech recognition can add a final period. Require one unique match
  // across both spellings and show the actual label for confirmation.
  const labels = new Set([requested]);
  if (source === "voice" && /[^.。][.。]$/u.test(requested))
    labels.add(requested.slice(0, -1).trim());
  const matches = elements.filter((el) => el.name.trim() && labels.has(clean(el.name)));
  if (matches.length !== 1)
    throw new Error(
      matches.length
        ? "More than one control has this label. Open the window to choose."
        : "No unique control found. Try “Show controls”.",
    );
  const control = matches[0];
  if (action === "select" && control.tag !== "select")
    throw new Error("Choose a standard single-choice menu. Use Browser for other controls.");
  if (control.sensitive)
    throw new Error("Use Browser for sensitive controls. Check the field and review again.");
  if (
    action === "fill" &&
    (!(
      control.tag === "textarea" ||
      (control.tag === "input" && ["", "text", "search"].includes(control.type ?? ""))
    ) ||
      /password|passcode|\b(pin|otp|card|cvv|cvc)\b|verif(?:y|ication)|secret|token|one.time|密码|验证码/i.test(
        control.name,
      ))
  )
    throw new Error(
      "Use the browser directly for this field. Voice typing is for ordinary text and search fields.",
    );
  return control;
}
