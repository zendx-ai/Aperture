import test from "node:test";
import assert from "node:assert/strict";
import { parseWorkflow, describeStep, parseProposal } from "./window-workflow.ts";
import { voiceLanguages } from "./voice-language.ts";
import { shortcutExamples, shortcutStepFloor } from "./voice-shortcuts.ts";

const scope = { numbers: [1, 2, 4], selected: 2 };
test("every named language offers editable examples with the stated targets and actions", () => {
  for (const [language] of voiceLanguages) {
    if (language === "auto") continue;
    const examples = shortcutExamples(language);
    assert.ok(examples, language);
    const matching = (example: string, reference: string) => {
      assert.deepEqual(parseWorkflow(example, scope), parseWorkflow(reference, scope), example);
    };
    matching(examples.down, "Scroll down");
    matching(examples.up, "Scroll up");
    matching(examples.numbered(4), "Window 4, scroll down");
    matching(examples.controls, "Show controls");
    matching(examples.articles, "Collect articles");
    matching(examples.links, "Collect links");
    matching(examples.allArticles, "All windows, collect articles");
    assert(!examples.scrollCollect.includes(";"), language);
    matching(examples.scrollCollect, "All windows, scroll down then collect articles");
    matching(examples.collectBoth, "All windows, collect articles then collect links");
    assert.equal(shortcutStepFloor(examples.collectBoth), 2, language);
  }
  assert.equal(shortcutExamples("de-DE")?.articles, "Artikel sammeln");
  assert.equal(shortcutExamples("auto"), null);
  assert.equal(shortcutExamples("vi-VN"), null);
});

test("a known step followed by a connector still needs a second suggestion after a mishearing", () => {
  assert.equal(shortcutStepFloor("In alle vensters, verzamel artikelen daarna verzamelings."), 2);
  assert.equal(shortcutStepFloor("Collect articles then collect links and then …"), 3);
  assert.equal(shortcutStepFloor("Alle Fenster, Artikel sammeln, dann Links sammeln."), 2);
  assert.equal(shortcutStepFloor("Type à Paris puis demain into Search"), 1);
  assert.equal(shortcutStepFloor("Type today then tomorrow into Search"), 1);
  assert.equal(shortcutStepFloor("Show controls"), 1);
});

test("localized sequences keep the addressed windows and require a complete literal match", () => {
  const expected = parseWorkflow(
    "All windows, collect articles then window 4, collect links",
    scope,
  );
  for (const line of [
    "Alle Fenster, Artikel sammeln, dann Fenster 4, Links sammeln.",
    "Alle Fenster, Artikel sammeln. Dann Fenster 4, Links sammeln.",
    "Alle Fenster, Artikel sammeln und dann Fenster 4, Links sammeln.",
    "Во всех окнах, собери статьи и затем окно 4, собери ссылки.",
    "모든 창에서 기사 수집 그 다음 창 4에서 링크 수집",
    "Dans toutes les fenêtres, collecte les articles et puis fenêtre 4, collecte les liens",
    "En todas las ventanas, recopila artículos, luego en la ventana 4, recopila enlaces",
    "すべてのウィンドウで記事を収集、次にウィンドウ4でリンクを収集。",
    "في جميع النوافذ، اجمع المقالات ثم في النافذة 4، اجمع الروابط",
  ])
    assert.deepEqual(parseWorkflow(line, scope), expected, line);
  for (const line of [
    "Alle Fenster, Artikel sammeln, dann nicht fortfahren",
    "In allen Fenstern, Artikel sammeln, dann Fenster 3, Links sammeln",
    "En todas las ventanas, recopila artículos luego click Next",
    "Ventana 4, recopila artículos luego luego recopila enlaces",
    "Во всех окнах, собери статьи и затем не собирай ссылки.",
    "모든 창에서 기사 수집 그 다음 잘못된 명령",
    "Recopila artículos luego ",
    "リンクを収集、次に",
    Array(9).fill("Scorri in basso").join(" poi "),
    "Scroll down then " + Array(8).fill("Scorri in basso").join(" poi "),
  ])
    assert.throws(() => parseWorkflow(line, scope), line);
  const literal = "type à Paris puis demain into Search";
  assert.deepEqual(parseWorkflow(literal, scope)[0].action, {
    kind: "fill",
    label: "Search",
    text: "à Paris puis demain",
  });
});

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
