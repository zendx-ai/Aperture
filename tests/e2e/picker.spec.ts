import { expect, test } from "@playwright/test";
import { createServer } from "node:http";
import { api } from "./api";

test("element picker selects row container from preview without clicking target page until task save", async ({
  page,
}) => {
  let targetClicks = 0;
  const fixture = createServer((req, res) => {
    if (req.url === "/clicked") {
      targetClicks += 1;
      res.writeHead(204).end();
      return;
    }
    res.setHeader("Content-Type", "text/html");
    res.end(`<!doctype html><style>
      body{margin:0;padding:24px;font-family:sans-serif}
      .card{display:block;padding:12px;margin:8px 0;background:#eceff1;border:1px solid #bbb}
      .card-name{font-size:18px;font-weight:bold;display:inline-block}
    </style>
    <div id="catalog" onclick="fetch('/clicked')">
      <article class="card"><span class="card-name">Alpha Item</span></article>
      <article class="card"><span class="card-name">Beta Item</span></article>
      <article class="card"><span class="card-name">Gamma Item</span></article>
      <article class="card"><span class="card-name">Delta Item</span></article>
    </div>`);
  });
  await new Promise<void>((resolve) => fixture.listen(0, "127.0.0.1", resolve));
  const addr = fixture.address();
  if (!addr || typeof addr === "string") throw new Error("Fixture server failed");
  const baseUrl = `http://127.0.0.1:${addr.port}`;
  const origin = new URL(baseUrl).origin;
  const workspace = api(page.request);

  let profileId = "";
  let sessionId = "";
  let taskId = "";
  try {
    const created = await workspace.command({
      type: "profile.create",
      input: { name: `Picker Profile ${Date.now()}`, startUrl: baseUrl },
    });
    profileId = created.profile!.id;
    const started = await workspace.command({
      type: "session.start",
      profileId,
      display: "headless",
    });
    sessionId = started.session!.id;

    await page.goto("/");
    await page.getByRole("button", { name: "Tasks" }).click();
    await page.getByRole("button", { name: "New task" }).click();
    await page.getByLabel("Task name").fill(`Picked Task ${Date.now()}`);
    await page.getByRole("combobox", { name: "Profile", exact: true }).selectOption(profileId);
    await page.getByRole("textbox", { name: "Start URL" }).fill(baseUrl);
    await page.getByRole("textbox", { name: /Allowed origins/i }).fill(origin);

    const pickRows = page.getByRole("button", { name: "Pick element" });
    await pickRows.click();
    const modal = page.getByRole("dialog", { name: "Element picker" });
    await expect(modal).toBeInViewport({ ratio: 1 });
    await expect(modal.locator(":focus")).toHaveCount(1);
    await page.keyboard.press("Escape");
    await expect(modal).toHaveCount(0);
    await expect(pickRows).toBeFocused();
    await pickRows.click();
    const previewImg = modal.getByAltText("Element picker preview");
    await expect(previewImg).toBeVisible({ timeout: 15_000 });
    const keyboardPicker = modal.getByRole("button", { name: "Inspect a point in the preview" });
    await keyboardPicker.focus();
    // The first card spans approximately 3–10% of this fixture's height.
    for (let i = 0; i < 9; i++) await keyboardPicker.press("ArrowUp");
    for (let i = 0; i < 8; i++) await keyboardPicker.press("ArrowLeft");
    await keyboardPicker.press("Enter");
    await expect(modal.getByText("4 rows")).toBeVisible();
    expect(targetClicks).toBe(0);
    await page.keyboard.press("Escape");
    await expect(pickRows).toBeFocused();
    await pickRows.click();
    await expect(previewImg).toBeVisible({ timeout: 15_000 });
    const box = await previewImg.boundingBox();
    if (!box) throw new Error("Preview image has no bounding box");
    // Click over the first rendered card near upper-left of the page.
    await previewImg.click({
      position: { x: Math.round(box.width * 0.1), y: Math.round(box.height * 0.06) },
    });
    await expect(modal.getByRole("heading", { name: "Repeating row containers" })).toBeVisible();
    await expect(modal.getByText("4 rows")).toBeVisible();
    await modal.getByRole("button", { name: "Use row container" }).first().click();
    await expect(modal).toHaveCount(0);

    // No task is saved yet until clicking Save task, and target page received 0 clicks.
    const beforeSave = await workspace.command({ type: "task.list" });
    expect(beforeSave.tasks?.items.filter((t) => t.profileId === profileId)).toHaveLength(0);
    expect(targetClicks).toBe(0);

    await page.getByRole("button", { name: "Save task" }).click();
    await expect(page.getByRole("button", { name: "Edit" })).toBeVisible({ timeout: 15_000 });
    const listed = await workspace.command({ type: "task.list" });
    const saved = listed.tasks!.items.find((t) => t.profileId === profileId);
    expect(saved).toBeTruthy();
    taskId = saved!.id;
    const loaded = await workspace.command({ type: "task.get", taskId });
    expect(loaded.task?.config.collection.rows).toMatchObject({ selector: expect.any(String) });
    expect(targetClicks).toBe(0);
  } finally {
    if (sessionId) await workspace.command({ type: "session.stop", sessionId });
    if (taskId) {
      const latest = await workspace.command({ type: "task.get", taskId });
      if (!latest.task?.archived) {
        await workspace.command({
          type: "task.archive",
          taskId,
          input: { expectedRevision: latest.task!.revision, archived: true },
          requestId: `arch-${Date.now()}`,
        });
      }
      await workspace.command({ type: "task.delete", taskId });
    }
    if (profileId) await workspace.command({ type: "profile.delete", profileId });
    await new Promise<void>((res, rej) => fixture.close((e) => (e ? rej(e) : res())));
  }
});
