import { expect, test } from "@playwright/test";
import { api } from "./api";
import type { Command } from "../../src/shared/types";

test("a collection link offers Start and opens in its saved profile", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const service = api(page.request);
  const origin = new URL(page.url()).origin;
  const profile = (
    await service.command({
      type: "profile.create",
      input: { name: `Record link ${Date.now()}`, startUrl: `${origin}/lab` },
    })
  ).profile!;
  const session = (
    await service.command({ type: "session.start", profileId: profile.id, display: "headless" })
  ).session!;
  const collection = (
    await service.command({
      type: "session.extract",
      sessionId: session.id,
      input: { name: `Open record ${Date.now()}`, selector: "article" },
    })
  ).collection!;
  await service.command({ type: "session.stop", sessionId: session.id });
  const attempts: Extract<Command, { type: "profile.open" }>[] = [];
  let externalHandoffs = 0;
  let popups = 0;
  page.on("popup", () => popups++);
  page.on("request", (request) => {
    if (request.url().endsWith("/api/open-external")) externalHandoffs++;
  });
  await page.route("**/api/command", async (route) => {
    const command: Command = route.request().postDataJSON();
    if (command.type === "profile.open") attempts.push(command);
    if (command.type === "session.start" && command.profileId === profile.id)
      return route.continue({ postData: JSON.stringify({ ...command, display: "headless" }) });
    return route.continue();
  });
  try {
    await page.reload();
    await page.getByRole("button", { name: "Collections", exact: true }).click();
    await page.getByRole("button", { name: new RegExp(collection.name) }).click();
    const row = page.locator(".records-table tbody tr").first();
    await row.getByRole("button", { name: "Open in profile", exact: true }).first().click();
    await expect(row.getByText("This profile is stopped.")).toBeVisible();
    await expect(row.getByRole("button", { name: "Copy link", exact: true }).first()).toBeVisible();
    const launched = page.waitForResponse((response) => {
      if (!response.url().endsWith("/api/command")) return false;
      const command: Command = response.request().postDataJSON();
      return command.type === "session.start" && command.profileId === profile.id;
    });
    await row.getByRole("button", { name: "Start", exact: true }).click();
    await expect(
      row.getByRole("button", { name: "Starting browser…", exact: true }),
    ).toBeDisabled();
    expect((await launched).ok()).toBeTruthy();
    await expect(row.getByText("Link opened in this profile.")).toBeVisible();
    expect(attempts).toHaveLength(2);
    expect(attempts[1].requestId).not.toBe(attempts[0].requestId);
    expect(attempts[1].url).toBe(attempts[0].url);
    const running = (await service.state()).sessions.find(
      (item) => item.profileId === profile.id && item.status === "running",
    );
    expect(running?.pages.some((item) => item.url === attempts[1].url)).toBe(true);
    expect(running?.pages).toHaveLength(2);
    expect(popups).toBe(0);
    expect(externalHandoffs).toBe(0);
  } finally {
    await page.unroute("**/api/command");
    for (const item of (await service.state()).sessions)
      if (item.profileId === profile.id && item.status === "running")
        await service.command({ type: "session.stop", sessionId: item.id });
    await service.command({ type: "collection.delete", collectionId: collection.id });
    await service.command({ type: "profile.delete", profileId: profile.id });
  }
});
