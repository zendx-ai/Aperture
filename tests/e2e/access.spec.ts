import { api } from "./api";
import { expect, test } from "@playwright/test";
import { readFile } from "node:fs/promises";
import path from "node:path";

test("client setup explains every access level before connecting", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Connections", exact: true }).click();

  const setup = page.getByRole("region", { name: "Connect a client", exact: true });
  const scope = setup.getByRole("combobox", { name: "Client access level", exact: true });
  await expect(scope).toHaveValue("run");
  await expect(scope).toHaveAccessibleDescription(
    /Read.*View workspace state.*Run.*control browser sessions.*Admin.*manage profiles/i,
  );
  await expect(setup.getByText("View workspace state, observations and results.")).toBeVisible();
  await expect(setup.getByText(/Control browser sessions and execute saved Tasks/)).toBeVisible();
  await expect(
    setup.getByText(/Manage profiles, Task definitions and workspace data/),
  ).toBeVisible();
  await expect(setup.getByText(/keeps the token in a private file/)).toBeVisible();
  await expect(setup.getByText(/Copy and merge the configuration/)).toBeVisible();
  await expect(setup.getByText("aperture_workspace", { exact: true })).toBeVisible();
  await expect(setup.getByText(/Last used.*under Agent access/)).toBeVisible();
  await expect(setup.getByRole("button", { name: "Copy client configuration" })).toHaveCount(0);
});

test("connecting Claude Code shows a run-scoped configuration without its secret", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Connections", exact: true }).click();
  await page
    .getByRole("combobox", { name: "Agent client", exact: true })
    .selectOption("claude-code");
  await page.getByLabel("Project folder", { exact: true }).fill(path.resolve("."));
  const responsePromise = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/connection/tokens/clients") &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "Connect client", exact: true }).click();
  const response = await responsePromise;
  expect(response.ok()).toBe(true);
  const setup = await response.json();
  const secret = await readFile(setup.client.tokenFile, "utf8");
  expect(setup.client.scope).toBe("run");
  const configuration = page
    .locator(".code-block")
    .filter({ has: page.getByText("Client configuration", { exact: true }) })
    .locator("pre");
  await expect(configuration).toContainText("APERTURE_TOKEN_FILE");
  await expect(configuration).toContainText('"timeout": 120000');
  expect(await configuration.textContent()).not.toContain(secret);
  expect(JSON.stringify(setup)).not.toContain(secret);
  await expect(
    page.getByRole("button", { name: "Copy client configuration", exact: true }),
  ).toBeEnabled();
});

test("revocation errors refresh access state and diagnostics save the reviewed bytes", async ({
  page,
  playwright,
  baseURL,
}) => {
  // An agent client holds only its bearer token, never the operator's cookie.
  const request = await playwright.request.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Connections", exact: true }).click();
  await page.getByLabel("Connection name", { exact: true }).fill("Access recovery check");
  await page.getByRole("combobox", { name: "Access level", exact: true }).selectOption("read");
  await page.getByRole("button", { name: "Create token", exact: true }).click();
  const token = await page.getByLabel("New API token", { exact: true }).inputValue();
  expect(token.length).toBeGreaterThan(30);
  const denied = await api(request).commandResponse(
    { type: "settings.update", input: { maxSessions: 2 } },
    { headers: { Authorization: `Bearer ${token}` } },
  );
  expect(denied.status()).toBe(403);
  await page.route("**/api/connection/tokens/*/revoke", async (route) => {
    await route.fetch();
    await route.fulfill({
      status: 503,
      contentType: "application/json",
      body: JSON.stringify({ error: { message: "Credential revoked; work is still draining." } }),
    });
  });
  await page
    .getByRole("button", { name: "Revoke token for Access recovery check", exact: true })
    .click();
  await page.getByRole("button", { name: "Revoke token", exact: true }).click();
  await expect(
    page.locator(".access-token").filter({ hasText: "Access recovery check" }),
  ).toContainText("Revoked");
  await expect(page.getByLabel("New API token", { exact: true })).toHaveCount(0);
  const rejected = await request.get("/api/state", {
    headers: { Authorization: `Bearer ${token}` },
  });
  expect(rejected.status()).toBe(401);
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("button", { name: "Preview diagnostics", exact: true }).click();
  const preview = await page.getByLabel("Diagnostics preview", { exact: true }).textContent();
  const downloadEvent = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export diagnostics", exact: true }).click();
  const download = await downloadEvent;
  const path = await download.path();
  expect(path).not.toBeNull();
  expect(await readFile(path!, "utf8")).toBe(`${preview}\n`);
  expect(preview).not.toContain(token);
  await request.dispose();
});
