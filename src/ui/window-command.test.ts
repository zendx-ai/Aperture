import test from "node:test";
import assert from "node:assert/strict";
import { assignNumbers, parseCommand, sameWindow, resolveControl } from "./window-command.ts";

const two = { selected: 1, numbers: [1, 2] };
test("window numbers survive refresh, removal, and delayed starts", () => {
  const first = assignNumbers([], ["a", "b"]);
  assert.deepEqual(first, [
    { id: "a", number: 1 },
    { id: "b", number: 2 },
  ]);
  assert.deepEqual(assignNumbers(first, ["b", "a"]), first);
  assert.deepEqual(assignNumbers(first, ["b", "c"]), [
    { id: "c", number: 1 },
    { id: "b", number: 2 },
  ]);
  assert.deepEqual(assignNumbers(first, ["b"]), [{ id: "b", number: 2 }]);
});
test("normalizes final speech and routes across live windows", () => {
  for (const example of [
    "Window two, scroll down.",
    "Scroll down in window 2",
    "Second window scroll down",
    "窗口二，向下滚动。",
  ]) {
    const plan = parseCommand(example, two);
    assert.deepEqual(plan.numbers, [2]);
    assert.equal(plan.action.kind, "scroll");
  }
  assert.deepEqual(parseCommand("all windows scroll up", two).numbers, [1, 2]);
  assert.deepEqual(parseCommand("scroll down in windows 1 and 2", two).numbers, [1, 2]);
  assert.deepEqual(parseCommand("window two", two), { numbers: [2], action: { kind: "focus" } });
  assert.equal(parseCommand("Collect articles on window one", two).action.kind, "collect");
  assert.equal(parseCommand("go back", two).action.kind, "back");
  assert.equal(parseCommand("next window", two).numbers[0], 2);
  assert.equal(parseCommand("open example.org in window two", two).action.kind, "navigate");
});
test("voice punctuation and traditional spellings preserve the intended control and window", () => {
  const field = { ref: "a", name: "Search", role: "textbox", tag: "input", type: "search" };
  const punctuated = { ...field, ref: "b", name: "Search." };
  assert.equal(resolveControl([field], "search.", "fill", "voice").ref, "a");
  assert.equal(resolveControl([field], "Search。", "click", "voice").ref, "a");
  assert.equal(resolveControl([punctuated], "search.", "click", "voice").ref, "b");
  assert.throws(() => resolveControl([field, punctuated], "search.", "click", "voice"));
  assert.throws(() => resolveControl([field], "Search.", "click"));
  assert.throws(() => resolveControl([field], "Search...", "click", "voice"));
  assert.throws(() => resolveControl([{ ...field, sensitive: true }], "Search.", "fill", "voice"));
  for (const phrase of [
    "Window 2 - Show Controls",
    "Window two — show controls",
    "窗口2 列出操作",
  ]) {
    assert.deepEqual(parseCommand(phrase, two), { numbers: [2], action: { kind: "inspect" } });
  }
  assert.deepEqual(parseCommand("所有窗口,採集鏈接。", two), {
    numbers: [1, 2],
    action: { kind: "collect", source: "links" },
  });
  assert.throws(() => parseCommand("窗口二,查看空間。", two));
  assert.throws(() => parseCommand("Window 1 - 2 scroll down", two));
});
test("refuses ambiguous targets, action chaining, unsafe schemes and destructive speech", () => {
  for (const text of [
    "window 7 scroll down",
    "window one and three go back",
    "all windows click Submit",
    "all windows type yes into Confirm",
    "window one scroll down then go back",
    "delete profile",
    "open javascript:alert(1)",
    "open https://user:password@example.org",
    "go to data:text/html,html",
    "approve",
    "",
    "windows 1 and 1 scroll up",
    "window one click Submit on window two",
  ]) {
    assert.throws(() => parseCommand(text, two), text);
  }
  assert.throws(() => parseCommand("scroll down", { selected: null, numbers: [1, 2] }));
});
test("a delayed command retains a single owner, page, URL and revision", () => {
  const value = {
    id: "s",
    number: 1,
    generation: 4,
    pageId: "p",
    revision: 7,
    url: "https://site.invalid/",
    eligible: true,
  };
  assert.equal(sameWindow(value, { ...value }), true);
  for (const change of [
    { id: "x" },
    { number: 2 },
    { generation: 5 },
    { pageId: "z" },
    { revision: 8 },
    { url: "https://site.invalid/b" },
    { eligible: false },
  ]) {
    assert.equal(sameWindow(value, { ...value, ...change }), false);
  }
  assert.equal(sameWindow(value, undefined), false);
});
test("only unique controls can be targeted and sensitive values are refused", () => {
  const input = { ref: "r1", name: "Search", role: "textbox", tag: "input", type: "text" };
  assert.equal(resolveControl([input], "search", "fill").ref, "r1");
  assert.throws(() => resolveControl([input, { ...input, ref: "r2" }], "Search", "fill"));
  assert.throws(() => resolveControl([{ ...input, type: "password" }], "Search", "fill"));
  assert.throws(() => resolveControl([{ ...input, sensitive: true }], "Search", "fill"));
  assert.throws(() =>
    resolveControl([{ ...input, name: "Verification code" }], "Verification code", "fill"),
  );
  assert.throws(() => resolveControl([input], "Search it", "click"));
  assert.deepEqual(parseCommand("Window 2 type Café  文本 into Search", two).action, {
    kind: "fill",
    text: "Café  文本",
    label: "Search",
  });
});

test("common English and Mandarin window phrases keep the addressed destination", () => {
  for (const phrase of [
    "Window number two. Scroll down.",
    "In window two, scroll down",
    "第二个窗口，向下滚动。",
    "在二号窗口向下翻页",
    "視窗二，向下滾動。",
  ]) {
    assert.deepEqual(
      parseCommand(phrase, two),
      {
        numbers: [2],
        action: { kind: "scroll", x: 0, y: 500 },
      },
      phrase,
    );
  }
  assert.deepEqual(parseCommand("切换到窗口二。", two), {
    numbers: [2],
    action: { kind: "focus" },
  });
  assert.deepEqual(parseCommand("Window one and window two, collect links.", two).numbers, [1, 2]);
  assert.deepEqual(parseCommand("窗口一和窗口二采集文章", two).numbers, [1, 2]);
  assert.deepEqual(parseCommand("窗口二，在搜索框输入你好，世界！", two).action, {
    kind: "fill",
    label: "搜索框",
    text: "你好，世界！",
  });
});

test("protects exact URL punctuation and refuses broad writes even with a single open window", () => {
  for (const url of [
    "https://example.org/p?q=why?",
    "https://example.org/a!",
    "https://example.org/file.",
  ]) {
    assert.deepEqual(parseCommand("Window 1, open " + url, two).action, { kind: "navigate", url });
  }
  assert.throws(() => parseCommand("all windows click Pay", { selected: 1, numbers: [1] }));
  assert.throws(() => parseCommand("窗口二十一向下滚动", two));
  assert.throws(() => parseCommand("window 2, window 1 scroll up", two));
  assert.throws(() => parseCommand("window 2 scroll down in window 2", two));
});

test("ambiguous spoken ordinals never become a different live number", () => {
  for (const raw of ["第一二个窗口，向下滚动", "第二三个窗口，刷新", "第一二三号窗口，采集内容"]) {
    assert.throws(() => parseCommand(raw, two), raw);
  }
  assert.deepEqual(parseCommand("第二個窗口,向下滾動。", two).numbers, [2]);
});
