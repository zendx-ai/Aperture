import { expect, test } from "@playwright/test";
import type { WorkspaceState } from "../../src/shared/types";

test("settings disable idle expiry and new profiles use the configured engine and pacing", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = (await (await page.request.get("/api/state")).json()) as WorkspaceState;
  try {
    const defaults = await page.request.post("/api/command", {
      data: {
        type: "settings.update",
        input: { defaultEngine: "fingerprint", defaultInteraction: "natural" },
      },
    });
    expect(defaults.ok()).toBeTruthy();
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await expect(page.getByRole("combobox", { name: "Browser engine", exact: true })).toHaveValue(
      "fingerprint",
    );
    await expect(page.getByRole("combobox", { name: "Input pacing", exact: true })).toHaveValue(
      "natural",
    );
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    await page.getByLabel("Idle timeout · minutes", { exact: true }).fill("0");
    await page.getByRole("button", { name: "Save changes", exact: true }).click();
    await expect(page.getByText("Workspace settings saved.", { exact: true })).toBeVisible();
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(page.getByLabel("Idle timeout · minutes", { exact: true })).toHaveValue("0");
    await expect(
      page.getByText("Set to 0 to keep idle agent sessions open.", { exact: false }),
    ).toBeVisible();
  } finally {
    await page.request.post("/api/command", {
      data: { type: "settings.update", input: before.settings },
    });
  }
});

test("an unavailable configured engine stays selected and blocks creation until an available engine is chosen", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const before = (await (await page.request.get("/api/state")).json()) as WorkspaceState;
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
    const settings = await page.request.post("/api/command", {
      data: { type: "settings.update", input: { defaultEngine: "fingerprint" } },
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
    const blocked = (await (await page.request.get("/api/state")).json()) as WorkspaceState;
    expect(blocked.profiles.some((profile) => profile.name === createdName)).toBe(false);
    await engine.selectOption("chromium");
    await expect(dialog.getByRole("button", { name: "Create profile", exact: true })).toBeEnabled();
    await dialog.getByRole("button", { name: "Create profile", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    expect(createRequests).toBe(1);
    const after = (await (await page.request.get("/api/state")).json()) as WorkspaceState;
    expect(after.profiles.find((profile) => profile.name === createdName)?.engine).toBe("chromium");
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const connection = (await (await page.request.get("/api/connection")).json()) as {
      mcp: { command: string };
    };
    await expect(page.locator(".engine-install code")).toContainText(connection.mcp.command);
    await expect(page.locator(".engine-install code")).toContainText("setup-fingerprint");
  } finally {
    await page.unrouteAll({ behavior: "ignoreErrors" });
    const state = (await (await page.request.get("/api/state")).json()) as WorkspaceState;
    const created = state.profiles.find((profile) => profile.name === createdName);
    if (created)
      await page.request.post("/api/command", {
        data: { type: "profile.delete", profileId: created.id },
      });
    await page.request.post("/api/command", {
      data: { type: "settings.update", input: before.settings },
    });
  }
});
