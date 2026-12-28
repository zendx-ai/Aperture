import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { once } from "node:events";
import { api, clickSessionControl } from "./api";

test("a bandwidth-saving Quick session can start and navigate entirely from the desktop", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const client = api(page.request);
  const downloads: string[] = [];
  const server = createServer((request, response) => {
    if (request.url === "/") {
      response.setHeader("Content-Type", "text/html");
      response.end(
        '<title>Reading</title><img src="/photo" alt="Cover"><video preload="auto" src="/movie"></video>',
      );
      return;
    }
    if (request.url === "/photo" || request.url === "/movie") downloads.push(request.url);
    response.writeHead(404);
    response.end();
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Missing port");
  let sid: string | undefined;
  try {
    await page.setViewportSize({ width: 860, height: 620 });
    await page.goto("/");
    const options = page.getByRole("button", { name: "Temporary session options" });
    await expect(options).toBeEnabled();
    await options.click();
    const save = page.getByRole("button", { name: "Save bandwidth", exact: true });
    await expect(save).toBeInViewport();
    await page.keyboard.press("Escape");
    await expect(save).toBeHidden();
    await options.click();
    await clickSessionControl(page, save, "session.quick");
    const state = await client.state();
    const disposable = state.profiles.find((p) => p.disposable && p.pageLoading?.blockMedia);
    sid = state.sessions.find((s) => s.profileId === disposable?.id && s.status === "running")?.id;
    expect(sid).toBeTruthy();
    const url = page.getByLabel("Browser address", { exact: true });
    await url.fill("http://127.0.0.1:" + address.port + "/");
    await url.press("Enter");
    await expect
      .poll(
        async () => {
          const session = (await client.state()).sessions.find((s) => s.id === sid);
          return [session?.metrics.placeholderImages, session?.metrics.blockedRequests];
        },
        { timeout: 20000 },
      )
      .toEqual([1, 1]);
    expect(downloads).toEqual([]);
    await clickSessionControl(
      page,
      page.getByRole("button", { name: "Stop", exact: true }),
      "session.stop",
    );
    sid = undefined;
  } finally {
    if (sid) await client.command({ type: "session.stop", sessionId: sid });
    server.closeAllConnections();
    server.close();
  }
});

test("page loading previews ordered rules and saves only the intended profile", async ({
  page,
}) => {
  const client = api(page.request);
  page.setDefaultTimeout(15_000);
  const name = "Reading " + Date.now();
  await page.goto("/");
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.setViewportSize({ width: 860, height: 620 });
  const editor = page.getByRole("dialog", { name: "New profile" });
  await editor.getByLabel("Profile name", { exact: true }).fill(name);
  await editor.getByRole("button", { name: "Page loading", exact: true }).click();
  await expect(editor.getByRole("button", { name: "Page loading", exact: true })).toHaveAttribute(
    "aria-current",
    "location",
  );
  await expect(editor.getByRole("heading", { name: "New profile", exact: true })).toBeInViewport({
    ratio: 1,
  });
  expect(await editor.evaluate((dialog) => dialog.scrollTop)).toBe(0);
  const config = editor.locator("#profile-loading");
  await config.getByRole("button", { name: "Save bandwidth", exact: true }).click();
  await expect(config.getByLabel("Images", { exact: true })).toHaveValue("placeholder");
  await expect(config.getByLabel("Skip video and audio", { exact: true })).toBeChecked();
  const add = config.getByRole("button", { name: "Add rule", exact: true });
  await add.click();
  await expect(config.getByLabel("Rule 1 pattern")).toBeFocused();
  await config.getByLabel("Rule 1 pattern").fill("https://assets.invalid/*");
  await config.getByLabel("Rule 1 action").selectOption("block");
  await config.getByLabel("Rule 1 resource").selectOption("image");
  await add.click();
  await config.getByLabel("Rule 2 pattern").fill("https://assets.invalid/logo");
  await config.getByLabel("Rule 2 action").selectOption("allow");
  await config.getByLabel("Rule 2 resource").selectOption("image");
  await add.click();
  await config.getByLabel("Rule 3 pattern").fill("https://unused.invalid/*");
  await config.getByRole("button", { name: "Move rule 3 up" }).focus();
  await page.keyboard.press("Enter");
  await expect(config.getByRole("button", { name: "Move rule 2 up" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(config.getByLabel("Rule 1 pattern")).toHaveValue("https://unused.invalid/*");
  await expect(config.getByRole("button", { name: "Move rule 1 down" })).toBeFocused();
  await config.getByRole("button", { name: "Remove rule 1" }).click();
  await expect(config.getByLabel("Rule 1 pattern")).toBeFocused();
  await expect(config.locator("summary").first()).toContainText("Save bandwidth");
  await config.getByLabel("Hide elements", { exact: true }).fill(".sponsor\n#offer");
  const sample = "https://assets.invalid/logo?private=not-sent";
  const tested: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/command") && r.postDataJSON()?.type === "pageLoading.preview")
      tested.push(r.postDataJSON().input.url);
  });
  await config.getByLabel("Test URL", { exact: true }).fill(sample);
  const check = config.getByRole("button", { name: "Preview request", exact: true });
  await check.click();
  const result = config.getByRole("status");
  await expect(result).toContainText(/block.*rule 1/i);
  await config.getByRole("button", { name: "Move rule 2 up" }).click();
  await expect(result).toHaveCount(0);
  await check.click();
  await expect(result).toContainText(/allow.*rule 1/i);
  expect(tested).toEqual(["https://assets.invalid/logo", "https://assets.invalid/logo"]);
  expect((await client.state()).profiles.find((p) => p.name === name)).toBeUndefined();
  expect(await config.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(1);
  await editor.getByRole("button", { name: "Create profile", exact: true }).click();
  await expect(editor).toHaveCount(0);
  const current = async () => (await client.state()).profiles.find((p) => p.name === name)!;
  const created = await current();
  expect(created.pageLoading).toEqual({
    images: "placeholder",
    blockMedia: true,
    rules: [
      { action: "allow", resource: "image", pattern: "https://assets.invalid/logo" },
      { action: "block", resource: "image", pattern: "https://assets.invalid/*" },
    ],
    hide: [".sponsor", "#offer"],
  });
  await page.setViewportSize({ width: 1440, height: 940 });
  await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
  const edit = page.getByRole("dialog", { name: "Edit profile" });
  await edit.getByRole("button", { name: "Page loading", exact: true }).click();
  await expect(edit.getByLabel("Rule 1 pattern")).toHaveValue("https://assets.invalid/logo");
  await edit.getByRole("button", { name: "Reset page loading" }).click();
  await edit.getByRole("button", { name: "Save profile", exact: true }).click();
  await expect(edit).toHaveCount(0);
  expect((await current()).pageLoading).toBeUndefined();
  await client.command({ type: "profile.delete", profileId: created.id });
});

test("test overrides require an inert preview, reject edits after review, and stop when disabled", async ({
  page,
}) => {
  test.setTimeout(160000);
  page.setDefaultTimeout(20_000);
  const reports: string[] = [];
  let scriptTitle = "script";
  const server = createServer((req, res) => {
    const url = new URL(req.url ?? "/", "http://localhost");
    res.setHeader("Cache-Control", "no-store");
    if (url.pathname === "/report") {
      reports.push(url.searchParams.get("message") ?? "");
      res.writeHead(204);
      res.end();
      return;
    }
    if (url.pathname === "/" || url.pathname === "/demo.js") {
      res.setHeader("X-Aperture-Overrides", "allow");
      res.setHeader(
        "Content-Type",
        url.pathname === "/" ? "text/html; charset=utf-8" : "text/javascript; charset=utf-8",
      );
      res.end(
        url.pathname === "/"
          ? '<title>Original</title><script src="/demo.js"></script><!--Original-->'
          : 'fetch("/report?message="+document.title+"-' + scriptTitle + '")',
      );
      return;
    }
    res.writeHead(404);
    res.end();
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Missing fixture port");
  const origin = "http://127.0.0.1:" + address.port;
  const client = api(page.request);
  let sid: string | undefined;
  try {
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible();
    await page.getByRole("button", { name: "Windows", exact: true }).click();
    const opened = await client.command({
      type: "session.quick",
      engine: "chromium",
      url: origin,
      display: "headless",
      pageLoading: { overrideOrigin: origin },
    });
    sid = opened.session!.id;
    const card = page.locator('[data-session="' + sid + '"]');
    await card.getByRole("button", { name: /Open window .* in Browser/ }).click();
    await page.getByRole("tab", { name: "Details", exact: true }).click();
    await page.getByRole("button", { name: "Page files", exact: true }).click();
    const files = page.getByRole("dialog", { name: "Page files" });
    await files.getByRole("button", { name: "Copy block rule for demo.js" }).click();
    await expect(files.getByText("Save as profile", { exact: true })).toBeVisible();
    await files.getByRole("button", { name: "Done" }).click();
    await page.getByRole("button", { name: "Page overrides", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Page overrides" });
    await expect(dialog).toBeVisible();
    const resource = dialog.getByLabel("Test resource", { exact: true });
    await expect(resource.locator("option")).toHaveCount(2);
    await resource.selectOption({ label: "HTML · /" });
    const enable = dialog.getByRole("button", { name: "Enable override" });
    await expect(enable).toBeDisabled();
    await dialog.getByLabel("Find text", { exact: true }).fill("Original");
    const replace = dialog.getByLabel("Replace with", { exact: true });
    await replace.fill('Edited</title><img id="untrusted-preview" src="/example"><title>Edited');
    const preview = dialog.getByRole("button", { name: "Preview changes" });
    await preview.click();
    await expect(dialog.getByText(/2 matches/i)).toBeVisible();
    await expect(dialog.getByLabel("Before", { exact: true }).locator("mark")).toHaveText([
      "Original",
      "Original",
    ]);
    await expect(dialog.getByLabel("After", { exact: true }).locator("mark")).toHaveCount(2);
    await expect(dialog.locator("pre").last()).toContainText("untrusted-preview");
    await expect(page.locator("#untrusted-preview")).toHaveCount(0);
    await replace.fill("Reviewed");
    await expect(enable).toBeDisabled();
    expect(reports).toEqual(["Original-script"]);
    await preview.click();
    await enable.click();
    await expect(dialog.getByRole("button", { name: "Disable override" })).toBeEnabled();
    await expect(dialog.getByRole("button", { name: "Replace override" })).toBeDisabled();
    await expect(resource.locator("option:checked")).toContainText("Enabled");
    await dialog.getByRole("button", { name: "View active version" }).click();
    await expect(dialog.getByLabel("Active version", { exact: true })).toContainText("Reviewed");
    await page.setViewportSize({ width: 860, height: 620 });
    await resource.selectOption({ label: "Script · /demo.js" });
    await dialog.getByRole("button", { name: "Map local file" }).click();
    const picker = dialog.getByLabel("Replacement file", { exact: true });
    await picker.setInputFiles({
      name: "replacement.js",
      mimeType: "text/javascript",
      buffer: Buffer.from("// First file"),
    });
    await preview.click();
    await expect(enable).toBeEnabled();
    await picker.dispatchEvent("cancel", { bubbles: true });
    await expect(dialog).toBeVisible();
    await expect(enable).toBeEnabled();
    await expect(picker).toHaveValue("");
    await picker.setInputFiles({
      name: "replacement.js",
      mimeType: "text/javascript",
      buffer: Buffer.from('fetch("/report?message="+document.title+"-mapped")'),
    });
    await expect(enable).toBeDisabled();
    await preview.click();
    await expect(dialog.locator("pre").last()).toContainText("-mapped");
    await expect(dialog.getByLabel("After", { exact: true }).locator("mark")).toHaveText("mapped");
    await expect(dialog.getByRole("region", { name: "Preview changes" })).toBeFocused();
    await expect(dialog.locator("pre").last()).toBeInViewport({ ratio: 0.8 });
    expect(await dialog.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(1);
    await enable.click();
    await expect(dialog.getByRole("button", { name: "Disable override" })).toBeEnabled();
    const reload = async () => {
      await client.command({
        type: "session.act",
        sessionId: sid!,
        requestId: crypto.randomUUID(),
        action: { type: "reload" },
      });
    };
    await reload();
    await expect.poll(() => reports.at(-1)).toBe("Reviewed-mapped");
    await dialog.getByRole("button", { name: "Disable override" }).click();
    await expect(dialog.getByRole("button", { name: "Disable override" })).toHaveCount(0);
    await reload();
    await expect.poll(() => reports.at(-1)).toBe("Reviewed-script");
    scriptTitle = "updated";
    await reload();
    await expect.poll(() => reports.at(-1)).toBe("Reviewed-updated");
    await dialog.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect(resource.locator("option:checked")).toContainText("Script · /demo.js");
    await expect(dialog.getByText(/Source changed/)).toBeVisible();
    await dialog.getByRole("button", { name: "Disable all", exact: true }).click();
    await reload();
    await expect.poll(() => reports.at(-1)).toBe("Original-updated");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(dialog).toHaveCount(0);
  } finally {
    if (sid) await client.command({ type: "session.stop", sessionId: sid });
    server.closeAllConnections();
    server.close();
  }
});
