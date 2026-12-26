import { expect, test } from "@playwright/test";
import { api } from "./api";
import type { CommandResult } from "../../src/shared/types";

test("collection presets preserve bounds, profile destinations and current-page context", async ({
  page,
}) => {
  page.setDefaultTimeout(15000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const { command } = api(page.request);
  const label = `Collection presets ${Date.now()}`;
  const fixture = "http://127.0.0.1:4320/lab";
  const foreign = (
    await command({ type: "profile.create", input: { name: `${label} other`, startUrl: fixture } })
  ).profile!;
  const foreignSession = (await command({ type: "session.start", profileId: foreign.id })).session!;
  try {
    await command({
      type: "session.extract",
      sessionId: foreignSession.id,
      input: { name: `${label} foreign`, selector: "article" },
    });
  } finally {
    await command({ type: "session.stop", sessionId: foreignSession.id });
  }
  const profile = (
    await command({ type: "profile.create", input: { name: label, startUrl: fixture } })
  ).profile!;
  const session = (await command({ type: "session.start", profileId: profile.id })).session!;
  try {
    await page.getByLabel("Search profiles", { exact: true }).fill(label);
    await page
      .locator(".profile-select")
      .filter({ hasText: label })
      .filter({ hasNotText: "other" })
      .click();
    await page.getByRole("tab", { name: "Collect", exact: true }).click();
    const panel = page.getByRole("tabpanel", { name: "Collect", exact: true });
    await expect(panel.getByLabel("CSS selector", { exact: true })).toHaveValue("article");
    await expect(panel.getByLabel("Save to", { exact: true }).locator("option")).toHaveCount(1);
    await panel.getByRole("button", { name: "List rows", exact: true }).click();
    await expect(panel.getByLabel("CSS selector", { exact: true })).toHaveValue(
      '[data-record], main li, [role="listitem"], tbody tr',
    );
    await panel.getByRole("button", { name: "Links", exact: true }).click();
    await expect(panel.getByLabel("CSS selector", { exact: true })).toHaveValue("a[href]");
    await panel.getByRole("button", { name: "Articles", exact: true }).click();
    await panel.getByLabel("Collection name", { exact: true }).fill(label);
    await panel.getByLabel("Record limit", { exact: true }).fill("2");
    const captured = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/command") &&
        response.request().postDataJSON()?.type === "session.extract",
    );
    await panel.getByRole("button", { name: "Collect records", exact: true }).click();
    const saved = ((await (await captured).json()) as CommandResult).data.collection!;
    await expect(panel.getByText("2 saved records", { exact: true })).toBeVisible();
    await expect(panel.getByRole("status")).toHaveText(
      "2 added · 0 duplicates skipped in this capture.",
    );
    await command({
      type: "session.extract",
      sessionId: session.id,
      input: { name: "More recent collection", selector: "article", limit: 1 },
    });
    await panel.getByRole("button", { name: "Open collection", exact: true }).click();
    await expect(
      page
        .getByRole("region", { name: "Collection records" })
        .getByRole("heading", { name: label, exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Browser", exact: true }).click();
    await page.getByRole("tab", { name: "Collect", exact: true }).click();
    await panel.getByLabel("Record limit", { exact: true }).fill("2");
    await panel.getByLabel("Save to", { exact: true }).selectOption(saved.id);
    await panel.getByRole("button", { name: "Append records", exact: true }).click();
    await expect(panel.getByRole("status")).toHaveText(
      "0 added · 2 duplicates skipped in this capture.",
    );
    await panel.getByLabel("CSS selector", { exact: true }).fill("#no-fixture-match");
    await panel.getByRole("button", { name: "Append records", exact: true }).click();
    await expect(panel.getByText(/No visible matches were collected/)).toBeVisible();
    await panel.getByRole("button", { name: "Auto", exact: true }).click();
    await expect(panel.getByLabel("CSS selector", { exact: true })).toHaveValue("");
    await panel.getByLabel("Expected count", { exact: true }).fill("5");
    await command({
      type: "session.act",
      sessionId: session.id,
      action: { type: "navigate", url: `${fixture}/article/no-match` },
    });
    await expect(panel.locator(".collection-result")).toHaveCount(0);
    await expect(panel.getByLabel("Save to", { exact: true })).toHaveValue("");
    await expect(panel.getByLabel("Expected count", { exact: true })).toHaveValue("");
    await command({
      type: "session.attention",
      sessionId: session.id,
      reason: "Fixture tests collection controls while waiting for a person.",
    });
    await expect(
      panel.getByRole("button", { name: "Collect records", exact: true }),
    ).toBeDisabled();
    await expect(panel.getByRole("button", { name: "Auto", exact: true })).toBeDisabled();
  } finally {
    await command({ type: "session.stop", sessionId: session.id });
  }
});
