import { api } from "./api";
import { expect, test } from "@playwright/test";
import type { WorkspaceState } from "../../src/shared/types";
import { COMMAND_LIMITS } from "../../src/shared/limits";

test("settings disable idle expiry and new profiles use the configured engine and pacing", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = await api(page.request).state();
  try {
    const defaults = await api(page.request).commandResponse({
      type: "settings.update",
      input: { defaultEngine: "fingerprint", defaultInteraction: "natural" },
    });
    expect(defaults.ok()).toBeTruthy();
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await expect(page.getByRole("combobox", { name: "Browser engine", exact: true })).toHaveValue(
      "fingerprint",
    );
    await expect(
      page.getByRole("combobox", { name: "Default input pacing", exact: true }),
    ).toHaveValue("natural");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const idle = page.getByLabel("Idle timeout · minutes", { exact: true });
    await idle.fill("0");
    const refreshed = await api(page.request).commandResponse({
      type: "settings.update",
      input: { maxSessions: before.settings.maxSessions === 1 ? 2 : 1 },
    });
    expect(refreshed.ok()).toBeTruthy();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await expect(page.getByLabel("Maximum sessions", { exact: true })).toHaveValue(
      before.settings.maxSessions === 1 ? "2" : "1",
    );
    await expect(idle).toHaveValue("0");
    const inputs: unknown[] = [];
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/api/command", async (route) => {
      const command = route.request().postDataJSON();
      if (command.type !== "settings.update") return route.continue();
      inputs.push(command.input);
      const response = await route.fetch();
      await gate;
      await route.fulfill({ response });
    });
    const save = page.getByRole("button", { name: "Save changes", exact: true });
    await save.click();
    await expect(save).toBeDisabled();
    await idle.fill("1");
    await idle.fill("0");
    release();
    await expect(page.getByText("Workspace settings saved.", { exact: true })).toBeVisible();
    await expect(save).toBeEnabled();
    await expect(page.getByText("You have unsaved changes.", { exact: true })).toBeVisible();
    expect(inputs).toEqual([{ idleTimeoutMinutes: 0 }]);
    await page.unroute("**/api/command");
    await save.click();
    await expect(save).toBeDisabled();
    await expect(page.getByText("Your settings are up to date.", { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(page.getByLabel("Idle timeout · minutes", { exact: true })).toHaveValue("0");
    await expect(
      page.getByText("Set the idle timeout to 0 to keep idle agent sessions open.", {
        exact: false,
      }),
    ).toBeVisible();
  } finally {
    const { retention: _retention, ...settings } = before.settings;
    const restored = await api(page.request).commandResponse({
      type: "settings.update",
      input: settings,
    });
    expect(restored.ok(), await restored.text()).toBeTruthy();
  }
});

test("an unavailable configured engine stays selected and blocks creation until an available engine is chosen", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = await api(page.request).state();
  const createdName = `Explicit engine choice ${Date.now()}`;
  let createRequests = 0;
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      request.url().endsWith("/api/command") &&
      request.postDataJSON()?.type === "profile.create"
    )
      createRequests++;
  });
  try {
    const settings = await api(page.request).commandResponse({
      type: "settings.update",
      input: { defaultEngine: "fingerprint" },
    });
    expect(settings.ok()).toBeTruthy();
    await page.route("**/api/state", async (route) => {
      const response = await route.fetch();
      const state = (await response.json()) as WorkspaceState;
      state.engines = state.engines.map((engine) =>
        engine.id === "fingerprint"
          ? {
              ...engine,
              available: false,
              reason: "Fingerprint engine is unavailable in this test.",
            }
          : engine,
      );
      await route.fulfill({ response, json: state });
    });
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "New profile" });
    const engine = dialog.getByRole("combobox", { name: "Browser engine", exact: true });
    await dialog.getByRole("textbox", { name: "Profile name", exact: true }).fill(createdName);
    await expect(engine).toHaveValue("fingerprint");
    await expect(
      dialog.getByText("Fingerprint engine is unavailable in this test.", { exact: true }),
    ).toBeVisible();
    await expect(
      dialog.getByText(
        "Choose an available engine or install the selected engine before creating this profile.",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(
      dialog.getByRole("button", { name: "Create profile", exact: true }),
    ).toBeDisabled();
    await dialog.locator("form").evaluate((form: HTMLFormElement) => form.requestSubmit());
    await expect(dialog.getByRole("alert")).toContainText("Choose an available engine");
    expect(createRequests).toBe(0);
    const blocked = await api(page.request).state();
    expect(blocked.profiles.some((profile) => profile.name === createdName)).toBe(false);
    await engine.selectOption("chromium");
    await expect(dialog.getByRole("button", { name: "Create profile", exact: true })).toBeEnabled();
    await dialog.getByRole("button", { name: "Create profile", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    expect(createRequests).toBe(1);
    const after = await api(page.request).state();
    expect(after.profiles.find((profile) => profile.name === createdName)?.engine).toBe("chromium");
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const connection = (await (await page.request.get("/api/connection")).json()) as {
      mcp: { command: string };
      setup: { fingerprint: string };
    };
    const setup = page.locator(".engine-install code").filter({ hasText: " setup-fingerprint" });
    await expect(setup).toHaveText(connection.setup.fingerprint);
    await expect(setup).toContainText("APERTURE_DATA_DIR=");
    await expect(setup).toContainText("setup-fingerprint");
  } finally {
    await page.unrouteAll({ behavior: "ignoreErrors" });
    const state = await api(page.request).state();
    const created = state.profiles.find((profile) => profile.name === createdName);
    if (created)
      await api(page.request).commandResponse({ type: "profile.delete", profileId: created.id });
    const { retention: _retention, ...settings } = before.settings;
    const restored = await api(page.request).commandResponse({
      type: "settings.update",
      input: settings,
    });
    expect(restored.ok(), await restored.text()).toBeTruthy();
  }
});

test("an invalid saved limit keeps Settings reachable and prevents new starts", async ({
  page,
}) => {
  const before = await api(page.request).state();
  let invalid = true;
  const saved: unknown[] = [];
  await page.route("**/api/state", async (route) => {
    if (!invalid) return route.continue();
    const response = await route.fetch();
    const state = (await response.json()) as WorkspaceState;
    // A positive but invalid limit would enable starts if a control trusted it.
    const invalidLimit = COMMAND_LIMITS.maxSessions + 1;
    state.settings.maxSessions = invalidLimit;
    if (!state.capacity) throw new Error("Missing capacity snapshot.");
    state.capacity = { ...state.capacity, unavailable: true, max: invalidLimit, available: 0 };
    await route.fulfill({ response, json: state });
  });
  await page.route("**/api/command", async (route) => {
    const command = route.request().postDataJSON();
    if (command.type === "settings.update") {
      saved.push(command.input);
      invalid = false;
    }
    await route.continue();
  });
  await page.goto("/");
  const review = page.getByRole("button", { name: "Review session limit", exact: true });
  await expect(review).toBeVisible({ timeout: 30_000 });
  await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeDisabled();
  await page.getByRole("button", { name: "Windows", exact: true }).click();
  await expect(page.getByRole("heading", { name: /Live windows/ })).toBeVisible();
  await expect(page.getByText(/^At capacity/)).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeDisabled();
  await review.click();
  const limit = page.getByLabel("Maximum sessions", { exact: true });
  await expect(limit).toBeFocused();
  await expect(limit).toHaveValue("");
  expect(saved).toEqual([]);
  await limit.fill(String(before.settings.maxSessions));
  await page.getByRole("button", { name: "Save changes", exact: true }).click();
  await expect(review).not.toBeVisible();
  expect(saved).toEqual([{ maxSessions: before.settings.maxSessions }]);
  await expect(page.getByLabel("Idle timeout · minutes", { exact: true })).toHaveValue(
    String(before.settings.idleTimeoutMinutes),
  );
});
