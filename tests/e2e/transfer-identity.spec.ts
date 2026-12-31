import { expect, test } from "@playwright/test";
import { clickSessionControl } from "./api";

test("cookie export/import, CSV preview import, archive export/import, and what sites see panel", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });

  // 1. Create a profile and inspect configured What Sites See panel while stopped.
  const srcName = `Transfer Src ${Date.now()}`;
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.getByLabel("Profile name", { exact: true }).fill(srcName);
  await page.getByRole("button", { name: "Create profile", exact: true }).last().click();
  await expect(page.getByRole("dialog")).not.toBeVisible();

  await page.getByRole("tab", { name: "Details", exact: true }).click();
  const whatSitesSee = page.getByRole("region", { name: "What sites see" });
  await expect(whatSitesSee).toContainText("configured, not observed", { timeout: 10_000 });
  await expect(whatSitesSee).toContainText("Installed extensions (0)");

  // 2. Start profile and refresh What Sites See for live observed traits (non-Headless UA, WebGL, timezone).
  await clickSessionControl(
    page,
    page.getByRole("button", { name: "Start session", exact: true }).first(),
    "session.start",
  );
  await expect(whatSitesSee).toContainText("launch navigator.userAgentData", { timeout: 30_000 });
  await expect(whatSitesSee).toContainText("Stealth surface (", { timeout: 30_000 });
  await expect(whatSitesSee).not.toContainText("configured, not observed");
  const livePanelText = await whatSitesSee.innerText();
  expect(livePanelText).not.toContain("HeadlessChrome");
  await clickSessionControl(
    page,
    page.getByRole("button", { name: "Stop", exact: true }),
    "session.stop",
  );
  await expect(
    page.getByRole("button", { name: "Start session", exact: true }).first(),
  ).toBeVisible({ timeout: 30_000 });

  // 3. Export JSON & Netscape cookies from Details transfer controls on stopped profile.
  const transfer = page.getByRole("region", { name: "Portable cookies and archives" });
  const exportJsonWait = page.waitForResponse(
    (res) =>
      res.url().endsWith("/api/command") && res.request().postDataJSON()?.type === "cookie.export",
  );
  await transfer.getByRole("button", { name: "Export cookies", exact: true }).click();
  const exportJsonRes = await exportJsonWait;
  expect(exportJsonRes.ok()).toBe(true);

  // 4. Import cookies from a JSON file in Replace mode.
  const cookiePayload = JSON.stringify([
    { name: "e2e_tok", value: "xyz789", domain: "127.0.0.1", path: "/", httpOnly: true },
  ]);
  await transfer.getByLabel("Cookie import file", { exact: true }).setInputFiles({
    name: "cookies.json",
    mimeType: "application/json",
    buffer: Buffer.from(cookiePayload, "utf8"),
  });
  await transfer
    .getByRole("combobox", { name: "Cookie import mode", exact: true })
    .selectOption("replace");
  // Import on a stopped profile launches and closes a maintenance browser.
  // Check that command separately from the time to render its receipt.
  const imported = page.waitForResponse(
    (res) =>
      res.url().endsWith("/api/command") && res.request().postDataJSON()?.type === "cookie.import",
  );
  await transfer.getByRole("button", { name: "Import cookies", exact: true }).click();
  expect((await imported).ok()).toBe(true);
  await expect(transfer.getByRole("status")).toContainText("Applied 1");

  // 5. Export portable encrypted archive via UI passphrase form and import via Workspace Import drawer!
  await transfer.getByLabel("Export archive passphrase", { exact: true }).fill("e2e-archive-pass");
  await transfer
    .getByLabel("Confirm export archive passphrase", { exact: true })
    .fill("e2e-archive-pass");
  const downloadPromise = page.waitForEvent("download");
  await transfer.getByRole("button", { name: "Export portable archive", exact: true }).click();
  const archiveDownload = await downloadPromise;
  const archivePath = await archiveDownload.path();
  expect(archivePath).toBeTruthy();

  await page.getByRole("button", { name: "Import archive or CSV", exact: true }).click();
  const importDrawer = page.getByRole("region", { name: "Import profiles" });
  await importDrawer.getByRole("button", { name: "Encrypted archive", exact: true }).click();
  await importDrawer.getByLabel("Archive zip file", { exact: true }).setInputFiles(archivePath!);
  await importDrawer
    .getByLabel("Import archive passphrase", { exact: true })
    .fill("e2e-archive-pass");
  await importDrawer.getByRole("button", { name: "Import archive", exact: true }).click();
  await expect(page.getByText(`Imported archive as ${srcName}.`)).toBeVisible({ timeout: 20_000 });

  // 6. Test CSV preview & import from Workspace Import drawer (re-open after archive import closed it)!
  const csvRowName = `CSV E2E ${Date.now()}`;
  const csvContent = `name,group,tags,startUrl,locale,timezone,proxy,notes\n${csvRowName},CSVGroup,"a,b",https://example.test,en-US,UTC,http://csv-e2e.test:8080,imported\n`;
  await page.getByRole("button", { name: "Import archive or CSV", exact: true }).click();
  await importDrawer.getByRole("button", { name: "CSV", exact: true }).click();
  await importDrawer.getByLabel("CSV profile file", { exact: true }).setInputFiles({
    name: "profiles.csv",
    mimeType: "text/csv",
    buffer: Buffer.from(csvContent, "utf8"),
  });
  await expect(importDrawer.getByRole("table", { name: "CSV preview" })).toContainText(csvRowName);
  await importDrawer.getByRole("button", { name: "Import CSV", exact: true }).click();
  await expect(importDrawer.getByRole("status")).toContainText(`${csvRowName}: created`);
  await importDrawer.getByRole("button", { name: "Close", exact: true }).click();
  await expect(page.locator(".profile-select").filter({ hasText: csvRowName })).toBeVisible();
});
