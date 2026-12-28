import { testOrigin, alternateOrigin } from "./endpoint";
import { api } from "./api";
import { expect, test } from "@playwright/test";

test("pacing is temporary, website preferences persist, and control changes restore rules", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = await api(page.request).state();
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const { command } = api(page.request);
  const name = `Pacing ${Date.now()}`;
  let profileId: string | undefined;
  let sessionId: string | undefined;
  try {
    await command({
      type: "settings.update",
      input: { defaultEngine: "chromium", defaultInteraction: "instant", inputRules: [] },
    });
    await page.reload();
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await page.getByLabel("Profile name", { exact: true }).fill(name);
    await page.getByLabel("Start page", { exact: true }).fill(`${testOrigin}/lab`);
    await expect(page.getByLabel("Default input pacing", { exact: true })).toHaveValue("instant");
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Create profile", exact: true })
      .click();
    await expect(page.getByRole("dialog")).not.toBeVisible();
    let state = await api(page.request).state();
    const original = state.profiles.find((profile) => profile.name === name)!;
    profileId = original.id;
    await page.getByRole("button", { name: `Start ${name}`, exact: true }).click();
    await expect(page.getByText("You have control", { exact: true })).toBeVisible({
      timeout: 30000,
    });
    const choice = page.getByLabel("Input pacing", { exact: true });
    const effective = page.getByLabel("Effective input pacing", { exact: true });
    await expect(choice).toHaveValue("rules");
    await expect(effective).toHaveText(/Fast.*profile default/);
    state = await api(page.request).state();
    sessionId = state.sessions.find((session) => session.profileId === profileId)!.id;

    await choice.selectOption("natural");
    await expect(effective).toHaveText(/Natural.*temporary override/);
    await page.getByRole("button", { name: "Remember for this site", exact: true }).click();
    const ruleEditor = page.locator("#current-website-rule");
    await expect(ruleEditor.getByText("127.0.0.1", { exact: true })).toBeVisible();
    await expect(ruleEditor.getByLabel("Website pacing", { exact: true })).toHaveValue("natural");
    await expect(ruleEditor.getByLabel("Also apply to subdomains")).not.toBeChecked();
    await expect(ruleEditor).toContainText("Applies across profiles");
    await command({
      type: "session.act",
      sessionId,
      action: { type: "navigate", url: `${alternateOrigin}/lab` },
    });
    await expect(page.getByLabel("Browser address", { exact: true })).toHaveValue(
      `${alternateOrigin}/lab`,
    );
    await expect(ruleEditor.getByText("127.0.0.1", { exact: true })).toBeVisible();
    await ruleEditor.getByRole("button", { name: "Save website rule", exact: true }).click();
    await expect(ruleEditor).not.toBeVisible();
    await expect(choice).toHaveValue("natural");
    await command({
      type: "session.act",
      sessionId,
      action: { type: "navigate", url: `${testOrigin}/lab` },
    });
    await choice.selectOption("rules");
    await expect(effective).toHaveText(/Natural.*website rule/);

    await choice.selectOption("instant");
    await expect(effective).toHaveText(/Fast.*temporary override/);
    await command({
      type: "session.act",
      sessionId,
      action: { type: "navigate", url: `${alternateOrigin}/lab` },
    });
    await expect(effective).toHaveText(/Fast.*temporary override/);
    await choice.selectOption("rules");
    await expect(effective).toHaveText(/Fast.*profile default/);
    await command({
      type: "session.act",
      sessionId,
      action: { type: "navigate", url: `${testOrigin}/lab` },
    });
    await expect(effective).toHaveText(/Natural.*website rule/);

    await choice.focus();
    await choice.press("f");
    await choice.press("Enter");
    await expect(choice).toHaveValue("instant");
    await expect(effective).toHaveText(/Fast.*temporary override/);
    await command({ type: "session.release", sessionId });
    await expect(choice).toBeDisabled();
    await expect(choice).toHaveValue("rules");
    await expect(effective).toHaveText(/Natural.*website rule/);
    await command({ type: "session.takeover", sessionId });
    await expect(choice).toBeEnabled();

    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page
      .getByRole("button", { name: new RegExp(`^${name}`) })
      .first()
      .click();
    await expect(page.getByLabel("Effective input pacing", { exact: true })).toHaveText(
      /Natural.*website rule/,
    );
    state = await api(page.request).state();
    const unchanged = state.profiles.find((profile) => profile.id === profileId)!;
    expect(unchanged.interaction).toBe("instant");
    expect(unchanged.seed).toBe(original.seed);
    expect(unchanged.proxyId).toEqual(original.proxyId);
    expect(unchanged.engine).toBe(original.engine);
    expect(state.sessions.find((session) => session.id === sessionId)?.status).toBe("running");
    expect(errors).toEqual([]);
  } finally {
    if (sessionId) await api(page.request).commandResponse({ type: "session.stop", sessionId });
    if (profileId) await api(page.request).commandResponse({ type: "profile.delete", profileId });
    const { retention: _retention, ...settings } = before.settings;
    const restored = await api(page.request).commandResponse({
      type: "settings.update",
      input: settings,
    });
    expect(restored.ok(), await restored.text()).toBeTruthy();
  }
});

test("website rules accept pasted addresses, explain errors, and remain editable by keyboard", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = await api(page.request).state();
  try {
    const reset = await api(page.request).commandResponse({
      type: "settings.update",
      input: { inputRules: [] },
    });
    expect(reset.ok()).toBeTruthy();
    await page.reload();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const section = page.getByRole("region", { name: "Website rules", exact: true });
    await expect(section).toContainText("No website rules yet");
    const add = section.getByRole("button", { name: "Add website rule", exact: true });
    await add.click();
    const website = section.getByRole("textbox", { name: "Website", exact: true });
    await expect(website).toBeFocused();
    await website.fill("*.example.test");
    await website.press("Enter");
    await expect(section.getByRole("alert")).toContainText(/hostname|wildcard/i);
    await expect(website).toHaveAttribute("aria-invalid", "true");
    await website.fill("https://SHOP.example.test/products?unused=1");
    await section.getByLabel("Website pacing", { exact: true }).selectOption("natural");
    await section.getByLabel("Also apply to subdomains").check();
    await website.press("Enter");
    await expect(
      section.getByRole("button", { name: "Edit rule for shop.example.test" }),
    ).toBeVisible();
    await expect(add).toBeFocused();
    await page.reload();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(section.getByText("shop.example.test", { exact: true })).toBeVisible();
    await expect(section.getByText("Includes subdomains", { exact: true })).toBeVisible();
    await section.getByRole("button", { name: "Edit rule for shop.example.test" }).click();
    await expect(website).toHaveValue("shop.example.test");
    await section.getByLabel("Website pacing", { exact: true }).selectOption("instant");
    await section.getByLabel("Also apply to subdomains").uncheck();
    await website.press("Enter");
    const state = await api(page.request).state();
    expect(state.settings.inputRules).toEqual([
      { hostname: "shop.example.test", mode: "instant", includeSubdomains: false },
    ]);
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(
      section.getByRole("button", { name: "Remove rule for shop.example.test" }),
    ).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(
      true,
    );
    await section.getByRole("button", { name: "Remove rule for shop.example.test" }).click();
    await expect(section).toContainText("No website rules yet");
    await expect(add).toBeFocused();
  } finally {
    const { retention: _retention, ...settings } = before.settings;
    const restored = await api(page.request).commandResponse({
      type: "settings.update",
      input: settings,
    });
    expect(restored.ok(), await restored.text()).toBeTruthy();
  }
});
