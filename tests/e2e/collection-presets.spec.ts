import { testOrigin } from "./endpoint";
import { expect, test, type Route } from "@playwright/test";
import { readFile } from "node:fs/promises";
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
  const fixture = `${testOrigin}/lab`;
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
    await expect(panel.getByLabel("CSS selector", { exact: true })).toBeHidden();
    await panel.getByText("Custom selector", { exact: true }).click();
    await expect(panel.getByLabel("CSS selector", { exact: true })).toBeVisible();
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
    await panel.getByLabel("Query or research note", { exact: true }).fill("Practice reading list");
    await panel.getByLabel("Record limit", { exact: true }).fill("2");
    await panel.getByLabel("Expected count", { exact: true }).fill("2");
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
    await expect(
      panel.getByText(/This capture reads visible matches on this page only/),
    ).toBeVisible();
    await panel.getByText("Capture limits", { exact: true }).click();
    await expect(panel.getByText(/additional matching content may remain/)).toBeVisible();
    const newer = await command({
      type: "session.extract",
      sessionId: session.id,
      input: { name: `${label} newer`, selector: "header a[href]", limit: 1 },
    });
    await panel.getByRole("button", { name: "Open collection", exact: true }).click();
    await expect(
      page
        .getByRole("region", { name: "Collection records" })
        .getByRole("heading", { name: label, exact: true }),
    ).toBeVisible();
    const records = page.getByRole("region", { name: "Collection records" });
    await expect(records.getByText("2 saved records")).toBeVisible();
    await expect(records.getByText("2 estimated")).toBeVisible();
    await expect(
      records.getByText(/pagination and hidden records were not traversed/i),
    ).toBeVisible();
    const row = records.locator("tbody tr").first();
    const source = row.getByRole("group", { name: "Source page for record 1" });
    const item = row.getByRole("group", { name: "Item link for record 1" });
    await expect(source.getByText(fixture, { exact: true })).toBeVisible();
    const itemAddress = item.getByText(`${fixture}/article/`, { exact: false });
    await expect(itemAddress).toBeVisible();
    await expect(
      source.getByRole("button", { name: "Open in profile", exact: true }),
    ).toBeVisible();
    await expect(item.getByRole("button", { name: "Open in profile", exact: true })).toBeVisible();
    await expect(row.getByText("Query: Practice reading list")).toBeVisible();
    await expect(row.locator("time")).toHaveAttribute("datetime", /\d{4}-\d{2}-\d{2}T/);
    const itemUrl = await itemAddress.getAttribute("title");
    const capturedAt = await row.locator("time").getAttribute("datetime");

    const search = page.getByLabel("Search collections", { exact: true });
    await search.fill(newer.collection!.name);
    await expect(page.locator(".collection-select")).toHaveCount(1);
    await expect(records.getByRole("heading", { name: label, exact: true })).toBeVisible();
    await expect(records.getByText("The open collection is hidden by this search.")).toBeVisible();
    await records.getByRole("button", { name: "Clear search", exact: true }).click();
    await expect(search).toHaveValue("");
    await expect(search).toBeFocused();
    await page.locator(".collection-select").filter({ hasText: newer.collection!.name }).click();
    const sharedLink = records.getByRole("group", {
      name: "Source page and item link for record 1",
    });
    await expect(sharedLink.getByText(fixture, { exact: true })).toBeVisible();
    await expect(sharedLink.getByRole("button", { name: "Copy link", exact: true })).toHaveCount(1);
    await page
      .locator(".collection-select")
      .filter({ has: page.getByText(label, { exact: true }) })
      .click();

    const exportTrigger = records.getByText("Export", { exact: true });
    const csvOption = records.getByRole("button", { name: "CSV", exact: true });
    await exportTrigger.focus();
    await page.keyboard.press("Enter");
    await page.keyboard.press("Tab");
    const jsonOption = records.getByRole("button", { name: "JSON", exact: true });
    await expect(jsonOption).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(csvOption).toBeHidden();
    await expect(exportTrigger).toBeFocused();
    await page.keyboard.press("Enter");
    await page.keyboard.press("Tab");
    const feedback = records.locator(".collection-export-feedback");
    const noReceipt = async (route: Route) => {
      if (route.request().postDataJSON()?.type !== "collection.export") return route.fallback();
      return route.fulfill({ json: { data: {} } });
    };
    await page.route("**/api/command", noReceipt);
    try {
      await page.keyboard.press("Enter");
      await expect(feedback.getByRole("status")).toHaveText(
        "The service did not confirm a saved export.",
      );
      await expect(csvOption).toBeVisible();
    } finally {
      await page.unroute("**/api/command", noReceipt);
    }
    await page.keyboard.press("Tab");
    await expect(csvOption).toBeFocused();
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.keyboard.press("Enter"),
    ]);
    expect(await download.failure()).toBeNull();
    expect(download.suggestedFilename()).toMatch(/\.csv$/);
    const csv = await readFile((await download.path())!, "utf-8");
    expect(csv).toContain('"sourceUrl","capturedAt","parentId","query","queryRecorded"');
    expect(csv).toContain(`"${itemUrl}","${fixture}","${capturedAt}"`);
    expect(csv.match(/"Practice reading list","true","partial"/g)).toHaveLength(2);
    await expect(csvOption).toBeHidden();
    await expect(exportTrigger).toBeFocused();
    await expect(feedback.getByRole("status")).toContainText("Browser download requested.");
    await expect(feedback.getByRole("status")).toContainText(download.suggestedFilename());
    await feedback.getByRole("button", { name: "View Artifacts", exact: true }).click();
    await expect(page.getByLabel("Search artifacts", { exact: true })).toBeVisible();
    await expect(page.getByText(download.suggestedFilename(), { exact: true })).toBeVisible();

    await page.getByRole("button", { name: "Browser", exact: true }).click();
    await page.getByRole("tab", { name: "Collect", exact: true }).click();
    await panel.getByLabel("Record limit", { exact: true }).fill("2");
    await panel.getByLabel("Save to", { exact: true }).selectOption(saved.id);
    await panel.getByRole("button", { name: "Append records", exact: true }).click();
    await expect(panel.getByRole("status")).toHaveText(
      "0 added · 2 duplicates skipped in this capture.",
    );
    await panel.getByText("Custom selector", { exact: true }).click();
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
