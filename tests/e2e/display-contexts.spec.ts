import { expect, test } from "@playwright/test";
import { api } from "./api";

// Written for the parent's headless batch. Confirming Reopen would create a
// headed native window, so this test exercises the confirmation and cancels it.
test("headless sessions show measured geometry and an explicit Reopen confirmation", async ({
  page,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible();
  const service = api(page.request);
  const profile = (
    await service.command({
      type: "profile.create",
      input: { name: `Display ${Date.now()}`, viewport: { width: 1280, height: 720 } },
    })
  ).profile!;
  const session = (
    await service.command({ type: "session.start", profileId: profile.id, display: "headless" })
  ).session!;
  try {
    expect(session.display).toBe("headless");
    expect(session.geometry?.verified).toBe(true);
    await page.reload();
    await page.locator(".profile-select").filter({ hasText: profile.name }).click();
    await expect(
      page.getByRole("button", { name: "Reopen in a window", exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "Reopen in a window", exact: true }).click();
    const confirmation = page.getByRole("group", { name: "Confirm browser reopen" });
    await expect(confirmation).toContainText("Open pages and unsaved form input may be lost");
    await confirmation.getByLabel("Display after reopen").selectOption("background");
    await expect(confirmation).toContainText("Page-created popups may bring Chrome forward");
    await confirmation.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(confirmation).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Show window", exact: true })).toHaveCount(0);
    expect((await service.state()).sessions.find((item) => item.id === session.id)?.status).toBe(
      "running",
    );
  } finally {
    await service.command({ type: "session.stop", sessionId: session.id });
    await service.command({ type: "profile.delete", profileId: profile.id });
  }
});
