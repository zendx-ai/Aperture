import { testOrigin } from "./endpoint";
import { expect, test } from "@playwright/test";
import { api } from "./api";
import { newTaskConfig } from "../../src/ui/task.editor";
import type { CommandResult } from "../../src/shared/types";

test("Attention lists a waiting Run and session, and resumes the Run with a note", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const service = api(page.request);
  const profile = (
    await service.command({ type: "profile.create", input: { name: `Inbox run ${Date.now()}` } })
  ).profile;
  const defaults = (await service.command({ type: "task.defaults" })).taskDefaults;
  if (!profile || !defaults) throw new Error("Missing Task fixture defaults.");
  const config = newTaskConfig(profile.id, defaults);
  config.source.url = `${testOrigin}/lab/tasks`;
  config.allowedOrigins = [testOrigin];
  config.source.authAttention = { selector: "body", state: "visible" };
  config.collection.rows = "article";
  config.collection.fields = [
    { name: "text", source: { read: "text" }, type: "string", required: true, normalize: "none" },
  ];
  config.collection.identity = ["text"];
  const task = (
    await service.command({
      type: "task.save",
      input: { name: profile.name, config },
      requestId: crypto.randomUUID(),
    })
  ).task;
  if (!task) throw new Error("Missing Task fixture.");
  const run = (
    await service.command({ type: "run.start", taskId: task.id, requestId: crypto.randomUUID() })
  ).run;
  if (!run) throw new Error("Missing Run fixture.");
  let sessionId: string | undefined;
  try {
    await expect
      .poll(async () => (await service.command({ type: "run.get", runId: run.id })).run?.status, {
        timeout: 30_000,
      })
      .toBe("waiting-human");
    const session = (await service.command({ type: "session.quick", display: "headless" })).session;
    if (!session) throw new Error("Missing session fixture.");
    sessionId = session.id;
    await service.command({
      type: "session.attention",
      sessionId: session.id,
      reason: "Check this session separately.",
    });
    await page.getByTitle("Attention", { exact: true }).click();
    const waiting = page.locator(`[data-attention-id="run:${run.id}"]`);
    const separate = page.locator(`[data-attention-id="session:${session.id}"]`);
    await expect(waiting).toBeVisible();
    await expect(separate).toContainText("Check this session separately.");

    const before = (await service.command({ type: "run.get", runId: run.id })).run;
    if (!before?.attention) throw new Error("Missing initial attention fixture.");
    const frozenState = await service.state();
    const frozenInbox: CommandResult = await (
      await service.commandResponse({ type: "attention.list" })
    ).json();
    await page.route("**/api/state", (route) => route.fulfill({ json: frozenState }));
    await page.route("**/api/command", (route) => {
      if (route.request().postDataJSON()?.type === "attention.list")
        return route.fulfill({ json: frozenInbox });
      return route.continue();
    });
    await waiting
      .getByLabel("Run recovery note", { exact: true })
      .fill("Note for the previous obstacle.");
    await service.command({
      type: "run.resume",
      runId: run.id,
      input: {
        expectedEpoch: before.epoch,
        attentionId: before.attention.id,
        note: "Another person reviewed the first obstacle.",
      },
      requestId: crypto.randomUUID(),
    });
    await expect
      .poll(
        async () => {
          const current = (await service.command({ type: "run.get", runId: run.id })).run;
          return (
            current?.status === "waiting-human" && current.attention?.id !== before.attention?.id
          );
        },
        { timeout: 30_000 },
      )
      .toBe(true);
    let staleDispatches = 0;
    const onRequest = (request: import("@playwright/test").Request) => {
      if (request.url().endsWith("/api/command") && request.postDataJSON()?.type === "run.resume")
        staleDispatches++;
    };
    page.on("request", onRequest);
    await waiting.getByRole("button", { name: "Resume run", exact: true }).click();
    await expect(waiting.getByRole("alert")).toContainText("The Run obstacle changed.");
    expect(staleDispatches).toBe(0);
    page.off("request", onRequest);
    await page.unroute("**/api/state");
    await page.unroute("**/api/command");
    await page.reload();
    await page.getByTitle("Attention", { exact: true }).click();
    await expect(waiting).toBeVisible();
    await waiting
      .getByLabel("Run recovery note", { exact: true })
      .fill("Reviewed the login obstacle from the inbox.");
    const responsePromise = page.waitForResponse(
      (r) => r.url().endsWith("/api/command") && r.request().postDataJSON()?.type === "run.resume",
    );
    await waiting.getByRole("button", { name: "Resume run", exact: true }).click();
    const response = await responsePromise;
    expect(response.ok(), await response.text()).toBe(true);
    const result: CommandResult = await response.json();
    expect(result.data.run?.attention?.note).toBe("Reviewed the login obstacle from the inbox.");
    expect(result.data.run?.epoch).toBeGreaterThan(run.epoch);
  } finally {
    await service.command({ type: "run.cancel", runId: run.id, requestId: crypto.randomUUID() });
    if (sessionId) await service.command({ type: "session.stop", sessionId });
    await service.command({
      type: "task.archive",
      taskId: task.id,
      input: { expectedRevision: task.revision, archived: true },
      requestId: crypto.randomUUID(),
    });
    await service.command({ type: "profile.delete", profileId: profile.id });
  }
});

test("reconciling linked uncertainty removes its inbox item and preserves the receipt", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const service = api(page.request);
  const session = (
    await service.command({
      type: "session.quick",
      display: "headless",
      url: `${testOrigin}/lab`,
    })
  ).session;
  if (!session) throw new Error("Missing session fixture.");
  try {
    await service.command({
      type: "session.act",
      sessionId: session.id,
      action: { type: "fill", selector: "#post-title", text: `Inbox uncertainty ${Date.now()}` },
    });
    await service.command({
      type: "session.act",
      sessionId: session.id,
      action: { type: "fill", selector: "#post-content", text: "Synthetic inbox receipt." },
    });
    await service.command({
      type: "session.act",
      sessionId: session.id,
      action: { type: "select", selector: "#fault-mode", values: ["uncertain"] },
    });
    const proposal = (
      await service.command({
        type: "proposal.create",
        sessionId: session.id,
        title: "Check inbox receipt",
        action: { type: "click", selector: "#publish" },
        verification: { urlIncludes: "/lab/posts", timeoutMs: 100 },
        requestId: crypto.randomUUID(),
      })
    ).proposal;
    if (!proposal) throw new Error("Missing proposal fixture.");
    await service.command({ type: "proposal.approve", proposalId: proposal.id });
    await page.getByTitle("Attention", { exact: true }).click();
    const item = page.locator(`[data-attention-id="proposal:${proposal.id}"]`);
    await expect(item).toBeVisible();
    await expect(page.locator(`[data-attention-id="operation:${proposal.id}"]`)).toHaveCount(0);
    await item
      .getByLabel("Reconciliation reason", { exact: true })
      .fill("Inspected the synthetic receipt manually.");
    await item.getByLabel("Observed outcome", { exact: true }).selectOption("partial");
    await item.getByRole("button", { name: "Reconcile", exact: true }).click();
    await expect(item).toHaveCount(0);
    await expect(page.getByRole("region", { name: "Human reconciliations" })).toContainText(
      "Inspected the synthetic receipt manually.",
    );
    const state = await service.state();
    expect(state.proposals.find((p) => p.id === proposal.id)?.status).toBe("uncertain");
    expect(state.operations.find((op) => op.id === proposal.id)?.status).toBe("uncertain");
  } finally {
    await service.command({ type: "session.stop", sessionId: session.id });
  }
});

test("uncertain evaluations reconcile the displayed group snapshot", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const service = api(page.request);
  const session = (
    await service.command({
      type: "session.quick",
      display: "headless",
      url: `${testOrigin}/lab`,
    })
  ).session;
  if (!session) throw new Error("Missing session fixture.");
  try {
    for (let i = 0; i < 2; i++) {
      const response = await service.commandResponse({
        type: "session.evaluate",
        sessionId: session.id,
        expression: `(()=>{throw new Error('group-${i}')})()`,
        requestId: crypto.randomUUID(),
      });
      expect(response.ok()).toBe(false);
    }
    await page.getByTitle("Attention", { exact: true }).click();
    const group = page.locator(`[data-attention-id="evaluations:${session.id}"]`);
    await expect(group).toBeVisible();
    await expect(group.getByText("2 uncertain evaluations", { exact: true })).toBeVisible();
    await group
      .getByLabel("Reconciliation reason", { exact: true })
      .fill("Inspected the two evaluation effects.");
    const request = page.waitForRequest(
      (r) => r.url().endsWith("/api/command") && r.postDataJSON()?.type === "outcome.reconcile",
    );
    await group.getByRole("button", { name: "Reconcile", exact: true }).click();
    const command = (await request).postDataJSON();
    expect(command.kind).toBe("evaluations");
    expect(command.sessionId).toBe(session.id);
    expect(command.members).toHaveLength(2);
    await expect(group).toHaveCount(0);
    const state = await service.state();
    expect(
      state.reconciliations.filter((r) =>
        command.members.some((m: { id: string }) => m.id === r.targetId),
      ),
    ).toHaveLength(2);
    expect(
      state.operations
        .filter((op) => command.members.some((m: { id: string }) => m.id === op.id))
        .every((op) => op.status === "uncertain"),
    ).toBe(true);
  } finally {
    await service.command({ type: "session.stop", sessionId: session.id });
  }
});

test("notification focus keeps a later inbox page visible and clears the target", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const state = await api(page.request).state();
  const items = Array.from({ length: 150 }, (_, i) => ({
    id: `operation:focus-${i}`,
    kind: "outcome",
    title: `Focus outcome ${i}`,
    reason: "Inspect",
    createdAt: "2026-10-11T00:00:00Z",
    revision: 1,
    actions: [],
  }));
  await page.route("**/api/state", (route) =>
    route.fulfill({ json: { ...state, attention: { count: 150, items: items.slice(0, 100) } } }),
  );
  let reads = 0;
  await page.route("**/api/command", (route) => {
    const command = route.request().postDataJSON();
    if (command?.type !== "attention.list") return route.continue();
    reads++;
    return route.fulfill({
      json: {
        data: {
          attention: {
            items: command.cursor ? items.slice(100) : items.slice(0, 100),
            total: 150,
            nextCursor: command.cursor ? "" : "second-page",
          },
        },
        state,
      },
    });
  });
  await page.getByTitle("Attention", { exact: true }).click();
  await expect(page.locator('[data-attention-id="operation:focus-0"]')).toBeVisible();
  await page.evaluate(() =>
    window.dispatchEvent(new CustomEvent("aperture:attention", { detail: "operation:focus-140" })),
  );
  const target = page.locator('[data-attention-id="operation:focus-140"]');
  await expect(target).toBeFocused();
  const readAfterFocus = reads;
  await page.waitForTimeout(600);
  await expect(target).toBeVisible();
  expect(reads - readAfterFocus).toBeLessThanOrEqual(2);
  await page.evaluate(() =>
    window.dispatchEvent(new CustomEvent("aperture:attention", { detail: "operation:missing" })),
  );
  await page.waitForTimeout(300);
  await page.evaluate(() =>
    window.dispatchEvent(new CustomEvent("aperture:attention", { detail: "operation:focus-140" })),
  );
  await expect(target).toBeFocused();
});
