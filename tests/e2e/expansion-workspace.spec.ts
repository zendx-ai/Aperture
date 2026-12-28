import { testOrigin } from "./endpoint";
import { expect, test, type Page } from "@playwright/test";
import { api, clickSessionControl } from "./api";
import { newTaskConfig } from "../../src/ui/task.editor";
import type { Command, CommandResult } from "../../src/shared/types";

async function connected(page: Page) {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
}

test("saved profiles have no mode and a kept Quick session survives Stop", async ({ page }) => {
  await connected(page);
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await expect(page.getByLabel("Profile mode")).toHaveCount(0);
  await page.getByRole("button", { name: "Close profile editor" }).click();
  await page.getByRole("button", { name: "Quick session", exact: true }).click();
  await expect(page.getByText("Stopping deletes this Quick session’s browser data.")).toBeVisible({
    timeout: 30_000,
  });
  await page.getByRole("button", { name: "Save as profile", exact: true }).click();
  const name = `Kept Quick ${Date.now()}`;
  await page.getByLabel("Saved profile name", { exact: true }).fill(name);
  await page.getByRole("button", { name: "Save profile", exact: true }).click();
  const profile = (await api(page.request).state()).profiles.find((item) => item.name === name);
  expect(profile?.disposable).not.toBe(true);
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await expect
    .poll(async () =>
      (await api(page.request).state()).profiles.some((item) => item.id === profile?.id),
    )
    .toBe(true);
  await expect(
    page.getByRole("button", { name: "Start session", exact: true }).first(),
  ).toBeVisible();
});

test("a pending session start leaves other profiles editable and closing a save keeps its result", async ({
  page,
}) => {
  await connected(page);
  const service = api(page.request);
  const first = (
    await service.command({ type: "profile.create", input: { name: `Starting ${Date.now()}` } })
  ).profile!;
  const second = (
    await service.command({ type: "profile.create", input: { name: `Editable ${Date.now()}` } })
  ).profile!;
  await page.reload();
  let releaseStart: () => void = () => {};
  const startGate = new Promise<void>((resolve) => {
    releaseStart = resolve;
  });
  let releaseSave: () => void = () => {};
  const saveGate = new Promise<void>((resolve) => {
    releaseSave = resolve;
  });
  await page.route("**/api/command", async (route) => {
    const command: Command = route.request().postDataJSON();
    if (command.type === "session.start" && command.profileId === first.id) {
      await startGate;
      return route.continue({ postData: JSON.stringify({ ...command, display: "headless" }) });
    }
    if (command.type === "profile.update" && command.profileId === second.id) await saveGate;
    return route.continue();
  });
  try {
    await page.getByRole("button", { name: `Start ${first.name}`, exact: true }).click();
    await expect(page.getByRole("button", { name: "Starting browser…" }).first()).toBeDisabled();
    await page.locator(".profile-select").filter({ hasText: second.name }).click();
    await page.getByRole("button", { name: "Edit selected profile" }).click();
    await page.getByRole("button", { name: "Close profile editor" }).click();
    await expect(page.getByRole("dialog", { name: "Edit profile" })).not.toBeVisible();
    await page.getByRole("button", { name: "Edit selected profile" }).click();
    const updatedName = `${second.name} saved`;
    await page.getByLabel("Profile name", { exact: true }).fill(updatedName);
    await page.getByRole("button", { name: "Save profile", exact: true }).click();
    await expect(page.getByRole("button", { name: "Close profile editor" })).toBeEnabled();
    await page.getByRole("button", { name: "Close profile editor" }).click();
    releaseSave();
    await expect
      .poll(
        async () => (await service.state()).profiles.find((item) => item.id === second.id)?.name,
      )
      .toBe(updatedName);
  } finally {
    releaseSave();
    releaseStart();
    // A real headless launch takes about 3.5 s here; allow the suite's usual 30 s.
    await expect
      .poll(
        async () =>
          (await service.state()).sessions.find((item) => item.profileId === first.id)?.status,
        { timeout: 30_000 },
      )
      .toBe("running");
    const session = (await service.state()).sessions.find((item) => item.profileId === first.id)!;
    await service.command({ type: "session.stop", sessionId: session.id });
  }
});

test("deleting the selected profile selects a retained identity", async ({ page }) => {
  await connected(page);
  const service = api(page.request);
  const keep = (
    await service.command({ type: "profile.create", input: { name: `Retained ${Date.now()}` } })
  ).profile!;
  const remove = (
    await service.command({ type: "profile.create", input: { name: `Delete ${Date.now()}` } })
  ).profile!;
  await page.reload();
  await page.locator(".profile-select").filter({ hasText: remove.name }).click();
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Move to Trash", exact: true })
    .click();
  await expect(page.locator(".desk-identity h2")).not.toHaveText(remove.name);
  await expect(page.getByRole("button", { name: "Create your first profile" })).toHaveCount(0);
  await expect(page.locator(".profile-select").filter({ hasText: keep.name })).toBeVisible();
  const selectedName = await page.locator(".desk-identity h2").innerText();
  expect(
    (await service.state()).profiles.some((item) => item.name === selectedName && !item.trashedAt),
  ).toBe(true);
});

test("the Browser banner resumes its owning Run with a note and Tasks retains selection", async ({
  page,
}) => {
  await connected(page);
  const service = api(page.request);
  const profile = (
    await service.command({ type: "profile.create", input: { name: `Attention ${Date.now()}` } })
  ).profile!;
  const defaults = (await service.command({ type: "task.defaults" })).taskDefaults!;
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
      input: { name: `Attention task ${Date.now()}`, config },
      requestId: crypto.randomUUID(),
    })
  ).task!;
  const run = (
    await service.command({ type: "run.start", taskId: task.id, requestId: crypto.randomUUID() })
  ).run!;
  await expect
    .poll(async () => (await service.command({ type: "run.get", runId: run.id })).run?.status, {
      timeout: 30_000,
    })
    .toBe("waiting-human");
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await page.locator(".task-list button").filter({ hasText: task.name }).click();
  await page.getByLabel("Run history").selectOption(run.id);
  await page.getByRole("button", { name: "Open browser", exact: true }).click();
  await expect(
    page.locator(".attention-banner").getByRole("button", { name: "Take control", exact: true }),
  ).toBeVisible();
  await page.getByLabel("Run recovery note", { exact: true }).fill("Reviewed the login obstacle.");
  const resumed = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/command") &&
      response.request().postDataJSON()?.type === "run.resume",
  );
  await page
    .locator(".attention-banner")
    .getByRole("button", { name: "Resume run", exact: true })
    .click();
  const response = await resumed;
  expect(response.ok(), await response.text()).toBe(true);
  const resumedResult: CommandResult = await response.json();
  expect(resumedResult.data.run?.attention?.note).toBe("Reviewed the login obstacle.");
  expect(resumedResult.data.run?.epoch).toBeGreaterThan(run.epoch);
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await expect(page.getByLabel("Run history")).toHaveValue(run.id);
  await service.command({ type: "run.cancel", runId: run.id, requestId: crypto.randomUUID() });
});

test("stopping an unsaved Quick session clears the removed identity", async ({ page }) => {
  await connected(page);
  const service = api(page.request);
  const retained = (
    await service.command({
      type: "profile.create",
      input: { name: `Quick fallback ${Date.now()}` },
    })
  ).profile!;
  await clickSessionControl(
    page,
    page.getByRole("button", { name: "Quick session", exact: true }),
    "session.quick",
  );
  await expect(page.getByRole("button", { name: "Save as profile", exact: true })).toBeVisible();
  await clickSessionControl(
    page,
    page.getByRole("button", { name: "Stop", exact: true }),
    "session.stop",
  );
  await expect(page.getByRole("button", { name: "Save as profile", exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Create your first profile" })).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Start session", exact: true }).first(),
  ).toBeVisible();
  const selected = await page.locator(".desk-identity h2").innerText();
  expect(
    (await service.state()).profiles.some((item) => !item.trashedAt && item.name === selected),
  ).toBe(true);
  await expect(page.locator(".profile-select").filter({ hasText: retained.name })).toBeVisible();
});
