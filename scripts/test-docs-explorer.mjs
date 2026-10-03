import assert from "node:assert/strict";
import { access, mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import http from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chromium, expect } from "@playwright/test";

// Exercise the standalone document through its public browser controls. Browser
// state and screenshots stay in the ignored private data directory.
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const evidenceDir = path.join(root, ".data", "documentation-explorer");
await mkdir(evidenceDir, { recursive: true, mode: 0o700 });
const profileDir = await mkdtemp(path.join(evidenceDir, "browser-"));
const candidates = process.env.APERTURE_DOCS_BROWSER_PATH
  ? [process.env.APERTURE_DOCS_BROWSER_PATH]
  : [
      chromium.executablePath(),
      "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
      "/usr/bin/chromium",
      "/usr/bin/chromium-browser",
      "/usr/bin/google-chrome",
    ];
let executablePath;
for (const candidate of candidates) {
  try {
    await access(candidate);
    executablePath = candidate;
    break;
  } catch {
    // Try the next installed browser; never download one implicitly.
  }
}
if (!executablePath) {
  await rm(profileDir, { recursive: true, force: true });
  throw new Error("Set APERTURE_DOCS_BROWSER_PATH to an installed Chromium executable.");
}

const server = http.createServer(async (request, response) => {
  try {
    const pathname = decodeURIComponent(new URL(request.url, "http://localhost").pathname);
    const filename = path.resolve(root, `.${pathname}`);
    if (pathname !== "/docs/explainers/write-outcomes.html" || request.method !== "GET") {
      response.writeHead(403).end();
      return;
    }
    const body = await readFile(filename);
    const type = filename.endsWith(".html") ? "text/html; charset=utf-8" : "text/plain; charset=utf-8";
    response.writeHead(200, { "Content-Type": type, "Cache-Control": "no-store" }).end(body);
  } catch {
    response.writeHead(404).end("Not found");
  }
});
await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;
let context;
try {
  context = await chromium.launchPersistentContext(profileDir, {
    executablePath,
    headless: true,
    viewport: { width: 1280, height: 960 },
    reducedMotion: "reduce",
  });
  const page = context.pages()[0] ?? await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  const externalRequests = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/*", async (route) => {
    if (new URL(route.request().url()).origin !== origin) {
      externalRequests.push(route.request().url());
      await route.abort();
    } else {
      await route.continue();
    }
  });
  await page.goto(`${origin}/docs/explainers/write-outcomes.html`);
  await expect(page.getByRole("heading", { name: "A click is only the beginning." })).toBeVisible();
  const proposal = page.getByLabel("Proposal status", { exact: true });
  const operation = page.getByLabel("Operation status", { exact: true });
  const attempts = page.getByLabel("Dispatch attempts", { exact: true });
  const writes = page.getByLabel("Website writes in this model", { exact: true });
  const approve = page.getByRole("button", { name: "Approve reviewed proposal", exact: true });
  const check = page.getByRole("button", { name: "Check receipt", exact: true });
  const verify = page.getByRole("button", { name: "Verify outcome", exact: true });

  await expect(proposal).toHaveText("pending");
  await expect(attempts).toHaveText("0");
  await approve.click();
  await expect(check).toBeFocused();
  await expect(proposal).toHaveText("executing");
  await expect(attempts).toHaveText("1");
  await expect(writes).toHaveText("1");
  await check.click();
  await expect(proposal).toHaveText("confirmed");
  await expect(operation).toHaveText("succeeded");
  await expect(approve).toBeDisabled();
  await page.getByRole("button", { name: "Reset scenario", exact: true }).click();
  await expect(proposal).toHaveText("pending");
  await expect(attempts).toHaveText("0");

  await page.getByRole("radio", { name: "Confirmation lost", exact: true }).check();
  await approve.click();
  await check.click();
  await expect(proposal).toHaveText("uncertain");
  await expect(operation).toHaveText("uncertain");
  await expect(writes).toHaveText("1");
  await verify.click();
  await expect(proposal).toHaveText("uncertain");
  await expect(attempts).toHaveText("1");
  await expect(page.getByRole("status", { name: "Scenario update" })).toContainText("remains uncertain");
  await page.screenshot({ path: path.join(evidenceDir, "desktop-uncertain.png"), fullPage: true });
  await page.getByRole("button", { name: "Inspect saved posts", exact: true }).click();
  await expect(verify).toBeFocused();
  await expect(proposal).toHaveText("uncertain");
  await expect(page.getByRole("region", { name: "Controller evidence", exact: true })).toContainText("Reading list 42");
  await verify.click();
  await expect(proposal).toHaveText("confirmed");
  await expect(operation).toHaveText("succeeded");
  await expect(attempts).toHaveText("1");
  await expect(writes).toHaveText("1");
  await expect(verify).toBeDisabled();

  await page.getByRole("radio", { name: "Draft changed", exact: true }).check();
  await approve.click();
  await expect(proposal).toHaveText("failed");
  await expect(operation).toHaveText("failed");
  await expect(attempts).toHaveText("0");
  await expect(writes).toHaveText("0");
  await expect(verify).toBeDisabled();

  // Native radio navigation and button activation remain usable without a mouse.
  await page.getByRole("radio", { name: "Draft changed", exact: true }).focus();
  await page.keyboard.press("ArrowLeft");
  await expect(page.getByRole("radio", { name: "Confirmation lost", exact: true })).toBeChecked();
  await approve.focus();
  await page.keyboard.press("Enter");
  await expect(proposal).toHaveText("executing");
  await check.focus();
  await page.keyboard.press("Space");
  await expect(proposal).toHaveText("uncertain");
  await page.getByRole("button", { name: "Reset scenario", exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(proposal).toHaveText("pending");

  await page.setViewportSize({ width: 390, height: 844 });
  await approve.click();
  await check.click();
  await expect(proposal).toHaveText("uncertain");
  await expect(page.getByRole("button", { name: "Inspect saved posts", exact: true })).toBeVisible();
  await page.screenshot({ path: path.join(evidenceDir, "narrow-uncertain.png"), fullPage: true });
  const bounds = await page.locator("body").boundingBox();
  assert.ok(bounds && bounds.width <= 390, "The narrow document overflows its viewport.");
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true,
    "Content creates horizontal page scrolling at 390px.");
  assert.equal(await page.evaluate(() => matchMedia("(prefers-reduced-motion: reduce)").matches), true);
  assert.deepEqual(errors, [], "The explorer raised browser errors.");
  assert.deepEqual(externalRequests, [], "The explorer requested an external dependency.");
  console.log(`PASS: explorer scenarios, verification without replay, reset, keyboard, 1280px/390px, reduced motion, no external requests. Chromium ${context.browser()?.version() ?? "persistent context"}. Evidence: .data/documentation-explorer/`);
} finally {
  await context?.close();
  await new Promise((resolve) => server.close(resolve));
  await rm(profileDir, { recursive: true, force: true });
}
