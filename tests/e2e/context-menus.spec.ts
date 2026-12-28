import { test, expect } from "@playwright/test";
import { api } from "./api";

test("a heading menu follows the occupied session even after an explicit selection stopped", async ({
  page,
}) => {
  test.setTimeout(150000);
  const c = api(page.request);
  const name = "Reopened profile " + Date.now();
  const profile = (await c.command({ type: "profile.create", input: { name, engine: "chromium" } }))
    .profile!;
  const start = async () =>
    (await c.command({ type: "session.start", profileId: profile.id, display: "headless" }))
      .session!.id;
  const stop = async (sessionId: string) => c.command({ type: "session.stop", sessionId });
  const view = page.getByRole("button", { name: "View " + name, exact: true });
  const idle = page.getByRole("button", { name: "Start " + name, exact: true });
  const menu = page.getByRole("menu");
  const heading = page.locator(".desk-identity").filter({ hasText: name });
  try {
    const selected = await start();
    await page.goto("/");
    await view.click();
    await expect(page.locator(".preview-image")).toBeVisible();
    await stop(selected);
    await expect(idle).toBeVisible();
    const next = await start();
    await expect(view).toBeVisible();
    await heading.click({ button: "right" });
    await expect(menu.getByRole("menuitem", { name: "Stop session" })).toBeEnabled();
    await stop(next);
    await expect(idle).toBeVisible();
    await expect(menu).toBeHidden();
    const replacement = await start();
    await expect(view).toBeVisible();
    await expect(menu).toBeHidden();
    expect((await c.state()).sessions.find((s) => s.id === replacement)?.status).toBe("running");
  } finally {
    for (const s of (await c.state()).sessions)
      if (s.profileId === profile.id && s.status === "running") await stop(s.id);
    await c.command({ type: "profile.delete", profileId: profile.id });
  }
});

test("profile context menus bind to the clicked row and keep deletion reversible", async ({
  page,
}) => {
  test.setTimeout(150000);
  const c = api(page.request),
    names = ["Selected " + Date.now(), "Target " + Date.now()];
  const a = (await c.command({ type: "profile.create", input: { name: names[0] } })).profile!;
  const b = (await c.command({ type: "profile.create", input: { name: names[1] } })).profile!;
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  const row = (i: number) => page.locator(".profile-row").filter({ hasText: names[i] });
  const first = row(0).locator(".profile-select"),
    other = row(1).locator(".profile-select");
  const menu = page.getByRole("menu"),
    entry = (name: string) => menu.getByRole("menuitem", { name, exact: true });
  await first.click();
  await other.click({ button: "right" });
  await expect(menu).toBeVisible();
  // The list may report its earlier scroll-into-view after the menu has opened.
  await page.locator(".profile-list").evaluate((list) => list.dispatchEvent(new Event("scroll")));
  await expect(menu).toContainText(names[1]);
  await expect(first).toHaveAttribute("aria-pressed", "true");
  await entry("Edit profile").click();
  const editor = page.getByRole("dialog", { name: "Edit profile" });
  await expect(editor.getByLabel("Profile name", { exact: true })).toHaveValue(names[1]);
  await editor.getByRole("button", { name: "Cancel", exact: true }).click();
  const more = row(1).getByRole("button", { name: "Profile actions for " + names[1] });
  await more.click();
  await expect(entry("Duplicate profile")).toBeEnabled();
  await page.keyboard.press("End");
  await expect(entry("Move to Trash")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(more).toBeFocused();
  await other.focus();
  await page.keyboard.press("Shift+F10");
  await entry("Move to Trash").click();
  const confirmation = page.getByRole("dialog", { name: "Move " + names[1] + " to Trash?" });
  await expect(confirmation).toBeVisible();
  await confirmation.getByRole("button", { name: "Keep profile" }).click();
  await expect(other).toBeVisible();
  await page.setViewportSize({ width: 860, height: 620 });
  await other.click({ button: "right" });
  await expect(entry("Move to Trash")).toBeInViewport();
  await entry("Move to Trash").click();
  await confirmation.getByRole("button", { name: "Move to Trash" }).click();
  await expect(other).toHaveCount(0);
  await expect(first).toBeVisible();
  await page.setViewportSize({ width: 1440, height: 940 });
  await page
    .getByRole("button", { name: /^Trash/ })
    .first()
    .click();
  const trash = page.locator(".checkpoint-row").filter({ hasText: names[1] });
  await expect(trash).toBeVisible();
  await expect(trash).not.toContainText("Eligible for permanent deletion");
  await trash.click({ button: "right" });
  await entry("Delete permanently").click();
  await expect(trash.getByRole("button", { name: "Keep in Trash" })).toBeVisible();
  await trash.click({ button: "right" });
  await entry("Delete permanently").click();
  await trash.getByRole("button", { name: "Keep in Trash" }).click();
  await trash.click({ button: "right" });
  await entry("Restore").click();
  await expect(other).toBeVisible();
  expect((await c.state()).profiles.find((p) => p.id === a.id)?.trashedAt).toBeFalsy();
  expect((await c.state()).profiles.find((p) => p.id === b.id)?.trashedAt).toBeFalsy();
  await c.command({ type: "profile.delete", profileId: a.id });
  await c.command({ type: "profile.delete", profileId: b.id });
});

test("all workspace views use the app menu and keep editable fields and modal actions separate", async ({
  page,
  context,
  baseURL,
}) => {
  test.setTimeout(140000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  const menu = page.getByRole("menu");
  for (const title of [
    "Browser",
    "Windows",
    "Attention",
    "Proxies",
    "Templates",
    "Checkpoints",
    "Trash",
    "Collections",
    "Artifacts",
    "Activity",
    "Tasks",
    "Connections",
    "Settings",
  ]) {
    const nav = page
      .locator(".app-rail")
      .getByRole("button", { name: new RegExp("^" + title + "(?:$|\\s|\\d)") })
      .first();
    await nav.click();
    const header = page.locator(".app-header h1");
    await expect(header).toHaveText(title);
    const prevented = await header.evaluate(
      (el) =>
        !el.dispatchEvent(
          new MouseEvent("contextmenu", {
            bubbles: true,
            cancelable: true,
            clientX: innerWidth - 2,
            clientY: innerHeight - 2,
          }),
        ),
    );
    expect(prevented, title).toBe(true);
    await expect(menu).toBeInViewport({ ratio: 1 });
    await expect(menu.getByRole("menuitem", { name: "Refresh workspace" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
  }
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "New profile" }),
    input = editor.getByLabel("Profile name", { exact: true });
  await input.fill("Test label");
  await input.selectText();
  await input.press("Shift+F10");
  await expect(menu.getByRole("menuitem", { name: "Copy", exact: true })).toBeEnabled();
  await expect(menu.getByRole("menuitem", { name: "Refresh workspace" })).toHaveCount(0);
  await menu.getByRole("menuitem", { name: "Select all" }).click();
  await expect(input).toBeFocused();
  await input.press("Shift+F10");
  await page.keyboard.press("Escape");
  await expect(editor).toBeVisible();
  await editor.getByRole("button", { name: "Identity", exact: true }).click();
  const width = editor.getByLabel("Viewport width");
  await width.fill("1200");
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: baseURL! });
  await page.evaluate(() => navigator.clipboard.writeText("1440"));
  await width.selectText();
  await width.press("Shift+F10");
  const paste = menu.getByRole("menuitem", { name: "Paste", exact: true });
  await expect(paste).toBeEnabled();
  await paste.click();
  await expect(width).toHaveValue("1440");
  await expect(width).toBeFocused();
  await editor.getByRole("button", { name: "Cancel", exact: true }).click();
});
