import { expect, test } from "@playwright/test";
import type { CollectionSummary, CollectionRecord, WorkspaceState } from "../../src/shared/types";
import { api } from "./api";

function gate() {
  let release = () => {};
  const promise = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { promise, release };
}

test("the first state response connects during StrictMode effect replay", async ({ page }) => {
  const release = gate();
  let reads = 0;
  await page.route("**/api/state", async (route) => {
    if (++reads > 1) await release.promise;
    await route.continue();
  });
  try {
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  } finally {
    release.release();
    await page.unrouteAll({ behavior: "wait" });
  }
});

test("a state read started before a mutation never removes its result", async ({ page }) => {
  await page.route("**/api/events", (route) => route.abort());
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const held = gate();
  const release = gate();
  const settled = gate();
  let first = true;
  await page.route("**/api/state", async (route) => {
    if (!first) return route.continue();
    first = false;
    const response = await route.fetch();
    held.release();
    await release.promise;
    await route.fulfill({ response });
    settled.release();
  });
  const name = `Fenced profile ${Date.now()}`;
  try {
    await held.promise;
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await page.getByLabel("Profile name", { exact: true }).fill(name);
    await page.getByRole("button", { name: "Create profile", exact: true }).last().click();
    await expect(page.getByRole("dialog")).not.toBeVisible();
    const profile = page.getByRole("button", { name: new RegExp(`^${name}`) });
    await expect(profile).toBeVisible();
    await page.evaluate((name) => {
      const check = () => {
        const present = Array.from(document.querySelectorAll(".profile-row")).some((row) =>
          row.textContent?.includes(name),
        );
        if (!present) document.documentElement.dataset.fenceViolation = "true";
      };
      const observer = new MutationObserver(check);
      observer.observe(document.querySelector(".profile-pane")!, {
        childList: true,
        subtree: true,
      });
    }, name);
    release.release();
    await settled.promise;
    await expect(profile).toBeVisible();
    await expect
      .poll(() => page.evaluate(() => document.documentElement.dataset.fenceViolation ?? "false"))
      .toBe("false");
    await page.waitForResponse((response) => response.url().endsWith("/api/state"));
    await expect(profile).toBeVisible();
    expect(
      await page.evaluate(() => document.documentElement.dataset.fenceViolation),
    ).toBeUndefined();
  } finally {
    release.release();
    await page.unrouteAll({ behavior: "wait" });
    const client = api(page.request);
    const profile = (await client.state()).profiles.find((profile) => profile.name === name);
    if (profile) await client.command({ type: "profile.delete", profileId: profile.id });
  }
});

test("every inspector tab controls a mounted panel", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const service = api(page.request);
  const profile = (
    await service.command({ type: "profile.create", input: { name: "Inspector " + Date.now() } })
  ).profile!;
  try {
    await page.reload();
    const inspector = page.getByRole("complementary", { name: "Session inspector", exact: true });
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 960 });
      await expect(inspector.getByRole("tab")).toHaveCount(4);
      for (const tab of await inspector.getByRole("tab").all()) {
        const id = await tab.getAttribute("aria-controls");
        expect(id).toBeTruthy();
        await expect(page.locator(`#${id}`)).toHaveCount(1);
        await tab.click();
        await expect(page.locator(`#${id}`)).toBeVisible();
        await expect(inspector.getByRole("tabpanel")).toHaveCount(1);
      }
    }
  } finally {
    await service.command({ type: "profile.delete", profileId: profile.id });
  }
});

test("polling keeps the implicitly selected collection and its expanded records", async ({
  page,
}) => {
  const first: CollectionSummary = {
    id: "pinned-collection",
    name: "Initially selected collection",
    profileId: "collection-profile",
    query: "",
    recordCount: 151,
    completeness: "complete",
    terminationReason: "captured scope",
    expectedCount: 51,
    createdAt: "2026-10-05T00:00:00Z",
    updatedAt: "2026-10-05T01:00:00Z",
  };
  const second: CollectionSummary = {
    ...first,
    id: "updated-collection",
    name: "Another collection",
    recordCount: 0,
    updatedAt: "2026-10-05T00:00:00Z",
  };
  const records: CollectionRecord[] = Array.from({ length: 151 }, (_, index) => ({
    id: `record-${index}`,
    text: `Record ${index}`,
    sourceUrl: "https://example.com/records",
    capturedAt: "2026-10-05T00:00:00Z",
    href: null,
    parentId: null,
    query: "",
  }));
  await page.route("**/api/command", async (route) => {
    const command = route.request().postDataJSON();
    if (command.type !== "collection.records") return route.continue();
    const start = command.input?.cursor === "remaining" ? 100 : 0;
    await route.fulfill({
      json: {
        data: {
          collectionRecords: {
            items: records.slice(start, start + 100),
            nextCursor: start === 0 ? "remaining" : "",
            total: 151,
          },
        },
      },
    });
  });
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const state: WorkspaceState = await response.json();
    state.collections = [first, second];
    await route.fulfill({ response, json: state });
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await expect(page.getByRole("heading", { name: first.name, exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Load more", exact: true }).click();
  await expect(page.locator(".records-table tbody tr")).toHaveCount(151);
  second.updatedAt = "2026-10-05T02:00:00Z";
  const refresh = page.waitForResponse((response) => response.url().endsWith("/api/state"));
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await refresh;
  await expect(page.locator(".collection-select").first()).toContainText(second.name);
  await expect(page.getByRole("heading", { name: first.name, exact: true })).toBeVisible();
  await expect(page.locator(".records-table tbody tr")).toHaveCount(151);
  await page.getByRole("button", { name: /^Another collection/ }).click();
  await expect(page.getByRole("heading", { name: second.name, exact: true })).toBeVisible();
});

test("checkpoint restore names preserve code points within the server's UTF-16 limit", async ({
  page,
}) => {
  const cases = [
    { name: `${"a".repeat(90)}🧭tail`, expected: `${"a".repeat(90)} restored` },
    { name: `${"🧭".repeat(49)}xx`, expected: `${"🧭".repeat(45)} restored` },
    { name: `  ${"a".repeat(88)} 🧭`, expected: `${"a".repeat(88)} restored` },
    { name: `\u0085${"a".repeat(89)} 🧭`, expected: `${"a".repeat(89)} restored` },
    { name: "\ufeffa", expected: "\ufeffa restored" },
  ];
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const state: WorkspaceState = await response.json();
    state.checkpoints = cases.map(({ name }, index) => ({
      id: `restore-name-${index}`,
      profileId: `restore-profile-${index}`,
      profileName: name,
      engine: "chromium",
      createdAt: "2026-10-05T00:00:00Z",
      bytes: 0,
      integrity: "0".repeat(64),
      coverage: [],
      exclusions: [],
    }));
    await route.fulfill({ response, json: state });
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Checkpoints", exact: true }).click();
  for (const [index, { expected }] of cases.entries()) {
    await page
      .locator(".checkpoint-row")
      .nth(index)
      .getByRole("button", {
        name: "Restore as new profile",
        exact: true,
      })
      .click();
    const input = page.getByLabel("New profile name", { exact: true });
    await expect(input).toHaveValue(expected);
    const value = await input.inputValue();
    expect(value).not.toMatch(/[\uD800-\uDFFF]/u);
    expect(value.length).toBeLessThanOrEqual(100);
  }
});

test("narrow navigation reaches every page and returns to a usable profile list", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const service = api(page.request);
  const profile = (
    await service.command({ type: "profile.create", input: { name: "Filter reset " + Date.now() } })
  ).profile!;
  try {
    await page.setViewportSize({ width: 390, height: 844 });
    const pages = page.getByRole("combobox", { name: "Go to page" });
    const destinations = {
      windows: ".windows-page",
      attention: ".activity-page h2",
      tasks: ".task-list-item, .task-list-empty:not([role=status])",
      proxies: "[data-testid=add-proxy-button]",
      templates: ".library-toolbar .primary",
      checkpoints: ".checkpoint-create",
      trash: ".library-empty, .checkpoint-row",
      collections: ".library-empty, .collection-select",
      artifacts: ".library-empty, .artifact-table",
      operations: ".segmented-control",
      connections: "#connect-client-title",
      settings: "#settings-defaults",
      browser: ".profile-select",
    };
    for (const [id, ready] of Object.entries(destinations)) {
      await pages.selectOption(id);
      await expect(page.locator("main").locator(ready).first()).toBeVisible();
      const label = await pages.locator("option:checked").innerText();
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(
        label.replace(/ \(\d+\)$/, ""),
      );
      if (id === "connections" || id === "settings") {
        const jump = id === "connections" ? "Agent access" : "Browser engines";
        await page
          .locator(".section-jump")
          .getByRole("button", { name: jump, exact: true })
          .click();
        await expect(page.locator(".section-jump-target:focus")).toContainText(jump);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        390,
      );
    }
    await expect(
      page.getByRole("button", { name: "Practice workspace", exact: true }),
    ).toBeVisible();
    const search = page.getByRole("textbox", { name: "Search profiles" });
    await search.fill("unmatched-" + Date.now());
    await expect(page.getByText("No matching profiles")).toBeVisible();
    await page.getByRole("button", { name: "Clear filters", exact: true }).click();
    await expect(search).toHaveValue("");
    await expect(page.locator(".profile-select").filter({ hasText: profile.name })).toBeVisible();
  } finally {
    await service.command({ type: "profile.delete", profileId: profile.id });
  }
});

test("workspace defaults stay editable across section jumps and page changes", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.setViewportSize({ width: 390, height: 844 });
  const pages = page.getByRole("combobox", { name: "Go to page" });
  await pages.selectOption("settings");
  const idle = page.getByLabel("Idle timeout · minutes", { exact: true });
  const before = await idle.inputValue();
  const next = before === "10" ? "15" : "10";
  await idle.fill(next);
  await page.getByRole("button", { name: "Browser engines", exact: true }).click();
  await expect(page.getByRole("button", { name: "Save changes", exact: true })).toBeInViewport();
  await pages.selectOption("browser");
  await pages.selectOption("settings");
  await expect(idle).toHaveValue(next);
  await page.getByRole("button", { name: "Discard", exact: true }).click();
  await expect(idle).toHaveValue(before);
});

test("page search works from the keyboard without taking over an open editor", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  const trigger = page.getByRole("button", { name: "Pages & profiles", exact: true });
  const dialog = page.getByRole("dialog", { name: "Pages and profiles" });
  await trigger.click();
  const search = dialog.getByRole("combobox", { name: "Search pages" });
  await expect(search).toBeFocused();
  await expect(dialog.getByRole("option")).toHaveCount(13);
  await search.fill("unknown-page");
  await expect(dialog.getByRole("status")).toContainText("No pages match");
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();

  await page.keyboard.press("Meta+k");
  await search.fill("t");
  await search.press("ArrowDown");
  await expect(dialog.getByRole("option", { selected: true })).toHaveText("Tasks");
  await search.press("Enter");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Tasks");
  await expect(dialog).not.toBeVisible();
  await page.keyboard.press("Control+k");
  await search.fill("settings");
  await search.press("Enter");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Settings");
  await trigger.click();
  await search.fill("settings");
  await page.keyboard.press("Escape");
  await trigger.click();
  await expect(search).toHaveValue("");
  await expect(dialog.getByRole("option", { selected: true })).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("Escape");
  const idle = page.getByLabel("Idle timeout · minutes", { exact: true });
  await idle.press("Control+k");
  await expect(dialog).not.toBeVisible();
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  await page.getByRole("button", { name: "Close profile editor" }).press("Meta+k");
  await expect(dialog).not.toBeVisible();
  await expect(page.getByRole("dialog", { name: "New profile" })).toBeVisible();
});

test("profile and voice shortcuts keep edits while moving to the actual controls", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("button", { name: "Windows and voice", exact: true }).click();
  await page.getByRole("button", { name: "Open Windows", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Windows");
  await page.setViewportSize({ width: 360, height: 700 });
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "New profile" });
  const name = editor.getByRole("textbox", { name: "Profile name", exact: true });
  await name.fill("Review before use");
  const jump = editor.getByRole("navigation", { name: "Profile sections" });
  await jump.getByRole("button", { name: "Proxy & IP", exact: true }).click();
  const use = editor.getByRole("checkbox", { name: "Use a proxy for this profile", exact: true });
  await expect(use).toBeInViewport();
  await expect(use).not.toBeChecked();
  await expect(
    editor.getByRole("button", { name: "Create profile", exact: true }),
  ).toBeInViewport();
  await jump.getByRole("button", { name: "Details", exact: true }).click();
  await expect(name).toHaveValue("Review before use");
  await expect(name).toBeInViewport();
  await expect
    .poll(() => jump.evaluate((el) => el.scrollWidth - el.clientWidth))
    .toBeLessThanOrEqual(1);
  await editor.getByRole("button", { name: "Cancel", exact: true }).click();
});
