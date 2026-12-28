import { expect, test, type Page } from "@playwright/test";
import { api, clickSessionControl } from "./api";

async function practiceDraft(page: Page) {
  page.setDefaultTimeout(15_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Tasks", exact: true }).click();
  await page.getByRole("button", { name: "Set up practice task" }).click();
  const name = `Practice review ${Date.now()}`;
  await page.getByLabel("Task name", { exact: true }).fill(name);
  const profileId = await page.getByRole("combobox", { name: "Profile", exact: true }).inputValue();
  return { name, profileId };
}

test("preview of the open page stays in the editor and a queued run identifies the busy profile", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { command, state } = api(page.request);
  const { name, profileId } = await practiceDraft(page);
  const session = (await command({ type: "session.start", profileId, display: "headless" }))
    .session!;
  try {
    const preview = page.getByRole("button", { name: "Preview open page" });
    await expect(preview).toBeVisible({ timeout: 15_000 });
    const [response] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.url().endsWith("/api/command") && r.request().postDataJSON()?.type === "task.preview",
      ),
      preview.click(),
    ]);
    expect(response.ok()).toBeTruthy();
    await expect(page.getByText("The workspace could not be displayed")).toHaveCount(0);
    const sample = page.locator(".task-preview");
    await expect(sample).toContainText("2 records");
    await expect(sample).toContainText("Desk lamp · 台灯");
    await expect(sample).toContainText("0.10");
    await expect(page.getByRole("button", { name: "New task", exact: true })).toBeInViewport({
      ratio: 1,
    });
    await expect(sample.getByRole("row").last()).toBeInViewport({ ratio: 1 });
    await expect(page.getByLabel("Task name", { exact: true })).toHaveValue(name);
    await page.getByRole("button", { name: "Save task", exact: true }).click();
    await page.getByRole("button", { name: "Run task", exact: true }).click();
    await expect(page.locator(".run-status")).toHaveText("queued");
    await expect(page.getByText(/This profile is open in another session/)).toBeVisible();
    await page.getByRole("button", { name: "Review session" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Browser");
    await clickSessionControl(
      page,
      page.getByRole("button", { name: "Stop", exact: true }),
      "session.stop",
    );
    await page.getByRole("button", { name: "Tasks", exact: true }).click();
    await expect(page.locator(".run-status")).toHaveText("completed", { timeout: 75_000 });
    await expect(page.locator(".run-table tbody tr")).toHaveCount(5);
  } finally {
    if ((await state()).sessions.some((s) => s.id === session.id && s.status === "running")) {
      await command({ type: "session.stop", sessionId: session.id });
    }
  }
});

test("the practice search can finish with a verified empty result under its default ready condition", async ({
  page,
}) => {
  await practiceDraft(page);
  const url = page.getByRole("textbox", { name: "Start URL", exact: true });
  await url.fill(`${await url.inputValue()}?q=nonexistent-item`);
  await page.getByRole("button", { name: "Save task", exact: true }).click();
  await page.getByRole("button", { name: "Run task", exact: true }).click();
  await expect(page.locator(".run-status")).toHaveText("completed", { timeout: 55_000 });
  await expect(page.getByText("The source reported no matches.")).toBeVisible();
  await expect(page.locator(".run-table tbody tr")).toHaveCount(0);
});
