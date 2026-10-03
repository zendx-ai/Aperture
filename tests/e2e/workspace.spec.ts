import { expect, test } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import type { Command, CommandResult } from "../../src/shared/types";

test("an operator creates a profile, collects real records, exports them and saves a restore point", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await mkdir(".impeccable/review", { recursive: true });
  await page.screenshot({ path: ".impeccable/review/desktop-empty.png", fullPage: true });
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.getByLabel("Profile name", { exact: true }).fill("Research workspace");
  await page.getByLabel("Start page", { exact: true }).fill("http://127.0.0.1:4320/lab");
  await page.getByLabel("Input pacing", { exact: true }).selectOption("instant");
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
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Start session", exact: true }).first(),
  ).toBeVisible();
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Practice reading list", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".records-table tbody tr")).toHaveCount(5);
  await page.locator(".export-menu summary").click();
  const downloadPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "JSON", exact: true }).click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toMatch(/\.json$/);
  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: "Collections", exact: true }).click();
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
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  async function command(value: Command) {
    const response = await page.request.post("/api/command", { data: value });
    expect(response.ok(), await response.text()).toBeTruthy();
    return ((await response.json()) as CommandResult).data;
  }
  const uniqueTitle = `Restart confirmation ${Date.now()}`;
  const { profile } = await command({
    type: "profile.create",
    input: {
      name: "Restart verification",
      engine: "chromium",
      mode: "persistent",
      startUrl: "http://127.0.0.1:4320/lab",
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
    action: { type: "fill", selector: "#fault-mode", text: "uncertain" },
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
    action: { type: "navigate", url: "http://127.0.0.1:4320/lab/posts" },
  });
  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: /^Restart verification/ }).click();
  await page.getByRole("tab", { name: "Write", exact: true }).click();
  await expect(page.getByRole("button", { name: "Verify outcome", exact: true })).toBeEnabled();
  await page.getByRole("button", { name: "Activity", exact: true }).click();
  const operation = page.locator(".review-row").filter({ hasText: "Reconcile restarted session" });
  await expect(
    operation.getByRole("button", { name: "Verify outcome", exact: true }),
  ).toBeEnabled();
  await operation.getByRole("button", { name: "Verify outcome", exact: true }).click();
  await expect(operation.getByText("confirmed", { exact: true })).toBeVisible();
  await command({ type: "session.stop", sessionId: restarted.session!.id });
});
