import { testOrigin } from "./endpoint";
import { api } from "./api";
import { expect, test } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { resolve } from "node:path";
import type { CommandResult, WorkspaceState } from "../../src/shared/types";

test("an operator creates a profile, collects real records, exports them and saves a restore point", async ({
  page,
}, testInfo) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await mkdir(".impeccable/review", { recursive: true });
  await page.screenshot({ path: ".impeccable/review/desktop-empty.png", fullPage: true });
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.getByLabel("Profile name", { exact: true }).fill("Research workspace");
  await page.getByLabel("Start page", { exact: true }).fill(`${testOrigin}/lab`);
  await page.getByLabel("Default input pacing", { exact: true }).selectOption("instant");
  await page.getByRole("button", { name: "Create profile", exact: true }).last().click();
  await expect(page.getByRole("dialog")).not.toBeVisible();
  await page.getByRole("button", { name: "Start Research workspace", exact: true }).click();
  await expect(page.getByText("You have control", { exact: true })).toBeVisible({ timeout: 30000 });
  const preview = page.locator(".preview-image");
  await expect(preview).toBeVisible();
  await expect
    .poll(() =>
      preview.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0),
    )
    .toBe(true);
  await page.getByRole("tab", { name: "Collect", exact: true }).click();
  await page.getByLabel("Collection name", { exact: true }).fill("Practice reading list");
  await page
    .getByLabel("Query or research note", { exact: true })
    .fill("Five visible fixture records, including Chinese text");
  await page.getByLabel("Expected count", { exact: true }).fill("5");
  await page.getByRole("button", { name: "Collect records", exact: true }).click();
  await expect(page.getByText("5 saved records", { exact: true })).toBeVisible();
  const liveStateResponse = await page.request.get("/api/state");
  expect(liveStateResponse.ok(), await liveStateResponse.text()).toBeTruthy();
  const liveState = (await liveStateResponse.json()) as WorkspaceState;
  const liveSession = liveState.sessions.find((session) => session.status === "running")!;
  const secondCollectionResponse = await api(page.request).commandResponse({
    type: "session.extract",
    sessionId: liveSession.id,
    input: { name: "Pinned collection", selector: "article" },
  });
  expect(secondCollectionResponse.ok(), await secondCollectionResponse.text()).toBeTruthy();
  const secondCollectionResult = (await secondCollectionResponse.json()) as CommandResult;
  const pinnedCollection = secondCollectionResult.data.collection!;
  const firstCollection = secondCollectionResult.state!.collections.find(
    (collection) => collection.name === "Practice reading list",
  )!;
  await page.getByRole("tab", { name: "Details", exact: true }).click();
  await page.screenshot({ path: ".impeccable/review/desktop.png", fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({ path: ".impeccable/review/mobile.png", fullPage: true });
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1),
  ).toBe(true);
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.getByRole("button", { name: "Capture", exact: true }).click();
  await expect(page.getByText("Screenshot saved to Artifacts.", { exact: true })).toBeVisible();
  const stopStartedAt = Date.now();
  const stoppedResponse = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/command") &&
      response.request().postDataJSON()?.type === "session.stop",
    { timeout: 30_000 },
  );
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(page.getByRole("button", { name: "Stopping browser…", exact: true })).toBeDisabled();
  const stopped = await stoppedResponse;
  expect(stopped.ok(), await stopped.text()).toBeTruthy();
  const stoppedSession = ((await stopped.json()) as CommandResult).data.session!;
  expect(stoppedSession.status).toBe("stopped");
  expect(stoppedSession.cleanupPending).not.toBe(true);
  const connection = await page.request.get("/api/connection");
  const dataDir = ((await connection.json()) as { mcp: { env: { APERTURE_DATA_DIR: string } } }).mcp
    .env.APERTURE_DATA_DIR;
  const processes = execFileSync("ps", ["-axww", "-o", "command="], { encoding: "utf8" });
  expect(
    processes.includes(`--user-data-dir=${resolve(dataDir, "profiles", stoppedSession.profileId)}`),
  ).toBe(false);
  await testInfo.attach("browser-stop", {
    body: JSON.stringify({
      elapsedMs: Date.now() - stopStartedAt,
      status: stoppedSession.status,
      cleanupPending: stoppedSession.cleanupPending ?? false,
      ownedBrowserPresent: false,
    }),
    contentType: "application/json",
  });
  await expect(
    page.getByRole("button", { name: "Start session", exact: true }).first(),
  ).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: pinnedCollection.name, exact: true }),
  ).toBeVisible();
  await expect(page.locator(".records-table tbody tr")).toHaveCount(5);
  const reopenedResponse = await api(page.request).commandResponse({
    type: "session.start",
    profileId: stoppedSession.profileId,
  });
  expect(reopenedResponse.ok(), await reopenedResponse.text()).toBeTruthy();
  const reopened = (await reopenedResponse.json()) as CommandResult;
  const refreshedCollection = await api(page.request).commandResponse({
    type: "session.extract",
    sessionId: reopened.data.session!.id,
    input: { collectionId: firstCollection.id, selector: "article" },
  });
  expect(refreshedCollection.ok(), await refreshedCollection.text()).toBeTruthy();
  const restopped = await api(page.request).commandResponse({
    type: "session.stop",
    sessionId: reopened.data.session!.id,
  });
  expect(restopped.ok(), await restopped.text()).toBeTruthy();
  await expect
    .poll(async () => {
      const state = await api(page.request).state();
      return state.collections.reduce<(typeof state.collections)[number] | undefined>(
        (latest, collection) =>
          !latest || collection.updatedAt > latest.updatedAt ? collection : latest,
        undefined,
      )?.id;
    })
    .toBe(firstCollection.id);
  await expect(
    page.getByRole("heading", { name: pinnedCollection.name, exact: true }),
  ).toBeVisible();
  await page.locator(".export-menu summary").click();
  const downloadPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "JSON", exact: true }).click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toMatch(/\.json$/);
  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await page.getByRole("button", { name: /Practice reading list/ }).click();
  const pollProfileName = `Checkpoint poll ${Date.now()}`;
  await page.route("**/api/command", async (route) => {
    if (route.request().postDataJSON()?.type !== "checkpoint.restore") return route.continue();
    await api(page.request).command({
      type: "profile.create",
      input: { name: pollProfileName },
    });
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await expect(
      page.getByRole("combobox", { name: "Save a checkpoint of", exact: true }),
    ).toContainText(pollProfileName);
    await route.continue();
  });
  await expect(page.locator(".records-table tbody tr")).toHaveCount(5);
  await page.getByRole("button", { name: "Checkpoints", exact: true }).click();
  await page
    .getByRole("combobox", { name: "Save a checkpoint of", exact: true })
    .selectOption({ label: "Research workspace" });
  await page.getByRole("button", { name: "Save checkpoint", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Restore as new profile", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Restore as new profile", exact: true }).click();
  await page.getByLabel("New profile name", { exact: true }).fill("Research restored");
  await page.getByRole("button", { name: "Restore checkpoint", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Research restored", exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("an uncertain operation can be verified through a replacement session in both views", async ({
  page,
}, testInfo) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const { command } = api(page.request, undefined, testInfo);
  const uniqueTitle = `Restart confirmation ${Date.now()}`;
  const { profile } = await command({
    type: "profile.create",
    input: {
      name: "Restart verification",
      engine: "chromium",
      interaction: "natural",
      startUrl: `${testOrigin}/lab`,
    },
  });
  const { session } = await command({ type: "session.start", profileId: profile!.id });
  await command({
    type: "session.act",
    sessionId: session!.id,
    action: { type: "fill", selector: "#post-title", text: uniqueTitle },
  });
  await command({
    type: "session.act",
    sessionId: session!.id,
    action: {
      type: "fill",
      selector: "#post-content",
      text: "A real local practice note for restart verification.",
    },
  });
  await command({
    type: "session.act",
    sessionId: session!.id,
    action: { type: "select", selector: "#fault-mode", values: ["uncertain"] },
  });
  const { proposal } = await command({
    type: "proposal.create",
    sessionId: session!.id,
    title: "Reconcile restarted session",
    action: { type: "click", selector: "#publish" },
    verification: { urlIncludes: "/lab/posts", text: uniqueTitle, timeoutMs: 250 },
  });
  const approved = await command({ type: "proposal.approve", proposalId: proposal!.id });
  expect(approved.proposal?.status).toBe("uncertain");
  await command({ type: "session.stop", sessionId: session!.id });
  const restarted = await command({ type: "session.start", profileId: profile!.id });
  await command({
    type: "session.act",
    sessionId: restarted.session!.id,
    action: { type: "navigate", url: `${testOrigin}/lab/posts` },
  });
  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: /^Restart verification/ }).click();
  await page.getByRole("tab", { name: "Write", exact: true }).click();
  await expect(page.getByRole("button", { name: "Verify outcome", exact: true })).toBeEnabled();
  await page.getByRole("button", { name: "Activity", exact: true }).click();
  await expect(page.getByRole("button", { name: "All activity", exact: true })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  const operation = page.locator(".review-row").filter({ hasText: "Reconcile restarted session" });
  await expect(
    operation.getByRole("button", { name: "Verify outcome", exact: true }),
  ).toBeEnabled();
  await operation.getByRole("button", { name: "Verify outcome", exact: true }).click();
  await expect(operation.getByText("confirmed", { exact: true })).toBeVisible();
  await command({ type: "session.stop", sessionId: restarted.session!.id });
});

test("proxy credentials stay private and settings send conflict-safe patches", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const profileName = `Private proxy ${Date.now()}`;
  const created = await api(page.request).commandResponse({
    type: "profile.create",
    input: {
      name: profileName,
      proxyLine: "http://private-user:private-password@proxy.test:8080",
    },
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const createdBody = (await created.json()) as CommandResult;
  const createdProxy = createdBody.state?.proxies.find(
    (item) => item.id === createdBody.data.profile?.proxyId,
  );
  expect(createdProxy).toMatchObject({ hasUsername: true, hasPassword: true });
  expect(JSON.stringify(createdBody)).not.toContain("private-user");
  expect(JSON.stringify(createdBody)).not.toContain("private-password");

  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const profileRow = page.locator(".profile-row").filter({ hasText: profileName });
  await expect(profileRow).toHaveCount(1);
  await profileRow.click();
  await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
  const proxyDetails = page
    .getByRole("dialog")
    .locator("details")
    .filter({ has: page.locator("summary").filter({ hasText: "Proxy connection" }) });
  await expect(proxyDetails).toHaveAttribute("open", "");
  await expect(page.getByText("A username is saved securely.", { exact: true })).toBeVisible();
  await expect(page.getByText("A password is saved securely.", { exact: true })).toBeVisible();
  await proxyDetails
    .getByRole("combobox", { name: "Proxy credentials", exact: true })
    .selectOption("clear");
  const updatedResponse = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/command") &&
      response.request().postDataJSON()?.type === "profile.update",
  );
  await page.getByRole("button", { name: "Save profile", exact: true }).click();
  const updated = await updatedResponse;
  expect(updated.ok(), await updated.text()).toBeTruthy();
  const updatedBody = (await updated.json()) as CommandResult;
  const updatedProxy = updatedBody.state?.proxies.find(
    (item) => item.id === updatedBody.data.profile?.proxyId,
  );
  expect(updatedProxy).toMatchObject({
    hasUsername: false,
    hasPassword: false,
  });

  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const maxSessions = page.getByLabel("Maximum sessions", { exact: true });
  const currentMax = Number(await maxSessions.inputValue());
  await maxSessions.fill(String(currentMax === 10 ? 9 : currentMax + 1));
  let settingsInput: Record<string, unknown> | undefined;
  await page.route("**/api/command", async (route) => {
    const body = route.request().postDataJSON() as {
      type?: string;
      input?: Record<string, unknown>;
    };
    if (body.type === "settings.update") settingsInput = body.input;
    await route.continue();
  });
  await page.getByRole("button", { name: "Save changes", exact: true }).click();
  await expect
    .poll(() => settingsInput)
    .toEqual({ maxSessions: currentMax === 10 ? 9 : currentMax + 1 });
  await page.unroute("**/api/command");

  const idleTimeout = page.getByLabel("Idle timeout · minutes", { exact: true });
  const currentIdle = Number(await idleTimeout.inputValue());
  const nextIdle = currentIdle === 1440 ? 1439 : currentIdle + 1;
  const externalUpdate = await api(page.request).commandResponse({
    type: "settings.update",
    input: { idleTimeoutMinutes: nextIdle },
  });
  expect(externalUpdate.ok(), await externalUpdate.text()).toBeTruthy();
  await expect.poll(() => idleTimeout.inputValue(), { timeout: 10_000 }).toBe(String(nextIdle));

  await page.getByRole("button", { name: "Add website rule", exact: true }).click();
  await page.getByLabel("Website", { exact: true }).fill(`settings-${Date.now()}.example.com`);
  let ruleInput: Record<string, unknown> | undefined;
  await page.route("**/api/command", async (route) => {
    const body = route.request().postDataJSON() as {
      type?: string;
      input?: Record<string, unknown>;
    };
    if (body.type === "settings.update") ruleInput = body.input;
    await route.continue();
  });
  await page.getByRole("button", { name: "Save website rule", exact: true }).click();
  await expect
    .poll(() => ruleInput)
    .toMatchObject({ expectedInputRules: expect.any(Array), inputRules: expect.any(Array) });
});
