import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { once } from "node:events";
import { api } from "./api";

test("inspect real file sizes and apply the copied website rule to a stopped profile", async ({
  page,
  context,
  baseURL,
}) => {
  test.setTimeout(180000);
  page.setDefaultTimeout(20000);
  const client = api(page.request);
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL! });
  let requests = 0;
  let advance: (() => void) | undefined;
  let advanced = false;
  const content = "/*" + "news".repeat(4000) + "*/";
  const site = createServer((req, res) => {
    res.setHeader("Cache-Control", "no-store");
    if (req.url === "/") {
      res.setHeader("Content-Type", "text/html");
      res.end(
        `<title>Columns</title><article>Keep article</article>
        <script src="/optional.js?v=private-query"></script>
        <script>addEventListener('hashchange',async()=>{
          await fetch('/advance');
          history.pushState({}, '', '/from-page');
          await fetch('/advanced');
        },{once:true})</script>`,
      );
    } else if (req.url === "/advance") {
      advance = () => res.end("go");
    } else if (req.url === "/advanced") {
      advanced = true;
      res.end("ok");
    } else if (req.url?.startsWith("/optional.js")) {
      requests++;
      res.setHeader("content-type", "text/javascript");
      res.setHeader("Content-Length", content.length);
      res.end(content);
    } else {
      res.writeHead(404);
      res.end();
    }
  });
  site.listen(0, "127.0.0.1");
  await once(site, "listening");
  const a = site.address();
  if (!a || typeof a === "string") throw new Error("fixture did not open");
  const origin = "http://127.0.0.1:" + a.port;
  const name = "File review " + Date.now();
  const p = (
    await client.command({
      type: "profile.create",
      input: { name, startUrl: origin, engine: "chromium" },
    })
  ).profile!;
  let sid: string | undefined;
  const btn = (label: string) => page.getByRole("button", { name: label, exact: true });
  const row = page.locator(".profile-row").filter({ hasText: name });
  try {
    const start = async () => {
      sid = (await client.command({ type: "session.start", profileId: p.id, display: "headless" }))
        .session!.id;
      await page.goto("/");
      await row.locator(".profile-select").click();
      await page.getByRole("tab", { name: "Details", exact: true }).click();
    };
    await start();
    await row.click({ button: "right" });
    await expect(page.getByRole("menuitem", { name: "Move to Trash" })).toBeDisabled();
    await expect(page.getByRole("menuitem", { name: "Stop session" })).toBeEnabled();
    await page.keyboard.press("Escape");
    const viewer = page.locator(".browser-desk");
    const image = viewer.locator(".preview-image");
    await expect(image).toBeVisible();
    const forwarded: string[] = [];
    page.on("request", (req) => {
      if (
        req.url().endsWith("/api/command") &&
        req.method() === "POST" &&
        req.postDataJSON()?.type === "session.act"
      )
        forwarded.push(req.postDataJSON().action.type);
    });
    await viewer.locator(".viewer-footer").click({ button: "right" });
    const bounds = await image.boundingBox();
    if (!bounds) throw new Error("Preview has no bounds");
    await page.mouse.click(bounds.x + 20, bounds.y + 20);
    await expect(page.getByRole("menu")).toBeHidden();
    expect(forwarded).toHaveLength(0);
    await viewer.locator(".viewer-footer").click({ button: "right" });
    await page.mouse.click(bounds.x + 20, bounds.y + 20, { button: "right" });
    await expect(page.getByRole("menu")).toBeHidden();
    expect(forwarded).toHaveLength(0);
    await viewer.locator(".viewer-footer").click({ button: "right" });
    await page.getByRole("menuitem", { name: "Pause preview", exact: true }).click();
    await expect(image).toHaveCount(0);
    await expect(viewer.getByText("Preview paused", { exact: true })).toBeVisible();
    await expect(btn("Stop")).toBeEnabled();
    await viewer.locator(".viewer-footer").getByRole("button", { name: "Resume preview" }).click();
    await expect(image).toBeVisible();
    await viewer.locator(".viewer-footer").click({ button: "right" });
    await expect(page.getByRole("menuitem", { name: "Capture screenshot" })).toBeVisible();
    await client.command({
      type: "session.act",
      sessionId: sid!,
      requestId: crypto.randomUUID(),
      action: { type: "navigate", url: origin + "/#new-section" },
    });
    await expect(page.getByRole("menu")).toBeHidden();
    await btn("Page files").click();
    const dialog = page.getByRole("dialog", { name: "Page files" });
    const search = dialog.getByLabel("Filter page files");
    expect(
      await search.evaluate((input) => {
        const icon = input.parentElement!.querySelector("svg")!.getBoundingClientRect();
        const text =
          input.getBoundingClientRect().left + parseFloat(getComputedStyle(input).paddingLeft);
        return text > icon.right;
      }),
    ).toBe(true);
    const file = dialog.getByRole("row").filter({ hasText: "optional.js" });
    await search.fill("200");
    await expect(file).toBeVisible();
    await search.fill("optional.js");
    await expect(file).toContainText("Loaded");
    await expect(file).not.toContainText("private-query");
    await expect(file.getByTitle(content.length.toLocaleString("en-US") + " bytes")).toBeVisible();
    await page.setViewportSize({ width: 860, height: 620 });
    await expect(btn("Copy block rule for optional.js")).toBeInViewport();
    await file.click({ button: "right" });
    await page.getByRole("menuitem", { name: "Copy block rule", exact: true }).click();
    await expect(dialog.getByText("Block rule copied.")).toBeVisible();
    await expect(dialog.getByText(/Save as profile/)).toHaveCount(0);
    await expect(dialog.getByText(/Edit profile → Page loading/)).toBeVisible();
    const copy = await page.evaluate(() => navigator.clipboard.readText());
    expect(JSON.parse(copy)).toEqual({
      site: origin,
      resource: "script",
      pattern: origin + "/optional.js",
      action: "block",
    });
    await expect.poll(() => !!advance).toBe(true);
    await page.evaluate(() => navigator.clipboard.writeText("unchanged"));
    advance!();
    await expect.poll(() => advanced).toBe(true);
    const copyButton = btn("Copy block rule for optional.js");
    if (await copyButton.isEnabled()) await copyButton.click();
    await expect(dialog.getByText(/The page changed/)).toBeVisible();
    await expect(copyButton).toBeDisabled();
    await expect(dialog.getByText("Block rule copied.")).toHaveCount(0);
    await expect(dialog.getByLabel("Block rule to copy")).toHaveCount(0);
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("unchanged");
    await btn("Done").click();
    if (!sid) throw new Error("Missing the first session");
    await viewer.locator(".desk-identity").click({ button: "right" });
    await expect(page.getByRole("menuitem", { name: "Stop session" })).toBeVisible();
    await client.command({ type: "session.stop", sessionId: sid });
    sid = undefined;
    await expect(page.getByRole("menu")).toBeHidden();
    await btn("Profile actions for " + name).click();
    await page.getByRole("menuitem", { name: "Edit profile", exact: true }).click();
    await btn("Page loading").click();
    await page.getByText("Paste file rule", { exact: true }).click();
    await page.getByLabel("Copied file rule").fill(copy);
    await btn("Insert rule").click();
    await expect(page.getByLabel("Rule 1 website")).toHaveValue(origin);
    await expect(page.getByLabel("Rule 1 pattern")).toHaveValue(origin + "/optional.js");
    await page.getByLabel("Test resource type").selectOption("script");
    await page.getByLabel("Test URL").fill(origin + "/optional.js?new=2");
    await page.getByLabel("Rule 1 website").fill("/");
    await btn("Save profile").click();
    await expect(page.getByRole("dialog", { name: "Edit profile" })).toBeVisible();
    await expect(page.getByText(/exact HTTP or HTTPS website origin/i).first()).toBeVisible();
    await page.getByLabel("Rule 1 website").fill(origin);
    await btn("Preview request").click();
    await expect(page.locator(".loading-result")).toContainText("Block");
    await page.getByLabel("Test website").fill("https://different.invalid");
    await btn("Preview request").click();
    await expect(page.locator(".loading-result")).toContainText("Allow");
    await page.getByLabel("Rule 1 website").fill("https://other.example");
    await expect(page.getByLabel("Test website")).toHaveValue("https://other.example");
    await page.getByLabel("Test website").clear();
    await btn("Preview request").click();
    await expect(page.locator(".loading-try")).toContainText(
      "Enter an exact HTTP or HTTPS website origin",
    );
    await page.getByLabel("Rule 1 website").fill(origin);
    await btn("Save profile").click();
    await expect(page.getByRole("dialog", { name: "Edit profile" })).toHaveCount(0);
    await start();
    await btn("Page files").click();
    await expect(file).toContainText("Blocked");
    await expect(file).toContainText("0 B");
    await expect(file).toContainText("Rule 1");
    expect(requests).toBe(1);
    await dialog.getByLabel("Filter page files").fill("optional.js");
    await dialog.getByLabel("File type").selectOption("script");
    await client.command({
      type: "session.act",
      requestId: crypto.randomUUID(),
      sessionId: sid!,
      action: { type: "reload" },
    });
    await expect(dialog.getByText(/The page changed/)).toBeVisible();
    await dialog.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(dialog.getByText(/The page changed/)).toHaveCount(0);
    await expect(dialog.getByLabel("Filter page files")).toHaveValue("optional.js");
    await expect(dialog.getByLabel("File type")).toHaveValue("script");
    await expect(file).toContainText("Blocked");
    expect(requests).toBe(1);
    await btn("Done").click();
  } finally {
    if (sid) await client.command({ type: "session.stop", sessionId: sid });
    await client.command({ type: "profile.delete", profileId: p.id });
    site.closeAllConnections();
    site.close();
  }
});
