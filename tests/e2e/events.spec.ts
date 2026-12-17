import { expect, test } from "@playwright/test";
import { api } from "./api";

test("live workspace events replace background polling and fall back cleanly when unavailable", async ({
  page,
}) => {
  const workspace = api(page.request);
  const name = `SSE Profile ${Date.now()}`;
  let profileId = "";

  try {
    let stateRequests = 0;
    let sawEventsStream = false;
    page.on("request", (req) => {
      if (req.url().endsWith("/api/state")) stateRequests += 1;
      if (req.url().endsWith("/api/events")) sawEventsStream = true;
    });

    const eventsOpened = page.waitForResponse(
      (res) => res.url().endsWith("/api/events") && res.status() === 200,
    );
    await page.goto("/");
    await expect(page.getByRole("navigation")).toBeVisible();
    await eventsOpened;
    expect(sawEventsStream).toBe(true);

    // Wait briefly for initial SSE ready + any initial state read to settle, then verify zero interval polls.
    await page.waitForTimeout(500);
    stateRequests = 0;
    await page.waitForTimeout(3200);
    expect(stateRequests).toBe(0);

    // Out-of-band workspace mutation updates the UI via SSE (profile + session start).
    const created = await workspace.command({
      type: "profile.create",
      input: { name, startUrl: "https://example.test" },
    });
    profileId = created.profile!.id;
    // An external profile creation must not steal an existing selection.
    const profile = page.locator(".profile-select").filter({ hasText: name });
    await expect(profile).toBeVisible({ timeout: 5000 });
    await profile.click();
    await expect(page.getByRole("heading", { name })).toBeVisible({ timeout: 5000 });

    const started = await workspace.command({
      type: "session.start",
      profileId,
      display: "headless",
    });
    const sessionId = started.session?.id ?? "";
    try {
      await expect(page.getByText(/Running|Headless/i).first()).toBeVisible({ timeout: 5000 });
    } finally {
      if (sessionId) {
        await workspace.command({ type: "session.stop", sessionId }).catch(() => {});
      }
    }

    // When /api/events fails, 2.5s fallback polling resumes automatically.
    await page.route("**/api/events", (route) => route.abort());
    await page.reload();
    await expect(profile).toBeVisible();
    await profile.click();
    await expect(page.getByRole("heading", { name })).toBeVisible();
    await page.waitForTimeout(400);
    stateRequests = 0;
    await page.waitForTimeout(3100);
    expect(stateRequests).toBeGreaterThanOrEqual(1);
    await page.unroute("**/api/events");
  } finally {
    if (profileId) {
      await workspace.command({ type: "profile.delete", profileId }).catch(() => {});
    }
  }
});
