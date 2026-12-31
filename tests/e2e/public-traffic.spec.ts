import { expect, test } from "@playwright/test";
import { once } from "node:events";
import { createServer } from "node:http";
import { gzipSync } from "node:zlib";
import { api } from "./api";

test("loading presets preserve custom rules and required proxy is a separate profile setting", async ({
  page,
}) => {
  page.setDefaultTimeout(12000);
  const client = api(page.request);
  const name = "Public fixture " + Date.now();
  await page.setViewportSize({ width: 860, height: 620 });
  await page.goto("/");
  await page.getByRole("button", { name: "Temporary session options" }).click();
  for (const label of ["Save bandwidth", "Minimal SSR"]) {
    await expect(page.getByRole("button", { name: label, exact: true })).toBeInViewport();
  }
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "New profile", exact: true });
  await dialog.getByLabel("Profile name", { exact: true }).fill(name);
  await dialog.getByRole("button", { name: "Proxy & IP", exact: true }).click();
  await dialog.getByRole("checkbox", { name: /Require a proxy/ }).check();
  await dialog.getByRole("button", { name: "Page loading", exact: true }).click();
  const loading = dialog.locator("#profile-loading");
  await loading.getByRole("button", { name: "Add rule", exact: true }).click();
  await loading.getByLabel("Rule 1 pattern").fill("https://example.test/keep");
  await loading.getByLabel("Rule 1 action").selectOption("allow");
  const preset = loading.getByRole("button", { name: "Minimal SSR", exact: true });
  await preset.click();
  await expect(loading.getByLabel("Rule 4 resource")).toHaveValue("font");
  await expect(loading.getByLabel("Rule 1 pattern")).toHaveValue("https://example.test/keep");
  await loading.getByRole("button", { name: "Undo Minimal SSR", exact: true }).click();
  await expect(loading.getByLabel("Rule 2 pattern")).toHaveCount(0);
  await expect(loading.getByLabel("Rule 1 pattern")).toHaveValue("https://example.test/keep");
  await preset.click();
  await dialog.getByRole("button", { name: "Create profile", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  const saved = (await client.state()).profiles.find((p) => p.name === name)!;
  try {
    expect(saved.proxyPolicy).toBe("required");
    expect(saved.pageLoading?.blockAnalytics).toBe(true);
    expect(saved.pageLoading?.rules?.map((rule) => rule.action)).toEqual([
      "allow",
      "block",
      "block",
      "block",
    ]);
    const res = await client.commandResponse({
      type: "session.start",
      profileId: saved.id,
      display: "headless",
    });
    expect(res.status()).toBe(409);
    expect((await res.json()).error.code).toBe("proxy_required");
  } finally {
    await client.command({ type: "profile.delete", profileId: saved.id });
  }
});

test("the desktop shows actual encoded transfers, current health and explicit cache totals", async ({
  page,
}) => {
  page.setDefaultTimeout(12000);
  const client = api(page.request);
  const html = gzipSync(
    '<!doctype html><title>Fixture</title><link rel="icon" href="data:,"><main>Local inventory</main>',
  );
  const site = createServer((_, res) => {
    res.writeHead(200, {
      "Content-Type": "text/html",
      "Content-Encoding": "gzip",
      "Content-Length": html.length,
      "Cache-Control": "no-store",
    });
    res.end(html);
  });
  site.listen(0, "127.0.0.1");
  await once(site, "listening");
  const addr = site.address();
  if (!addr || typeof addr === "string") throw new Error("No loopback fixture");
  const name = "Compression " + Date.now();
  const p = (
    await client.command({
      type: "profile.create",
      input: { name, engine: "chromium", startUrl: "http://127.0.0.1:" + addr.port + "/catalogue" },
    })
  ).profile!;
  let sessionId: string | undefined;
  try {
    sessionId = (
      await client.command({ type: "session.start", profileId: p.id, display: "headless" })
    ).session!.id;
    await page.goto("/");
    await page.locator(".profile-row").filter({ hasText: name }).locator(".profile-select").click();
    await page.getByRole("tab", { name: "Details", exact: true }).click();
    await page.getByRole("button", { name: "Check session health", exact: true }).click();
    await expect(page.getByText("Runtime reachable", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Page files", exact: true }).click();
    const files = page.getByRole("dialog", { name: "Page files" });
    await expect(files.getByRole("row").filter({ hasText: "catalogue" })).toContainText("gzip");
    await files.locator(".files-traffic summary").press("Enter");
    const totals = files.getByRole("region", { name: "Whole page traffic breakdown" });
    await expect(totals).toContainText("gzip");
    await expect(totals).toContainText("0 dropped events");
    await files.getByLabel("Filter page files").fill("no-such-row");
    await expect(totals).toContainText("gzip");
    for (const width of [1440, 860]) {
      await page.setViewportSize({ width, height: 720 });
      expect(await files.evaluate((d) => d.scrollWidth - d.clientWidth)).toBeLessThanOrEqual(1);
    }
    await files.getByRole("button", { name: "Done", exact: true }).click();
    await expect(files).toBeHidden();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const usage = page
      .locator("details")
      .filter({ has: page.locator("summary").filter({ hasText: "Running browsers" }) });
    await usage.locator("summary").click();
    await expect(usage).toContainText("Response traffic");
    const cache = page.getByRole("region", { name: "Public read cache", exact: true });
    await cache.locator("summary").click();
    await cache.getByRole("button", { name: "Refresh cache statistics" }).click();
    await expect(cache.getByText("Fresh hit rate", { exact: true })).toBeVisible();
    await expect(cache).toContainText("128-entry cap");
    await expect(cache).toContainText("8 MiB");
  } finally {
    if (sessionId) await client.command({ type: "session.stop", sessionId });
    await client.command({ type: "profile.delete", profileId: p.id });
    site.closeAllConnections();
    site.close();
  }
});
