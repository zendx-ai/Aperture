import { expect, test } from "@playwright/test";
import { api } from "./api";

test("a slow Quick session keeps its pending control local", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  const state = await api(page.request).state();
  let release = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/command", async (route) => {
    if (route.request().postDataJSON().type !== "session.quick") return route.continue();
    await gate;
    return route.fulfill({ json: { data: {}, state } });
  });
  await page.clock.install();
  try {
    await page.getByRole("button", { name: "Quick session", exact: true }).click();
    await page.clock.fastForward(30_100);
    const pending = page.getByRole("button", { name: "Starting browser…", exact: true });
    await expect(pending).toContainText("Still working");
    await expect(pending).toBeDisabled();
    release();
    await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeEnabled();
  } finally {
    release();
  }
});

test("a pending control says Still working after 30 seconds and waits for its command", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  const profile = (
    await api(page.request).command({
      type: "profile.create",
      input: { name: `Slow command ${Date.now()}` },
    })
  ).profile!;
  await page.reload();
  await expect(
    page.getByRole("button", { name: `Start ${profile.name}`, exact: true }),
  ).toBeVisible();
  let release = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const state = await api(page.request).state();
  await page.route("**/api/command", async (route) => {
    const command = route.request().postDataJSON();
    if (command.type !== "session.start") return route.continue();
    await gate;
    return route.fulfill({ json: { data: {}, state } });
  });
  await page.locator(".profile-select").filter({ hasText: profile.name }).click();
  await page.clock.install();
  try {
    await page.getByRole("button", { name: `Start ${profile.name}`, exact: true }).click();
    await page.clock.fastForward(30_100);
    const pending = page.locator(".desk-heading button").filter({ hasText: "Still working" });
    await expect(pending).toBeDisabled();
    await expect(page.getByText(/request timed out/i)).toHaveCount(0);
    release();
    await expect(
      page.getByRole("button", { name: "Start session", exact: true }).first(),
    ).toBeEnabled();
  } finally {
    release();
  }
});

test("recording frame loss is visible and unknown capability IDs have distinct keys", async ({
  page,
}) => {
  const keyErrors: string[] = [];
  page.on("console", (message) => {
    if (/same key|unique.*key/i.test(message.text())) keyErrors.push(message.text());
  });
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const state = await response.json();
    state.artifacts = [
      {
        id: "lost-frames",
        name: "Retained recording",
        kind: "recording",
        profileId: null,
        mimeType: "video/webm",
        bytes: 120,
        createdAt: "2026-10-10T00:00:00Z",
        skippedFrames: 3,
      },
    ];
    state.engines[0].capabilities = ["future-capability-one", "future-capability-two"];
    return route.fulfill({ response, json: state });
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  await page.getByRole("button", { name: "Artifacts", exact: true }).click();
  await expect(page.getByText("recording · 3 frames skipped", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(page.getByText("Additional capability", { exact: true })).toHaveCount(2);
  expect(keyErrors).toEqual([]);
});

test("an unchanged collection summary does not reread its records on state polls", async ({
  page,
}) => {
  await page.route("**/api/events", (route) => route.abort());
  let reads = 0;
  let updatedAt = "2026-10-10T00:00:00Z";
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const state = await response.json();
    state.collections = [
      {
        id: "unchanged",
        name: "Unchanged research",
        profileId: "profile",
        query: "query",
        recordCount: 1,
        completeness: "partial",
        terminationReason: "Visible page",
        expectedCount: null,
        createdAt: updatedAt,
        updatedAt,
      },
    ];
    return route.fulfill({ response, json: state });
  });
  await page.route("**/api/command", async (route) => {
    if (route.request().postDataJSON().type !== "collection.records") return route.continue();
    reads++;
    return route.fulfill({
      json: {
        data: {
          collectionRecords: {
            items: [
              {
                id: "row",
                text: "Retained row",
                href: null,
                sourceUrl: "https://example.com",
                capturedAt: updatedAt,
                query: "query",
              },
            ],
            nextCursor: "",
            total: 1,
          },
        },
      },
    });
  });
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  await page.getByRole("button", { name: "Collections", exact: true }).click();
  await expect(page.getByText("Retained row", { exact: true })).toBeVisible();
  const loaded = reads;
  await page.waitForTimeout(5500);
  expect(reads).toBe(loaded);
  updatedAt = "2026-10-10T00:01:00Z";
  await expect.poll(() => reads).toBeGreaterThan(loaded);
});
