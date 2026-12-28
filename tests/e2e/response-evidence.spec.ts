import { expect, test, type Locator } from "@playwright/test";
import { once } from "node:events";
import { createServer } from "node:http";
import type { CommandResult } from "../../src/shared/types";
import { api } from "./api";

test("a Task saves public response evidence and reviews both pages offline", async ({ page }) => {
  test.setTimeout(180_000);
  page.setDefaultTimeout(15_000);

  const fixtureId = crypto.randomUUID();
  const taskName = `Response evidence Task ${fixtureId}`;
  const firstTitle = "Synthetic amber catalogue";
  const nextTitle = "Synthetic indigo catalogue";
  const nextLabel = "Read the indigo catalogue";
  const missingLabel = "Read the uncaptured catalogue";
  const scriptMarker = "synthetic-archive-script-executed";
  const requests: string[] = [];
  const fixture = createServer((request, response) => {
    const path = request.url ?? "";
    requests.push(path);
    if (path === "/script-probe") {
      response.writeHead(204, { "Cache-Control": "no-store" }).end();
      return;
    }
    if (!["/start", "/next", "/uncaptured"].includes(path)) {
      response.writeHead(404).end();
      return;
    }
    const title = path === "/start" ? firstTitle : path === "/next" ? nextTitle : missingLabel;
    const links =
      path === "/start"
        ? `<a rel="next" href="/next">${nextLabel}</a>
           <a href="/uncaptured">${missingLabel}</a>
           <script>
             document.documentElement.dataset.evidenceProbe = "${scriptMarker}";
             fetch("http://127.0.0.1:${request.socket.localPort}/script-probe", { mode: "no-cors" });
           </script>`
        : "";
    response.writeHead(200, {
      "Content-Type": "text/html; charset=utf-8",
      "Cache-Control": "public",
    });
    response.end(`<!doctype html><html lang="en"><head><title>Evidence fixture</title>
      <link rel="icon" href="data:,"></head><body><main>
      <article><h2>${title}</h2></article>${links}</main></body></html>`);
  });
  fixture.listen(0, "127.0.0.1");
  await once(fixture, "listening");

  const service = api(page.request);
  const submit = async (type: "task.save" | "run.start", control: Locator) => {
    const [response] = await Promise.all([
      page.waitForResponse(
        (reply) =>
          reply.url().endsWith("/api/command") && reply.request().postDataJSON()?.type === type,
      ),
      control.click(),
    ]);
    expect(response.ok(), await response.text()).toBe(true);
    return ((await response.json()) as CommandResult).data;
  };
  let profileId: string | undefined;
  let taskId: string | undefined;
  let runId: string | undefined;
  try {
    const address = fixture.address();
    if (!address || typeof address === "string") throw new Error("Fixture did not bind TCP");
    const origin = `http://127.0.0.1:${address.port}`;
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    profileId = (
      await service.command({
        type: "profile.create",
        input: {
          name: `Response evidence Chromium ${fixtureId}`,
          engine: "chromium",
          startUrl: "about:blank",
        },
      })
    ).profile!.id;
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    await page.getByRole("button", { name: "Tasks", exact: true }).click();
    await page.getByRole("button", { name: "New task", exact: true }).click();
    await page.getByLabel("Task name", { exact: true }).fill(taskName);
    await page.getByRole("combobox", { name: "Profile", exact: true }).selectOption(profileId);
    await page.getByLabel("Start URL", { exact: true }).fill(`${origin}/start`);
    await expect(page.getByRole("textbox", { name: /^Allowed origins/ })).toHaveValue(origin);
    await page.getByRole("textbox", { name: /^Row selector/ }).fill("main article");
    await page.getByRole("button", { name: "Add field", exact: true }).click();
    await page.getByLabel("Field 1 name", { exact: true }).fill("title");
    await page.getByRole("checkbox", { name: "Stable key", exact: true }).check();
    await page.getByRole("combobox", { name: "Next page", exact: true }).selectOption("next-link");
    await page.getByRole("textbox", { name: /^Next control selector/ }).fill("a[rel=next]");
    const evidenceMode = page.getByRole("combobox", {
      name: "Response evidence mode",
      exact: true,
    });
    await expect(evidenceMode).toHaveValue("off");
    await evidenceMode.selectOption({ label: "Document bodies" });
    const save = page.getByRole("button", { name: "Save task", exact: true });
    await page.getByRole("button", { name: "Advanced JSON / import" }).click();
    const editor = page.getByRole("textbox", { name: /^Full task configuration/ });
    const source = await editor.inputValue();
    await editor.fill(source.replace('"enabled": true', '"enabled": false, "enabled": true'));
    await save.click();
    await expect(
      page.getByText(/Configuration JSON contains a duplicate object key/),
    ).toBeVisible();
    await page.getByRole("button", { name: "Discard JSON changes" }).click();
    taskId = (await submit("task.save", save)).task!.id;
    const start = page.getByRole("button", { name: "Run and archive evidence", exact: true });
    runId = (await submit("run.start", start)).run!.id;

    const status = page.locator(".run-status");
    await expect(status).toHaveText(/^(completed|waiting human|failed|cancelled|uncertain)$/, {
      timeout: 120_000,
    });
    await expect(status).toHaveText("completed");
    const archive = page.getByRole("region", { name: "Response evidence archive" });
    await expect(archive.getByText("Response evidence saved", { exact: true })).toBeVisible();
    const { run } = await service.command({ type: "run.get", runId, omitState: true });
    expect(run?.result.archive).toMatchObject({ status: "saved", records: 2, complete: 2 });
    await expect(archive.getByText("2 complete bodies", { exact: true })).toBeVisible();
    const artifactId = run!.result.archive!.artifactId!;
    await archive.getByText("Response evidence details", { exact: true }).click();
    await expect(archive.getByText(artifactId, { exact: true })).toBeVisible();
    expect(requests).toEqual(expect.arrayContaining(["/start", "/next", "/script-probe"]));
    expect(requests).not.toContain("/uncaptured");
    const capturedRequests = [...requests];
    const openSaved = archive.getByRole("button", { name: "Open offline", exact: true });
    await openSaved.click();
    const dialog = page.getByRole("dialog", { name: "Offline reader", exact: true });
    const addressBar = dialog.getByRole("textbox", { name: "Archived URL", exact: true });
    await expect(addressBar).toBeEnabled();
    await addressBar.fill(origin + "/uncaptured");
    await addressBar.press("Enter");
    await expect(dialog.getByRole("alert")).toContainText("No saved document");
    await addressBar.fill(origin.replace("http:", "HTTP:") + "/next");
    await addressBar.press("Enter");
    await expect(dialog.getByRole("heading", { name: nextTitle, exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(openSaved).toBeFocused();

    await page.getByRole("button", { name: "Artifacts", exact: true }).click();
    await page
      .getByRole("combobox", { name: "Artifact type", exact: true })
      .selectOption("response-evidence");
    const artifact = page.getByRole("row").and(page.locator(`[data-copy-id="${artifactId}"]`));
    await artifact.getByRole("button", { name: "Open offline", exact: true }).click();

    const offline = page.getByRole("region", { name: "Offline reader" });
    const index = offline.getByRole("complementary", { name: "Document index" });
    const reader = offline.getByRole("article");
    const history = offline.getByRole("navigation", { name: "Offline history" });
    const back = history.getByRole("button", { name: "Back", exact: true });
    const forward = history.getByRole("button", { name: "Forward", exact: true });
    await index
      .getByRole("button")
      .filter({ has: page.getByText("/start", { exact: true }) })
      .click();
    await expect(reader.getByRole("heading", { name: firstTitle, exact: true })).toBeVisible();
    await expect(back).toBeDisabled();
    await expect(reader.getByText(missingLabel, { exact: true })).toBeVisible();
    await expect(reader.getByRole("button", { name: missingLabel, exact: true })).toHaveCount(0);
    await expect(reader.getByRole("link", { name: missingLabel, exact: true })).toHaveCount(0);

    await reader.getByRole("button", { name: nextLabel, exact: true }).click();
    await expect(reader.getByRole("heading", { name: nextTitle, exact: true })).toBeVisible();
    await back.click();
    await expect(reader.getByRole("heading", { name: firstTitle, exact: true })).toBeVisible();
    await expect(reader.getByText(scriptMarker, { exact: false })).toHaveCount(0);
    await expect(page.locator(`[data-evidence-probe="${scriptMarker}"]`)).toHaveCount(0);
    await forward.click();
    await expect(reader.getByRole("heading", { name: nextTitle, exact: true })).toBeVisible();
    await expect(forward).toBeDisabled();

    // The reader makes uncaptured links inert. Exercise the same command with an explicit miss.
    const miss = await service.commandResponse({
      type: "capture.replay",
      artifactId,
      input: { method: "GET", url: `${origin}/uncaptured`, resource: "document" },
      omitState: true,
    });
    expect(miss.status()).toBe(404);
    expect(await miss.json()).toMatchObject({ error: { code: "cache_miss" } });
    await offline.getByRole("button", { name: "Back to Artifacts", exact: true }).click();
    await expect(artifact.getByRole("button", { name: "Open offline", exact: true })).toBeVisible();
    expect(requests).toEqual(capturedRequests);
  } finally {
    try {
      if (runId) {
        const { run } = await service.command({ type: "run.get", runId, omitState: true });
        if (!["completed", "failed", "cancelled", "uncertain"].includes(run!.status)) {
          await service.command({ type: "run.cancel", runId, requestId: crypto.randomUUID() });
        }
      }
      if (taskId) {
        const { task } = await service.command({ type: "task.get", taskId, omitState: true });
        await service.command({
          type: "task.archive",
          taskId,
          input: { expectedRevision: task!.revision, archived: true },
          requestId: crypto.randomUUID(),
        });
        await service.command({ type: "task.delete", taskId });
      }
      if (profileId) await service.command({ type: "profile.delete", profileId });
    } finally {
      const closed = new Promise<void>((resolve, reject) => {
        fixture.close((error) => (error ? reject(error) : resolve()));
      });
      fixture.closeAllConnections();
      await closed;
    }
  }
});
