import { expect, test } from "@playwright/test";
import { api } from "./api";

test("keyboard search ranks page names first and returns to a saved profile without launching it", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const name = `Support ${Date.now()}`;
  const profile = (await command({ type: "profile.create", input: { name } })).profile!;
  try {
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    const search = page.getByRole("combobox", { name: "Search pages" });
    const first = page
      .getByRole("dialog", { name: "Pages and profiles" })
      .getByRole("option", { selected: true });
    for (const [value, title] of [
      ["set", "Settings"],
      ["conn", "Connections"],
    ]) {
      await page.keyboard.press("Control+k");
      await search.fill(value);
      await expect(first).toHaveText(title);
      await search.press("Enter");
      const heading = page.getByRole("heading", { level: 1 });
      await expect(heading).toHaveText(title);
      await expect(heading).toBeFocused();
    }
    await page.keyboard.press("Control+k");
    await search.fill(name);
    await expect(first).toContainText(name);
    await search.press("Enter");
    const row = page.locator(".profile-select").filter({ hasText: name });
    await expect(row).toBeFocused();
    await expect(row).toHaveAttribute("aria-pressed", "true");
    expect((await state()).sessions.some((s) => s.profileId === profile.id)).toBe(false);
  } finally {
    await command({ type: "profile.delete", profileId: profile.id });
  }
});

test("identical profile names remain distinct from keyboard search through Trash review", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const name = ("News desk " + Date.now() + " ").padEnd(100, "N");
  const group = (await command({ type: "group.create", input: { name: "West " + Date.now() } }))
    .group!;
  const ids: string[] = [];
  try {
    for (const groupId of [group.id, group.id, null]) {
      ids.push((await command({ type: "profile.create", input: { name, groupId } })).profile!.id);
    }
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    await page.keyboard.press("Control+k");
    const dialog = page.getByRole("dialog", { name: "Pages and profiles" });
    const input = dialog.getByRole("combobox");
    await input.fill(name);
    const options = dialog.getByRole("option");
    await expect(options).toHaveCount(3);
    const labels = await options.allInnerTexts();
    expect(new Set(labels).size).toBe(3);
    expect(labels.filter((text) => text.includes(group.name))).toHaveLength(2);
    const chosen = ids[1].slice(0, 8);
    const index = labels.findIndex((text) => text.includes(chosen));
    expect(index).toBeGreaterThanOrEqual(0);
    for (let i = 0; i < index; i++) await input.press("ArrowDown");
    await input.press("Enter");
    const row = page.locator('.profile-select[aria-pressed="true"]');
    await expect(row).toBeFocused();
    const identity = row.locator(".profile-tags").filter({ hasText: chosen });
    await expect(identity).toBeVisible();
    await expect(identity).toContainText(group.name);
    await expect(page.locator(".desk-identity")).toContainText(chosen);
    await page.getByRole("button", { name: new RegExp("Profile actions for .*" + chosen) }).click();
    await page.getByRole("menuitem", { name: "Move to Trash", exact: true }).click();
    await expect(page.getByRole("dialog")).toContainText(chosen);
    expect(await page.getByRole("dialog").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(
      0,
    );
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const snapshot = await state();
    expect(
      snapshot.profiles.filter((p) => ids.includes(p.id) && p.name === name && !p.trashedAt),
    ).toHaveLength(3);
    expect(snapshot.sessions.some((s) => ids.includes(s.profileId))).toBe(false);
  } finally {
    for (const profileId of ids) await command({ type: "profile.delete", profileId });
    await command({ type: "group.delete", groupId: group.id });
  }
});

test("page search makes a long list of matching profile names reachable", async ({ page }) => {
  const { command } = api(page.request);
  const ids: string[] = [];
  const prefix = "Report " + Date.now();
  try {
    for (let i = 1; i <= 13; i++)
      ids.push(
        (await command({ type: "profile.create", input: { name: prefix + " " + i } })).profile!.id,
      );
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.keyboard.press("Control+k");
    const dialog = page.getByRole("dialog", { name: "Pages and profiles" });
    await dialog.getByRole("combobox").fill(prefix);
    await expect(dialog.getByRole("option")).toHaveCount(12);
    await dialog.getByRole("button", { name: "Show more profiles (1 remaining)" }).click();
    await expect(dialog.getByRole("option")).toHaveCount(13);
    await expect(dialog.getByRole("combobox")).toBeFocused();
  } finally {
    for (const profileId of ids) await command({ type: "profile.delete", profileId });
  }
});

test("keyboard profile creation, editing, trash and undo retain the intended identity", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const name = `Keyboard ${Date.now()}`;
  const renamed = name + " QA";
  await page.clock.install();
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "New profile", exact: true }).press("Enter");
  const field = page.getByLabel("Profile name", { exact: true });
  await expect(field).toBeFocused();
  await field.fill(name);
  await field.press("Enter");
  const row = page.locator(".profile-select").filter({ hasText: name });
  await expect(row).toBeFocused();
  await row.press("Shift+F10");
  await page.getByRole("menuitem", { name: "Edit profile", exact: true }).press("Enter");
  await expect(field).toBeFocused();
  await field.fill(renamed);
  await field.press("Enter");
  await expect(row).toBeFocused();
  await expect(row).toContainText(renamed);
  const saved = (await state()).profiles.find((p) => p.name === renamed)!;
  await page.getByRole("button", { name: "Move to Trash", exact: true }).click();
  const confirm = page.getByRole("dialog", { name: `Move ${renamed} to Trash?` });
  await expect(confirm.getByRole("button", { name: "Keep profile" })).toBeFocused();
  await confirm.getByRole("button", { name: "Move to Trash", exact: true }).click();
  await expect(row).toHaveCount(0);
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  const restore = page.getByRole("button", { name: `Restore ${renamed} from Trash` });
  await restore.focus();
  await page.evaluate(() => {
    for (const detail of ["Notice one", "Notice two", "Notice three"]) {
      window.dispatchEvent(new CustomEvent("aperture:notice", { detail }));
    }
  });
  await page.clock.fastForward(13_000);
  await expect(restore).toBeFocused();
  await restore.press("Enter");
  await expect(row).toBeFocused();
  expect((await state()).profiles.find((p) => p.id === saved.id)?.trashedAt).toBeFalsy();
  await command({ type: "profile.delete", profileId: saved.id });
  await expect(row).toHaveCount(0);
  await page.keyboard.press("Control+k");
  await page.getByRole("combobox", { name: "Search pages" }).fill(renamed);
  await expect(page.getByRole("option", { name: new RegExp(renamed) })).toHaveCount(0);
});

test("filtering never silently changes the open profile or hides the scope of a bulk action", async ({
  page,
}) => {
  const { command } = api(page.request);
  const profiles = [];
  for (const name of ["Cedar", "Linen"]) {
    profiles.push(
      (await command({ type: "profile.create", input: { name: `${name} ${Date.now()}` } }))
        .profile!,
    );
  }
  const [cedar, linen] = profiles;
  try {
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    const row = (name: string) => page.locator(".profile-select").filter({ hasText: name });
    await row(linen.name).click();
    const check = (name: string) => page.getByRole("checkbox", { name: "Select " + name });
    await check(cedar.name).check();
    const search = page.getByLabel("Search profiles", { exact: true });
    await search.fill(cedar.name);
    await expect(
      page.locator(".filter-result [role=status]").filter({ hasText: linen.name }),
    ).toHaveText(`${linen.name} is open but hidden by filters.`);
    await expect(search).toBeFocused();
    await expect(row(cedar.name)).toHaveAttribute("aria-pressed", "false");
    await expect(
      page.getByRole("group", { name: `Profile actions for ${linen.name}` }),
    ).toBeVisible();
    await search.fill(linen.name);
    const bulk = page.getByRole("region", { name: "Bulk profile actions" });
    await expect(bulk).toContainText("1 hidden by filters");
    await expect(bulk.getByRole("status")).toContainText(cedar.name);
    await page.getByRole("button", { name: "Clear filters", exact: true }).click();
    await expect(row(linen.name)).toHaveAttribute("aria-pressed", "true");
    await bulk.getByLabel("Bulk action").selectOption("trash");
    await bulk.getByRole("button", { name: "Move selected to Trash" }).click();
    await check(linen.name).check();
    await check(linen.name).uncheck();
    await expect(bulk.getByRole("button", { name: "Confirm Move to Trash" })).toHaveCount(0);
    await expect(bulk.getByRole("button", { name: "Move selected to Trash" })).toBeVisible();
    await check(linen.name).check();
    await search.fill("No matching profile");
    await expect(bulk.getByRole("status")).toContainText("2 hidden by filters");
    await search.fill(linen.name);
    await bulk.getByRole("button", { name: "Deselect hidden" }).click();
    await expect(check(linen.name)).toBeChecked();
    await expect(bulk.getByRole("status")).toHaveCount(0);
    await page.getByRole("button", { name: "Clear filters", exact: true }).click();
    await expect(check(cedar.name)).not.toBeChecked();
  } finally {
    for (const p of profiles) await command({ type: "profile.delete", profileId: p.id });
  }
});

test("create a group from a profile draft without losing the name or saving the profile early", async ({
  page,
}) => {
  const { state, command } = api(page.request);
  const name = "Draft " + Date.now(),
    group = "Project " + Date.now();
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "New profile" });
  await editor.getByLabel("Profile name", { exact: true }).fill(name);
  const groups = editor.getByRole("combobox", { name: "Group", exact: true });
  await expect(groups.locator("option", { hasText: "New group…" })).toHaveCount(1);
  await groups.selectOption({ label: "New group…" });
  await editor.getByLabel("New group name", { exact: true }).fill(group);
  await editor.getByRole("button", { name: "Create group", exact: true }).click();
  await expect(groups.locator("option:checked")).toHaveText(group);
  await expect(editor.getByLabel("Profile name", { exact: true })).toHaveValue(name);
  expect((await state()).profiles.some((p) => p.name === name)).toBe(false);
  await editor.getByRole("button", { name: "Create profile", exact: true }).click();
  await expect(editor).toHaveCount(0);
  const saved = await state();
  const profile = saved.profiles.find((p) => p.name === name)!;
  const selected = saved.groups.find((g) => g.name === group)!;
  expect(profile.groupId).toBe(selected.id);
  await command({ type: "profile.delete", profileId: profile.id });
});
