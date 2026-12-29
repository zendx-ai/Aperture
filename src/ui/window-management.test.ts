import test from "node:test";
import assert from "node:assert/strict";
import type { WorkspaceState, Profile, Proxy } from "../shared/types.ts";
import { managementIntent, reviewManagement, matchName } from "./window-management.ts";

const profile = {
  id: "p",
  name: "Research",
  engine: "chromium",
  updatedAt: "before",
  proxyId: null,
  startUrl: "about:blank",
} as Profile;
const gateway = {
  id: "px",
  name: "Office",
  scheme: "http",
  host: "edge.invalid",
  port: 81,
  revision: 4,
} as Proxy;
function state(p = profile) {
  return {
    profiles: [p],
    proxies: [gateway],
    sessions: [],
    tasks: [],
    proxyCount: 1,
    settings: { maxSessions: 3 },
  } as unknown as WorkspaceState;
}
const signal = new AbortController().signal;
const noReads = async () => {
  throw new Error("Unexpected read");
};

test("named profiles and connections require explicit intent and exact unique names", () => {
  assert.equal(managementIntent("window 1, collect articles"), null);
  assert.deepEqual(managementIntent("Start profile Research"), {
    kind: "launch",
    profile: "Research",
  });
  assert.deepEqual(
    managementIntent("Assign static proxy office to profile research with IP203.0.113.7"),
    { kind: "assign", proxy: "office", profile: "research", ip: "203.0.113.7" },
  );
  assert.deepEqual(managementIntent("運行任務 新聞"), { kind: "task", task: "新聞" });
  assert.deepEqual(managementIntent("Run task Headlines"), { kind: "task", task: "Headlines" });
  assert.deepEqual(managementIntent("Assign dynamic proxy Office to profile Research"), {
    kind: "assign",
    proxy: "Office",
    profile: "Research",
  });
  assert.deepEqual(managementIntent("把动态代理 办公室 分配给配置 研究"), {
    kind: "assign",
    proxy: "办公室",
    profile: "研究",
  });
  assert.deepEqual(
    managementIntent(
      "Assign static proxy Office to profile Research with IP 203 dot 0 dot 113 dot 7.",
    ),
    { kind: "assign", proxy: "Office", profile: "Research", ip: "203.0.113.7" },
  );
  assert.deepEqual(
    managementIntent("Assign static proxy Office to profile Research with IP 2001:db8::7"),
    { kind: "assign", proxy: "Office", profile: "Research", ip: "2001:db8::7" },
  );
  for (const s of [
    "Assign static proxy Office to profile Research",
    "Assign static proxy Office to profile Research with IP example.test",
    "Assign dynamic proxy Office to profile Research with IP 1.2.3.4",
    "Assign static proxy Office to profile Research with IP 010.2.3.4",
    "Assign dynamic proxy u:pass@host to profile Research",
  ])
    assert.throws(() => managementIntent(s), s);
  assert.equal(matchName([profile], "research.", "voice", "profile").id, "p");
  assert.throws(
    () =>
      matchName(
        [profile, { ...profile, id: "b", name: "Research." }],
        "Research.",
        "voice",
        "profile",
      ),
    /More than one/,
  );
  assert.throws(() => matchName([profile], "Re", "voice", "profile"), /No saved/);
});
test("approval captures endpoint revision and never disables a required IP or edits running profiles", async () => {
  const intent = managementIntent(
    "Assign static proxy Office to profile Research with IP 203.0.113.7",
  )!;
  const plan = await reviewManagement(intent, state(), "typed", signal, noReads);
  assert.deepEqual(plan.command, {
    type: "profile.update",
    profileId: "p",
    expectedProfile: { id: "p", updatedAt: "before" },
    input: {
      proxyId: "px",
      expectedProxyIp: "203.0.113.7",
      proxyGuard: { selectedId: "px", revision: 4 },
    },
  });
  assert.match(plan.details.join(" "), /edge\.invalid:81/);
  const fixed = state({ ...profile, proxyId: gateway.id, expectedProxyIp: "203.0.113.7" });
  await assert.rejects(
    reviewManagement(
      managementIntent("Assign dynamic proxy Office to profile Research")!,
      fixed,
      "typed",
      signal,
      noReads,
    ),
    /required IP/,
  );
  const start = await reviewManagement(
    managementIntent("Start profile Research")!,
    fixed,
    "voice",
    signal,
    noReads,
  );
  assert.deepEqual(start.command, {
    type: "session.start",
    profileId: "p",
    display: "headless",
    expectedProfile: { id: "p", updatedAt: "before", proxyId: "px", proxyRevision: 4 },
  });
  const busy = state();
  busy.sessions = [{ profileId: "p", status: "running" }] as WorkspaceState["sessions"];
  await assert.rejects(reviewManagement(intent, busy, "typed", signal, noReads), /Stop/);
});
test("paged inventories check names across all pages and fail if results change", async () => {
  const data = { ...state(), proxiesTruncated: true, proxyCount: 2 };
  const intent = managementIntent("Assign dynamic proxy Office to profile Research")!;
  const results = [
    { items: [gateway], nextCursor: "more", total: 2 },
    { items: [{ ...gateway, id: "duplicate" }], nextCursor: "", total: 2 },
  ];
  await assert.rejects(
    reviewManagement(intent, data, "voice", signal, async () => ({
      data: { proxies: results.shift()! },
    })),
    /More than one/,
  );
  await assert.rejects(
    reviewManagement(intent, data, "voice", signal, async () => ({
      data: { proxies: { items: [gateway], total: 1, nextCursor: "" } },
    })),
    /changed/,
  );
});

test("localized examples preserve the exact profile, task, connection and IP across the 16 named languages", async () => {
  const { managementExamples } = await import("./voice-templates.ts");
  for (const language of [
    "en",
    "zh-CN",
    "es",
    "fr",
    "de",
    "pt-BR",
    "ar",
    "hi",
    "ja",
    "ko",
    "ru",
    "it",
    "nl",
    "pl",
    "tr",
    "uk",
  ]) {
    const examples = managementExamples(language);
    const values = examples.map((line) => managementIntent(line));
    assert.deepEqual(
      values,
      [
        { kind: "launch", profile: "Research" },
        { kind: "task", task: "Headlines" },
        { kind: "assign", proxy: "Office", profile: "Research" },
        { kind: "assign", proxy: "Office", profile: "Research", ip: "203.0.113.7" },
      ],
      language,
    );
  }
});

test("saved resources use only active candidates and incomplete assignments name the missing choice", async () => {
  const archived = { ...profile, id: "old", trashedAt: "yesterday" };
  const data = {
    ...state(),
    profiles: [archived, profile],
    settings: { ...state().settings, maxSessions: 3 },
  };
  const start = await reviewManagement(
    managementIntent("Start the profile Research")!,
    data,
    "voice",
    signal,
    noReads,
  );
  assert.equal(start.command.expectedProfile.id, profile.id);
  const fixed = managementIntent(
    "Assign the static proxy Office to the profile Research with IP 203.0.113.7",
  );
  assert.equal(fixed?.kind, "assign");
  for (const line of [
    "Assign proxy Office to profile Research",
    "Asigna el proxy estático Office al perfil Research",
  ])
    assert.throws(() => managementIntent(line), /static|IP/i);
  assert.throws(() => managementIntent("Start profile Research then collect links"), /separate/i);
  await assert.rejects(
    reviewManagement(
      { kind: "launch", profile: "Research" },
      {
        ...data,
        settings: { ...data.settings, maxSessions: 1 },
        sessions: [{ status: "running", profileId: "other" }] as WorkspaceState["sessions"],
      },
      "typed",
      signal,
      noReads,
    ),
    /capacity/i,
  );
  await assert.rejects(
    reviewManagement(
      { kind: "launch", profile: "Research" },
      {
        ...data,
        capacity: { unavailable: true, max: -1, active: 0, reserved: 0, available: 0, holders: [] },
      },
      "typed",
      signal,
      noReads,
    ),
    /Review the session limit in Settings/,
  );
});

test("unlimited session capacity does not reject a launch", async () => {
  const data = {
    ...state(),
    settings: { ...state().settings, maxSessions: 0 },
    capacity: { unlimited: true, max: 0, active: 0, reserved: 0, available: 0, holders: [] },
  } as WorkspaceState;
  const launch = await reviewManagement(
    { kind: "launch", profile: "Research" },
    data,
    "typed",
    signal,
    noReads,
  );
  assert.equal(launch.command.type, "session.start");
});

test("reviewed tasks describe effective query, uploads, saved input, pagination and detail collection without values", async () => {
  const summary = { id: "active", name: "Orders", profileId: "p", revision: 4, archived: false };
  const data = {
    ...state(),
    tasks: [{ ...summary, id: "old", archived: true }, summary],
    taskCount: 2,
  } as WorkspaceState;
  const task = {
    ...summary,
    config: {
      profileId: "p",
      parameters: { chosen: "east", access: "sensitive-token" },
      source: {
        url: "https://portal.invalid/news?region=west",
        queryBindings: { region: "chosen", api_key: "access" },
        bindings: [
          { value: { kind: "file", sizeBytes: 5234, fileId: "private-id" } },
          { value: { kind: "text", text: "private-draft" } },
        ],
        applyFilter: { selector: "button" },
      },
      allowedOrigins: ["https://portal.invalid"],
      collection: {
        fields: [{ name: "date" }],
        next: { kind: "next-button" },
        detail: { fields: [{ name: "city" }] },
      },
      limits: {
        maxRecords: 80,
        maxPages: 2,
        maxDetails: 14,
        activeSeconds: 120,
        authorizationSeconds: 900,
      },
    },
  };
  const plan = await reviewManagement(
    { kind: "task", task: "Orders" },
    data,
    "typed",
    signal,
    async () => ({ data: { task: task as unknown as import("../shared/task.types.ts").Task } }),
  );
  const info = plan.details.join(" ");
  assert.match(info, /region=east/);
  assert.match(info, /upload/i);
  assert.match(info, /saved text/i);
  assert.match(info, /city/);
  assert.match(info, /14 detail/);
  assert.doesNotMatch(info, /west|sensitive-token|private-id|private-draft/);
});

test("a literal IP is enough to identify a fixed assignment, but an omitted policy is ambiguous", () => {
  assert.deepEqual(
    managementIntent("Assign proxy Office to profile Research with IP 203.0.113.7"),
    { kind: "assign", profile: "Research", proxy: "Office", ip: "203.0.113.7" },
  );
  assert.throws(
    () => managementIntent("Assign proxy Office to profile Research"),
    /static|dynamic/,
  );
});

test("an HTTP host starting with a management term remains a browser instruction", () => {
  for (const host of [
    "static.example.org",
    "profile.news",
    "task.example.org",
    "proxy.example.net",
  ])
    assert.equal(managementIntent("Open " + host + " then collect articles"), null);
});

test("spoken website addresses beginning with profile reach browser navigation", async () => {
  const { parseWorkflow } = await import("./window-workflow.ts");
  for (const host of [
    "profile.example.org",
    "profile dot example dot org",
    "task dot example dot org",
    "static dot example dot org",
  ]) {
    const request = "Open " + host + " then collect articles";
    assert.equal(managementIntent(request), null);
    assert.equal(managementIntent("Open " + host), null);
    assert.equal(parseWorkflow(request, { selected: 1, numbers: [1] })[0].action.kind, "navigate");
  }
  assert.deepEqual(managementIntent("Open profile Example"), {
    kind: "launch",
    profile: "Example",
  });
  for (const profile of ["Dot Com Research", "Dot Corporation News", "Dot C", "Dot 101"]) {
    assert.deepEqual(managementIntent("Open profile " + profile), { kind: "launch", profile });
    assert.throws(
      () => managementIntent("Open profile " + profile + " then collect links"),
      /separate/,
    );
  }
  for (const tail of [
    " and then collect links",
    "; collect links",
    " in window two",
    " slash docs",
  ]) {
    const request = "Open profile dot example dot org" + tail;
    assert.equal(managementIntent(request), null);
    assert.equal(
      parseWorkflow(request, { selected: 1, numbers: [1, 2] })[0].action.kind,
      "navigate",
    );
  }
});
