import { test, expect, type Locator, type Page } from "@playwright/test";
import { api } from "./api";
import type { Profile } from "../../src/shared/types";

const button = (root: Locator | Page, name: string) =>
  root.getByRole("button", { name, exact: true });

test("a capped account result refills on rename, Trash and restore", async ({ page }) => {
  const { command } = api(page.request);
  const keyword = "GroupLookup" + Date.now();
  const ids: string[] = [];
  try {
    for (const name of ["Alpha", "Beta"]) {
      const profile = (
        await command({ type: "profile.create", input: { name: name + " " + Date.now() } })
      ).profile!;
      ids.push(profile.id);
      await command({
        type: "account.save",
        profileId: profile.id,
        omitState: true,
        input: { platform: keyword, username: "sample" },
      });
    }
    // Exercise real ordering and mutations with one visible slot instead of seeding 201 browsers.
    await page.route("**/api/command", async (route) => {
      if (route.request().postDataJSON().type !== "account.find") return route.continue();
      const response = await route.fetch();
      const json = await response.json();
      const result = json.data.accountMatches;
      result.items = result.items.slice(0, 1);
      result.truncated = result.total > 1;
      await route.fulfill({ response, json });
    });
    await page.goto("/");
    await page.getByLabel("Search profiles", { exact: true }).fill(keyword);
    const row = page.locator(".profile-select");
    const capped = page.getByText(/first 1 of 2 account matches/);
    await expect(capped).toBeVisible();
    await expect(row).toContainText("Alpha");
    await command({
      type: "profile.update",
      profileId: ids[0],
      input: { name: "Zulu " + Date.now() },
    });
    await expect(row).toContainText("Beta");
    await command({ type: "profile.trash", profileId: ids[1] });
    await expect(capped).toHaveCount(0);
    await expect(row).toContainText("Zulu");
    await command({ type: "profile.restore", profileId: ids[1] });
    await expect(capped).toBeVisible();
    await expect(row).toContainText("Beta");
  } finally {
    for (const profileId of ids) await command({ type: "profile.delete", profileId });
  }
});

test("right-click opens the named profile's accounts from another tab on a small desktop", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const profiles: Profile[] = [];
  try {
    for (const name of ["Reading", "Writing"]) {
      const p = (
        await command({ type: "profile.create", input: { name: name + " " + Date.now() } })
      ).profile!;
      profiles.push(p);
      await command({
        type: "account.save",
        profileId: p.id,
        input: { platform: "Studio", username: name + " member" },
        omitState: true,
      });
    }
    await page.setViewportSize({ width: 860, height: 620 });
    await page.goto("/");
    const row = (name: string) => page.locator(".profile-select").filter({ hasText: name });
    await row(profiles[0].name).click();
    await page.getByRole("tab", { name: "Inspect", exact: true }).click();
    await row(profiles[1].name).click({ button: "right" });
    await page
      .getByRole("menuitem", { name: "Website accounts", exact: true })
      .click({ timeout: 4000 });
    const trigger = button(page, "Website accounts");
    await expect(trigger).toBeFocused();
    await expect(trigger).toBeInViewport();
    await expect(page.getByRole("tab", { name: "Details", exact: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    const panel = page.getByRole("region", { name: "Website accounts" });
    await expect(panel).toContainText("Writing member");
    await expect(panel).not.toContainText("Reading member");
    await expect(row(profiles[1].name)).toHaveAttribute("aria-pressed", "true");
    const snapshot = await state();
    expect(snapshot.sessions.some((s) => s.profileId === profiles[1].id)).toBe(false);
  } finally {
    for (const p of profiles) await command({ type: "profile.delete", profileId: p.id });
  }
});

test("an agent edit invalidates the open label without overwriting either draft", async ({
  page,
}) => {
  const { command } = api(page.request);
  const profile = (await command({ type: "profile.create", input: { name: "Desk " + Date.now() } }))
    .profile!;
  const profileId = profile.id;
  const save = { type: "account.save" as const, profileId, omitState: true };
  try {
    const first = (
      await command({ ...save, input: { platform: "Shared service", username: "first" } })
    ).accounts!.items[0];
    await page.goto("/");
    await page.locator(".profile-select").filter({ hasText: profile.name }).click();
    await button(page, "Website accounts").click();
    const panel = page.getByRole("region", { name: "Website accounts" });
    await button(panel, "Edit").click();
    const username = panel.getByLabel("Username", { exact: true });
    await username.fill("local draft");
    await command({
      ...save,
      input: {
        id: first.id,
        expectedRevision: first.revision,
        platform: first.platform,
        username: "updated by agent",
      },
    });
    await expect(panel.getByRole("alert")).toContainText("changed");
    await expect(username).toHaveValue("local draft");
    await expect(button(panel, "Save website account")).toBeDisabled();
    await button(panel, "Cancel").click();
    await expect(button(panel, "Edit")).toBeFocused();
    await expect(panel.getByRole("listitem")).toContainText("updated by agent");
    await button(panel, "Edit").click();
    await expect(username).toHaveValue("updated by agent");
    await page.keyboard.press("Escape");
    await expect(panel.getByRole("form")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(button(page, "Website accounts")).toBeFocused();
    await expect(panel).toHaveCount(0);
  } finally {
    await command({ type: "profile.delete", profileId });
  }
});

test("account search reports a failed lookup and clears stale results on retry", async ({
  page,
}) => {
  const { command } = api(page.request);
  const profile = (
    await command({ type: "profile.create", input: { name: "Recovery " + Date.now() } })
  ).profile!;
  const search = page.getByLabel("Search profiles", { exact: true });
  const row = page.locator(".profile-select").filter({ hasText: profile.name });
  const username = "restore_" + Date.now();
  let fail = true;
  try {
    await command({
      type: "account.save",
      profileId: profile.id,
      input: { platform: "Community", username },
    });
    await page.route("**/api/command", async (route) => {
      const data = route.request().postDataJSON();
      if (data.type !== "account.find" || !fail) return route.continue();
      fail = false;
      return route.fulfill({
        status: 503,
        json: { error: { code: "unavailable", message: "Test failure." } },
      });
    });
    await page.goto("/");
    await search.fill(username);
    const notice = page.getByText("Account search unavailable.", { exact: false }).first();
    await expect(notice).toBeVisible();
    await button(page.locator(".filter-result"), "Retry").click();
    await expect(row).toBeVisible();
    await expect(notice).toHaveCount(0);
    await search.fill("does not match");
    await expect(row).toHaveCount(0);
    await expect(page.getByText("No matching profiles", { exact: true })).toBeVisible();
    await search.fill(username);
    await expect(row).toBeVisible();
    const account = (
      await command({ type: "account.list", profileId: profile.id, omitState: true })
    ).accounts!.items[0];
    await command({
      type: "account.remove",
      profileId: profile.id,
      input: { id: account.id, expectedRevision: account.revision },
      omitState: true,
    });
    await expect(row).toHaveCount(0);
    await expect(page.getByText("No matching profiles", { exact: true })).toBeVisible();
  } finally {
    await command({ type: "profile.delete", profileId: profile.id });
  }
});

test("shared account search names each matching profile and never picks one automatically", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const username = "team_" + Date.now();
  const ids: string[] = [];
  try {
    for (const name of ["Editorial", "Studio"]) {
      const profile = (
        await command({ type: "profile.create", input: { name: name + " " + username.slice(5) } })
      ).profile!;
      ids.push(profile.id);
      await command({
        type: "account.save",
        profileId: profile.id,
        input: { platform: "Review Desk", username },
        omitState: true,
      });
    }
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByLabel("Search profiles", { exact: true }).fill(username);
    const rows = page.locator(".profile-select");
    await expect(rows).toHaveCount(2);
    await rows.first().click();
    await page.keyboard.press("Control+k");
    const dialog = page.getByRole("dialog", { name: "Pages and profiles" });
    const query = dialog.getByRole("combobox");
    await query.fill(username);
    await expect(dialog.getByRole("option")).toHaveCount(2);
    await expect(dialog.getByRole("option").first()).toContainText("Editorial");
    await expect(rows.first()).toHaveAttribute("aria-pressed", "true");
    await query.press("ArrowDown");
    await query.press("Enter");
    await expect(rows.last()).toBeFocused();
    await expect(rows.last()).toHaveAttribute("aria-pressed", "true");
    expect((await state()).sessions.some((s) => ids.includes(s.profileId))).toBe(false);
  } finally {
    for (const id of ids) await command({ type: "profile.delete", profileId: id });
  }
});

test("website accounts stay with a saved profile and are searchable without signing in", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const first = (
    await command({ type: "profile.create", input: { name: "Editorial " + Date.now() } })
  ).profile!;
  const other = (await command({ type: "profile.create", input: { name: "Design " + Date.now() } }))
    .profile!;
  const row = (name: string) => page.locator(".profile-select").filter({ hasText: name });
  const trigger = button(page, "Website accounts");
  const panel = page.getByRole("region", { name: "Website accounts" });
  const email = "desk+sample@example.test";
  try {
    await page.goto("/");
    await row(first.name).click();
    await trigger.click();
    await button(panel, "Add website account").click();
    await expect(panel.getByLabel("Platform", { exact: true })).toBeFocused();
    await panel.getByLabel("Platform", { exact: true }).fill("City News");
    await button(panel, "Save website account").click();
    await expect(panel.getByRole("alert")).toContainText("username or email");
    await panel.getByLabel("Username", { exact: true }).fill("Editor_27");
    await panel.getByLabel("Email", { exact: true }).fill(email);
    await button(panel, "Save website account").click();
    await expect(panel.getByRole("listitem")).toContainText(email);
    await button(panel, "Add website account").click();
    await panel.getByLabel("Platform", { exact: true }).fill("映像");
    await panel.getByLabel("Username", { exact: true }).fill("試験アカウント");
    await button(panel, "Save website account").click();
    await expect(panel.getByRole("listitem")).toHaveCount(2);
    expect(JSON.stringify(await state())).not.toContain(email);
    await row(other.name).click();
    await expect(panel).toHaveCount(0);
    await trigger.click();
    await expect(panel).toContainText("No website accounts saved");
    const search = page.getByLabel("Search profiles", { exact: true });
    for (const term of ["city news", "EDITOR_27", email, "試験アカウント"]) {
      await search.fill(term);
      await expect(row(first.name)).toBeVisible();
      await expect(row(first.name)).toHaveAttribute("aria-pressed", "false");
      await expect(row(other.name)).toHaveCount(0);
    }
    await button(page, "Clear filters").click();
    await page.reload();
    await row(other.name).click();
    await page.keyboard.press("Control+k");
    const dialog = page.getByRole("dialog", { name: "Pages and profiles" });
    const jump = dialog.getByRole("combobox");
    await jump.fill(email);
    await expect(dialog.getByRole("option")).toContainText(first.name);
    await expect(dialog.getByRole("option")).toContainText("City News");
    await jump.press("Enter");
    await expect(row(first.name)).toBeFocused();
    expect((await state()).sessions.some((s) => [first.id, other.id].includes(s.profileId))).toBe(
      false,
    );
    await trigger.click();
    const saved = panel.getByRole("listitem").filter({ hasText: "City News" });
    await button(saved, "Edit").click();
    await panel.getByLabel("Username", { exact: true }).fill("");
    await button(panel, "Save website account").click();
    await expect(saved).not.toContainText("Editor_27");
    await expect(saved).toContainText(email);
    await button(saved, "Remove").click();
    await button(panel, "Cancel").click();
    await expect(saved).toBeVisible();
    await button(saved, "Remove").click();
    await button(panel, "Remove website account").click();
    await expect(saved).toHaveCount(0);
    await expect(panel.getByRole("listitem")).toHaveCount(1);
    await search.fill(email);
    await expect(page.getByText("No matching profiles", { exact: true })).toBeVisible();
    expect(
      (
        await command({
          type: "account.find",
          input: { platform: "City News", email },
          omitState: true,
        })
      ).accountMatches?.total,
    ).toBe(0);
  } finally {
    for (const p of [first, other]) await command({ type: "profile.delete", profileId: p.id });
  }
});

test("account labels can be changed while the saved browser is running", async ({ page }) => {
  const { command, state } = api(page.request);
  await page.goto("/");
  const profile = (
    await command({
      type: "profile.create",
      input: { name: "Daily review " + Date.now(), startUrl: new URL("/lab", page.url()).href },
    })
  ).profile!;
  const session = (
    await command({ type: "session.start", profileId: profile.id, display: "headless" })
  ).session!;
  try {
    await page.reload();
    await page.locator(".profile-select").filter({ hasText: profile.name }).click();
    await button(page, "Website accounts").click();
    const panel = page.getByRole("region", { name: "Website accounts" });
    await button(panel, "Add website account").click();
    await panel.getByLabel("Platform", { exact: true }).fill("Community portal");
    await panel.getByLabel("Email", { exact: true }).fill("reader@example.test");
    await button(panel, "Save website account").click();
    await expect(panel.getByRole("listitem")).toContainText("reader@example.test");
    const current = (await state()).sessions.find((s) => s.id === session.id);
    expect(current?.control).toBe(session.control);
    expect(current?.generation).toBe(session.generation);
    expect(current?.status).toBe("running");
    expect(current?.pages.map((p) => p.url)).toEqual(session.pages.map((p) => p.url));
  } finally {
    await command({ type: "session.stop", sessionId: session.id });
    await command({ type: "profile.delete", profileId: profile.id });
  }
});
