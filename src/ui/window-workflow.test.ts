import test from "node:test";
import assert from "node:assert/strict";
import { parseWorkflow, describeStep, parseProposal } from "./window-workflow.ts";

const scope = { numbers: [1, 2, 4], selected: 2 };
test("chains inherit the most recent target, including groups, and show the actual steps", () => {
  const plan = parseWorkflow(
    "Plan: window 1, scroll down then collect articles, then windows 2 and 4, scroll up then collect links.",
    scope,
  );
  assert.deepEqual(
    plan.map((p) => p.numbers),
    [[1], [1], [2, 4], [2, 4]],
  );
  assert.deepEqual(
    plan.map((p) => p.action.kind),
    ["scroll", "collect", "scroll", "collect"],
  );
  assert.deepEqual(plan.map(describeStep), [
    "Window 1 · Scroll down",
    "Window 1 · Collect articles",
    "Windows 2, 4 · Scroll up",
    "Windows 2, 4 · Collect links",
  ]);
  assert.deepEqual(
    parseWorkflow("所有窗口，向下滚动，然后采集文章。", scope).map((p) => p.numbers),
    [
      [1, 2, 4],
      [1, 2, 4],
    ],
  );
  assert.deepEqual(
    parseWorkflow("Window 4, next tab then wait for Results then collect rows", scope)[1],
    { numbers: [4], action: { kind: "wait", text: "Results" } },
  );
  assert.deepEqual(
    parseWorkflow("window 2, open https://example.test/a;b then show controls", scope)[0].action,
    { kind: "navigate", url: "https://example.test/a;b" },
  );
  assert.deepEqual(
    parseWorkflow(
      "Plan window two, type apples into Search then click Search then wait for Results then check for apples",
      scope,
    )[3].action,
    { kind: "check", text: "apples" },
  );
});
test("unsupported steps and ambiguous or misplaced group actions reject the whole plan", () => {
  for (const value of [
    "scroll down then delete profile",
    "scroll down then",
    "window 1, scroll up then window 3, collect links",
    "all windows, collect articles then click Buy",
    "all windows, scroll up then type foo into Bar",
    Array(10).fill("scroll up").join(" then "),
    "then collect links",
    "Plan: scroll up; ; collect articles",
    "Start profile Alpha then scroll down",
    "Select window 1 then javascript:alert(1)",
  ])
    assert.throws(() => parseWorkflow(value, scope), value);
  assert.equal(parseWorkflow("Type apples then pears into Search", scope)[0].action.kind, "fill");
  assert.equal(parseWorkflow("Type apples into Search then click Go", scope).length, 2);
});
test("model proposals require explicit targets and cannot contain approvals, management or scripts", () => {
  const accepted = parseProposal(["Window 4, scroll up", "All windows, collect headings"], scope);
  assert.deepEqual(
    accepted.map((step) => step.numbers),
    [[4], [1, 2, 4]],
  );
  for (const lines of [
    ["Window 3, click OK"],
    ["approve"],
    ["Start profile Office"],
    ["Window 4, click OK then collect links"],
    ["Window 1, open file:///tmp"],
    ["All windows, click Pay"],
    ["collect articles"],
    ["Window 2, click A\nwindow 1, click B"],
    Array(9).fill("window 1, collect links"),
    ["Window 2, click \u202eSubmit"],
  ])
    assert.throws(() => parseProposal(lines, scope), JSON.stringify(lines));
});

test("all named local languages support an addressed shortcut without a model", () => {
  const utterances = [
    "All windows, scroll down.",
    "所有窗口，向下滚动。",
    "En todas las ventanas, desplázate hacia abajo.",
    "Dans toutes les fenêtres, fais défiler vers le bas.",
    "In allen Fenstern nach unten scrollen.",
    "Em todas as janelas, role para baixo.",
    "مرر إلى الأسفل في جميع النوافذ.",
    "सभी विंडो में नीचे स्क्रॉल करें।",
    "すべてのウィンドウで下にスクロールしてください。",
    "모든 창에서 아래로 스크롤하세요.",
    "Прокрути вниз во всех окнах.",
    "Scorri verso il basso in tutte le finestre.",
    "Scroll omlaag in alle vensters.",
    "Przewiń w dół we wszystkich oknach.",
    "Tüm pencerelerde aşağı kaydır.",
    "Прокрути вниз у всіх вікнах.",
  ];
  for (const utterance of utterances)
    assert.deepEqual(
      parseWorkflow(utterance, scope),
      [{ numbers: scope.numbers, action: { kind: "scroll", x: 0, y: 500 } }],
      utterance,
    );
  assert.deepEqual(parseWorkflow("Ventana 4, recopila enlaces.", scope), [
    { numbers: [4], action: { kind: "collect", source: "links" } },
  ]);
  assert.throws(() => parseWorkflow("No recopiles enlaces en todas las ventanas.", scope));
  assert.throws(() => parseWorkflow("Window 3, recopila enlaces", scope));
  assert.throws(() => parseWorkflow("Ventana 3, recopila enlaces", scope));
  assert.throws(() =>
    parseWorkflow("En todas las ventanas, recopila enlaces y presiona Sí", scope),
  );
});

test("additional named controls keep labels and options separate and require exactly one window", () => {
  const plan = parseWorkflow("Window 4, hover over Details then choose South in Region", scope);
  assert.deepEqual(plan, [
    { numbers: [4], action: { kind: "hover", label: "Details" } },
    { numbers: [4], action: { kind: "select", option: "South", label: "Region" } },
  ]);
  for (const line of [
    "All windows, choose South in Region",
    "All windows, hover over Details",
    "window one choose South",
    "Choose South in Region in Month",
  ])
    assert.throws(() => parseWorkflow(line, scope), line);
});

test("the all-windows restriction survives an inherited target, URLs and edited plans remain literal", () => {
  const only = { selected: 1, numbers: [1] };
  assert.throws(() => parseWorkflow("all windows, collect links then click Send", only));
  assert.deepEqual(
    parseWorkflow("all windows, collect links then window 1, click Details", only)[1].action,
    { kind: "click", label: "Details" },
  );
  assert.deepEqual(
    parseWorkflow("open https://site.test/then/page then collect articles", only)[0].action,
    { kind: "navigate", url: "https://site.test/then/page" },
  );
  assert.throws(() => parseWorkflow("collect links then \u2028delete", only));
});
