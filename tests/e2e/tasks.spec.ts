import { api } from "./api";
import { expect, test } from "@playwright/test";
import type { Command } from "../../src/shared/types";
import { newTaskConfig } from "../../src/ui/task.editor";

test("practice task runs real pagination, preserves exact values, accepts and compares a repeat", async ({
  page,
}) => {
  test.setTimeout(180_000);
  page.setDefaultTimeout(15_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command } = api(page.request);
  const expectCompleted = async () => {
    await page.waitForFunction(
      () => {
        const status = document.querySelector(".run-status")?.textContent;
        return (
          status &&
          ["completed", "waiting human", "failed", "cancelled", "uncertain"].includes(status)
        );
      },
      undefined,
      { timeout: 120_000 },
    );
    await expect(
      page.locator(".run-status"),
      await page.locator(".task-run").innerText(),
    ).toHaveText("completed");
  };
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await page.getByRole("button", { name: "Set up practice task" }).click();
  // A running task sends frequent progress events. Its views only need their own data.
  const unnecessaryReads = new Set<string>();
  page.on("request", (request) => {
    if (!request.url().endsWith("/api/command") || request.method() !== "POST") return;
    const value = request.postDataJSON() as Command;
    if (
      value.type === "task.defaults" ||
      (!value.omitState &&
        [
          "task.list",
          "task.get",
          "run.list",
          "run.get",
          "run.records",
          "run.events",
          "run.compare",
        ].includes(value.type))
    ) {
      unnecessaryReads.add(value.type);
    }
  });
  await page.getByLabel("Task name", { exact: true }).fill(`Collection practice ${Date.now()}`);
  const identityField = page.locator(".task-field").first();
  await identityField.getByRole("combobox", { name: "Read", exact: true }).selectOption("text");
  await page.getByRole("button", { name: "Save task", exact: true }).click();
  await expect(page.getByRole("button", { name: "Run task", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await identityField
    .getByRole("combobox", { name: "Read", exact: true })
    .selectOption("attribute");
  await identityField.getByLabel("Attribute", { exact: true }).fill("data-id");
  await expect(
    identityField.getByRole("combobox", { name: "Value type", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Save task", exact: true }).click();

  // Lose the response after the real server commits the request. Retrying from
  // the UI must reuse the request ID and select the same durable Run.
  const requestIds: string[] = [];
  let loseResponse = true;
  await page.route("**/api/command", async (route) => {
    const value = route.request().postDataJSON() as Command;
    if (value.type !== "run.start") return route.continue();
    requestIds.push(value.requestId);
    const response = await route.fetch();
    if (loseResponse) {
      loseResponse = false;
      return route.abort("failed");
    }
    await route.fulfill({ response });
  });
  await page.getByRole("button", { name: "Run task", exact: true }).click();
  await expect(page.locator(".task-detail .form-error")).toBeVisible();
  await page.getByRole("button", { name: "Run task", exact: true }).click();
  await expectCompleted();
  expect(requestIds).toHaveLength(2);
  expect(requestIds[0]).toBe(requestIds[1]);
  await page.unroute("**/api/command");
  await expect(page.locator(".run-table tbody tr")).toHaveCount(5);
  await expect(page.locator(".run-table").getByText("0007.50", { exact: true })).toBeVisible();
  await expect(
    page.locator(".run-table").getByText("Desk lamp · 台灯", { exact: true }),
  ).toBeVisible();
  await expect(page.locator(".task-run").getByText(/complete within scope/)).toBeVisible();
  const runId = await page.locator(".task-run-picker select").inputValue();
  const before = await command({ type: "run.get", runId });
  expect(before.run!.progress.pages).toBe(3);
  const rows = await command({ type: "run.records", runId, input: { limit: 2 } });
  expect(rows.records!.items).toHaveLength(2);
  const next = await command({
    type: "run.records",
    runId,
    input: { limit: 2, cursor: rows.records!.nextCursor },
  });
  expect(next.records!.items[0].id).not.toBe(rows.records!.items[0].id);
  await page.getByRole("button", { name: "Accept as baseline" }).click();
  await expect(page.getByText(/^Accepted /)).toBeVisible();
  const exported = await command({
    type: "run.export",
    runId,
    format: "json",
    requestId: crypto.randomUUID(),
  });
  const download = await page.request.get(`/api/artifacts/${exported.artifact!.id}/file`);
  expect(download.ok()).toBeTruthy();
  const content = await download.text();
  expect(content).toContain("0007.50");
  expect(content).toContain("台灯");
  await page.getByRole("button", { name: "Repeat original configuration" }).click();
  await expect.poll(() => page.locator(".task-run-picker select").inputValue()).not.toBe(runId);
  await expectCompleted();
  await page.getByRole("tab", { name: "Compare with baseline" }).click();
  await expect(page.locator(".run-changes")).toContainText("Desk lamp · 台灯");
  await expect(page.locator(".run-changes")).toContainText("0007.50");
  await expect(page.locator(".task-run-picker option").filter({ hasText: /Baseline/ })).toHaveCount(
    1,
  );
  await expect(page.locator(".run-changes li")).toHaveCount(5);
  await expect(page.locator(".run-changes").getByText("unchanged", { exact: true })).toHaveCount(5);
  await page.getByRole("button", { name: "Accept as baseline" }).click();
  await expect(page.getByText("Accepted as the current baseline.")).toBeVisible();
  await page.getByRole("combobox", { name: "Run history", exact: true }).selectOption(runId);
  await page.getByRole("button", { name: "Accept as baseline" }).click();
  await expect(page.getByText("Accepted as the current baseline.")).toBeVisible();
  await page.getByRole("tab", { name: "Records", exact: true }).click();
  await page.getByRole("tab", { name: "Records", exact: true }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("tab", { name: "Activity", exact: true })).toBeFocused();
  await expect(page.getByRole("tab", { name: "Activity", exact: true })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await page.keyboard.press("Home");
  await expect(page.getByRole("tab", { name: "Records", exact: true })).toBeFocused();
  await expect(page.locator(".run-table tbody tr")).toHaveCount(5);
  await page.locator(".task-detail").evaluate((element) => {
    element.scrollTop = 0;
  });
  await page.screenshot({ path: ".data/production-validation/tasks-desktop.png" });
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
  ).toBeTruthy();
  await page.screenshot({ path: ".data/production-validation/tasks-narrow.png" });
  await page.locator(".run-table-scroll").scrollIntoViewIfNeeded();
  await page.screenshot({ path: ".data/production-validation/tasks-narrow-records.png" });
  await page.getByRole("button", { name: "All tasks", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Saved tasks" })).toBeVisible();
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.getByRole("button", { name: "Artifacts", exact: true }).click();
  await page.getByRole("combobox", { name: "Artifact type", exact: true }).selectOption("json");
  const exportedRow = page
    .locator(".artifact-table tbody tr")
    .filter({ hasText: exported.artifact!.name });
  await expect(exportedRow).toBeVisible();
  await expect(exportedRow.getByText("Run export", { exact: true })).toBeVisible();
  await expect(exportedRow).toContainText(before.run!.name);
  await page.getByLabel("Search artifacts", { exact: true }).fill(before.run!.name);
  await expect(exportedRow).toBeVisible();
  expect([...unnecessaryReads]).toEqual([]);
});

test("late task mutations stay with their original selection and run-list retry clears its error", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command } = api(page.request);
  const profile = (
    await command({
      type: "profile.create",
      input: { name: `Task race profile ${Date.now()}`, startUrl: "about:blank" },
    })
  ).profile!;
  const defaults = (await command({ type: "task.defaults" })).taskDefaults!;
  const config = newTaskConfig(profile.id, defaults);
  const origin = new URL(page.url()).origin;
  config.source = {
    url: `${origin}/lab/tasks`,
    ready: { selector: "#records", state: "visible" },
  };
  config.allowedOrigins = [origin];
  config.collection = {
    rows: "#records article",
    identity: ["id"],
    next: { kind: "next-link", selector: "a[rel=next]" },
    empty: { selector: "#empty", state: "visible" },
    fields: [
      {
        name: "id",
        type: "string",
        source: { read: "attribute", attribute: "data-id" },
        required: true,
        normalize: "none",
      },
      {
        name: "name",
        type: "string",
        source: { selector: "h2", read: "text" },
        required: true,
        normalize: "none",
      },
    ],
  };
  const first = (
    await command({
      type: "task.save",
      input: { name: `Archive race A ${Date.now()}`, config },
      requestId: crypto.randomUUID(),
    })
  ).task!;
  const second = (
    await command({
      type: "task.save",
      input: { name: `Archive race B ${Date.now()}`, config },
      requestId: crypto.randomUUID(),
    })
  ).task!;

  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await page.getByRole("button", { name: new RegExp(first.name) }).click();
  await expect(page.getByRole("heading", { name: first.name, exact: true })).toBeVisible();

  let releaseArchive!: () => void;
  const archiveGate = new Promise<void>((resolve) => {
    releaseArchive = resolve;
  });
  await page.route("**/api/command", async (route) => {
    const value = route.request().postDataJSON() as Command;
    if (value.type !== "task.archive" || value.taskId !== first.id) return route.continue();
    const response = await route.fetch();
    await archiveGate;
    await route.fulfill({ response });
  });
  await page.getByRole("button", { name: "Archive", exact: true }).click();
  await page.getByRole("button", { name: new RegExp(second.name) }).click();
  await expect(page.getByRole("heading", { name: second.name, exact: true })).toBeVisible();
  // The late archive is pending only for the first task; the second task's Archive stays usable.
  await expect(page.getByRole("button", { name: "Archive", exact: true })).toBeEnabled();
  releaseArchive();
  // The list marks the first task archived only after the late callback has run.
  await expect(
    page
      .locator(".task-list-item")
      .filter({ hasText: first.name })
      .getByText("Archived", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: second.name, exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: first.name, exact: true })).not.toBeVisible();
  await page.unroute("**/api/command");

  let failRunList = true;
  let rejectRunList!: () => void;
  const runListRejected = new Promise<void>((resolve) => {
    rejectRunList = resolve;
  });
  await page.route("**/api/command", async (route) => {
    const value = route.request().postDataJSON() as Command;
    if (value.type === "run.list" && value.input?.taskId === second.id && failRunList) {
      // A late state event can trigger a replacement read. Keep the fixture
      // unavailable until the operator actually sees an error and retries.
      rejectRunList();
      return route.fulfill({
        status: 500,
        contentType: "application/json",
        body: JSON.stringify({ error: { message: "Runs could not be loaded." } }),
      });
    }
    await route.continue();
  });
  await page.getByRole("button", { name: new RegExp(first.name) }).click();
  await expect(page.getByRole("heading", { name: first.name, exact: true })).toBeVisible();
  await page.getByRole("button", { name: new RegExp(second.name) }).click();
  await expect(page.getByRole("heading", { name: second.name, exact: true })).toBeVisible();
  await runListRejected;
  const loadError = page.locator(".task-detail .form-error");
  await expect(loadError).toContainText("Runs could not be loaded.");
  const response = page.waitForResponse((reply) => {
    if (!reply.url().endsWith("/api/command") || !reply.ok()) return false;
    const cmd = reply.request().postDataJSON() as Command;
    return cmd.type === "run.list" && cmd.input?.taskId === second.id;
  });
  failRunList = false;
  await loadError.getByRole("button", { name: "Retry loading", exact: true }).click();
  await response;
  await expect(loadError).not.toBeVisible();
});
