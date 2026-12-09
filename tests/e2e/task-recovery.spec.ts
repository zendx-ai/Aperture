import { api } from "./api";
import { expect, test } from "@playwright/test";
import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { mkdtemp, mkdir, readFile, readdir, rm } from "node:fs/promises";
import { createServer, type ServerResponse } from "node:http";
import { resolve } from "node:path";
import type { TaskConfig } from "../../src/shared/task.types";
import { qualificationName } from "../../src/ui/engine-capabilities";

test("paused progress exports and an unresolved write stays terminal after service recovery", async ({
  page,
}, testInfo) => {
  test.setTimeout(120_000);
  page.setDefaultTimeout(15_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  // Reuse the freshly built suite service executable, not a possibly stale
  // release binary. This separate workspace can restart without affecting it.
  const connection = await page.request.get("/api/connection");
  expect(connection.ok()).toBeTruthy();
  const binary = ((await connection.json()) as { mcp: { command: string } }).mcp.command;
  await mkdir(".data", { recursive: true });
  const directory = await mkdtemp(resolve(".data/task-recovery-"));
  let child: ChildProcess | undefined;
  let endpoint = "";
  let serviceLog = "";
  let cleanShutdown = true;
  const startService = async () => {
    const service = spawn(binary, ["serve", "--data-dir", directory, "--port", "0"], {
      stdio: ["ignore", "pipe", "pipe"],
    });
    child = service;
    endpoint = await new Promise<string>((resolveEndpoint, reject) => {
      let output = "";
      let errors = "";
      const timer = setTimeout(
        () => reject(new Error(`Service startup timed out: ${errors}`)),
        15_000,
      );
      service.stderr.on("data", (chunk) => {
        errors += String(chunk);
        serviceLog += String(chunk);
      });
      service.stdout.on("data", (chunk) => {
        output += String(chunk);
        const url = output.match(/http:\/\/127\.0\.0\.1:\d+/)?.[0];
        if (url) {
          clearTimeout(timer);
          resolveEndpoint(url);
        }
      });
      service.once("error", (error) => {
        clearTimeout(timer);
        reject(error);
      });
      service.once("exit", (code) => {
        clearTimeout(timer);
        reject(new Error(`Service exited (${code}): ${errors}`));
      });
    });
    await page.goto(`${endpoint}/#bootstrap=${process.env.APERTURE_UI_SECRET}`);
    await expect(page.getByText("Local service connected")).toBeVisible();
  };
  const stopService = async () => {
    const current = child;
    if (!current || current.exitCode !== null) return;
    await new Promise<void>((resolveExit) => {
      const timer = setTimeout(() => current.kill("SIGKILL"), 10_000);
      current.once("exit", (code) => {
        clearTimeout(timer);
        cleanShutdown &&= code === 0;
        resolveExit();
      });
      current.kill("SIGTERM");
    });
    child = undefined;
  };
  let pageTwoRequested = false;
  let syntheticWrites = 0;
  const held = new Set<ServerResponse>();
  const fixture = createServer((request, response) => {
    response.setHeader("Content-Type", "text/html; charset=utf-8");
    if (request.url === "/commit" && request.method === "POST") {
      syntheticWrites++;
      response.end("Synthetic note saved");
      return;
    }
    if (request.url === "/page/2") {
      pageTwoRequested = true;
      held.add(response);
      response.once("close", () => held.delete(response));
      return;
    }
    if (request.url === "/write") {
      response.end(
        '<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Local recovery fixture</title><style>body{font:16px system-ui;margin:48px}button{font:inherit;padding:12px}</style></head><body><h1>Synthetic note</h1><form action="/commit" method="post"><button id="write" type="submit">Write synthetic note</button></form></body></html>',
      );
      return;
    }
    response.end(
      '<!doctype html><html lang="en"><title>Local recovery fixture</title><main id="ready"><article data-id="001"><h2>Saved before pause · 台灯</h2><span class="price">0007.50</span></article><a rel="next" href="/page/2">Next page</a></main></html>',
    );
  });
  await new Promise<void>((resolveListening) => fixture.listen(0, "127.0.0.1", resolveListening));
  const address = fixture.address();
  if (!address || typeof address === "string") throw new Error("Fixture did not bind TCP");
  const source = `http://127.0.0.1:${address.port}`;
  const { command, state: readState } = api(page.request, () => endpoint);
  try {
    await startService();
    const initialState = await readState();
    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const qualificationLabels: Record<string, string> = {
      maintained: "Maintained",
      "testing-only": "Testing only",
      legacy: "Legacy",
      unqualified: "Unqualified",
      experimental: "Experimental",
      "experimental-no-sandbox": "Experimental, no sandbox",
    };
    for (const engine of initialState.engines) {
      if (!engine.qualification) continue;
      const row = page
        .locator(".engine-row")
        .filter({ has: page.getByRole("heading", { name: engine.name, exact: true }) });
      await expect(
        row.getByText(`Qualification: ${qualificationLabels[engine.qualification]}`, {
          exact: true,
        }),
      ).toBeVisible();
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator(".engine-section").scrollIntoViewIfNeeded();
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    ).toBeTruthy();
    await page.screenshot({
      path: ".data/production-validation/settings-engines-narrow-section.png",
    });
    await page.setViewportSize({ width: 1440, height: 960 });
    const defaults = (await command({ type: "task.defaults" })).taskDefaults!;
    const profile = (
      await command({
        type: "profile.create",
        input: {
          name: "Recovery fixture",
          engine: "chromium",
          interaction: "instant",
          startUrl: `${source}/page/1`,
        },
      })
    ).profile!;
    const config: TaskConfig = {
      recipe: { kind: "portal-collect", version: 1 },
      profileId: profile.id,
      parameters: {},
      source: { url: `${source}/page/1`, ready: { selector: "#ready", state: "visible" } },
      collection: {
        rows: "article",
        identity: ["id"],
        next: { kind: "next-link", selector: 'a[rel="next"]' },
        fields: [
          {
            name: "id",
            type: "string",
            required: true,
            normalize: "none",
            source: { read: "attribute", attribute: "data-id" },
          },
          {
            name: "name",
            type: "string",
            required: true,
            normalize: "none",
            source: { read: "text", selector: "h2" },
          },
          {
            name: "price",
            type: "decimal",
            required: true,
            normalize: "none",
            source: { read: "text", selector: ".price" },
          },
        ],
      },
      limits: { ...defaults.limits, stepSeconds: 60 },
      allowedOrigins: [source],
      inputMode: "instant",
      formats: ["json", "csv", "markdown"],
    };
    const task = (
      await command({
        type: "task.save",
        input: { name: "Interrupted collection", description: "Synthetic HTTP source", config },
        requestId: crypto.randomUUID(),
      })
    ).task!;
    await page.getByRole("button", { name: "Tasks", exact: true }).click();
    await page.getByRole("button", { name: /Interrupted collection.*Revision/ }).click();
    await page.getByRole("button", { name: "Run task", exact: true }).click();
    await expect.poll(() => pageTwoRequested, { timeout: 30_000 }).toBeTruthy();
    const runId = await page
      .getByRole("combobox", { name: "Run history", exact: true })
      .inputValue();
    expect((await command({ type: "run.get", runId })).run!.progress.pages).toBe(1);
    await page.getByRole("button", { name: "Pause", exact: true }).click();
    await expect(page.locator(".run-status")).toHaveText("paused");
    await expect(page.locator(".run-table tbody tr")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Resume run", exact: true })).toBeEnabled();
    await expect(page.getByRole("button", { name: "Accept as baseline" })).toHaveCount(0);
    const downloadPending = page.waitForEvent("download");
    await page.getByRole("button", { name: "Export JSON", exact: true }).click();
    const download = await downloadPending;
    const downloadedPath = await download.path();
    expect(downloadedPath).toBeTruthy();
    const packet = JSON.parse(await readFile(downloadedPath!, "utf8"));
    expect(packet.run.status).toBe("paused");
    expect(packet.run.result.completeness).toBe("partial");
    expect(packet.records).toHaveLength(1);
    expect(packet.records[0].fields.price.value).toBe("0007.50");
    expect(packet.records[0].sourceUrl).toBe(`${source}/page/1`);

    // Cause a real uncertain Proposal in the same Session. Restart must surface
    // that uncertainty, preserve the saved record and never offer blind resume.
    for (const response of held) response.end("<!doctype html><title>Released fixture</title>");
    const paused = (await command({ type: "run.get", runId })).run!;
    await command({ type: "session.takeover", sessionId: paused.sessionId! });
    await command({
      type: "session.act",
      sessionId: paused.sessionId!,
      action: { type: "navigate", url: `${source}/write` },
    });
    const state = await readState();
    const session = state.sessions.find((value) => value.id === paused.sessionId)!;
    await page.getByRole("button", { name: "Open browser", exact: true }).click();
    await page.getByRole("tab", { name: "Details", exact: true }).click();
    for (const [label, value] of [
      ["Engine family", session.engineFamily],
      ["Qualification", session.qualification && qualificationName(session.qualification)],
      ["Keychain", session.keychainMode],
    ]) {
      if (!value) continue;
      const row = page
        .locator(".detail-list > div")
        .filter({ has: page.locator("dt", { hasText: new RegExp(`^${label}$`) }) });
      await expect(row.locator("dd")).toHaveText(value);
    }
    const observation = await command({ type: "session.observe", sessionId: paused.sessionId! });
    await testInfo.attach("before-proposal", {
      body: JSON.stringify(observation),
      contentType: "application/json",
    });
    const proposal = (
      await command({
        type: "proposal.create",
        sessionId: paused.sessionId!,
        title: "Unconfirmed synthetic write",
        action: { type: "click", selector: "#write" },
        verification: { text: "Confirmation never supplied", timeoutMs: 250 },
      })
    ).proposal!;
    expect(
      (await command({ type: "proposal.approve", proposalId: proposal.id })).proposal!.status,
    ).toBe("uncertain");
    await expect.poll(() => syntheticWrites).toBe(1);
    await stopService();
    expect(cleanShutdown, "The isolated service must stop gracefully before recovery").toBeTruthy();
    await startService();
    await page.getByRole("button", { name: "Tasks", exact: true }).click();
    await page.getByRole("button", { name: /Interrupted collection.*Revision/ }).click();
    await page.getByRole("combobox", { name: "Run history", exact: true }).selectOption(runId);
    await expect(page.locator(".run-status")).toHaveText("uncertain");
    await expect(page.getByRole("button", { name: "Resume run", exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Cancel run", exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Repeat original configuration" })).toBeEnabled();
    await expect(page.getByRole("button", { name: "Export JSON", exact: true })).toBeEnabled();
    const recoveredDownloadPending = page.waitForEvent("download");
    await page.getByRole("button", { name: "Export JSON", exact: true }).click();
    const recoveredDownload = await recoveredDownloadPending;
    const recoveredPacket = JSON.parse(await readFile((await recoveredDownload.path())!, "utf8"));
    expect(recoveredPacket.run.status).toBe("uncertain");
    expect(recoveredPacket.run.result.stopReason).toBe("unresolved_write");
    expect(recoveredPacket.records).toHaveLength(1);
    await expect(page.getByRole("button", { name: "Accept as baseline" })).toBeDisabled();
    await page
      .getByRole("checkbox", { name: "I reviewed the limitations and accept this partial result." })
      .check();
    await page.getByRole("button", { name: "Accept as baseline" }).click();
    await expect(page.getByText("Accepted as the current baseline.")).toBeVisible();
    expect((await command({ type: "task.get", taskId: task.id })).task!.acceptedRunId).toBe(runId);
    await expect(page.locator(".run-table tbody tr")).toHaveCount(1);
    expect(syntheticWrites).toBe(1);
  } catch (error) {
    await testInfo.attach("recovery-service-log", { body: serviceLog, contentType: "text/plain" });
    throw error;
  } finally {
    for (const response of held) response.destroy();
    fixture.closeAllConnections();
    await new Promise<void>((resolveClosed) => fixture.close(() => resolveClosed()));
    await stopService();
    try {
      for (const name of await readdir(resolve(directory, "runtime-owners"))) {
        if (!name.endsWith(".intent.json")) {
          cleanShutdown = false;
          break;
        }
        const intent = JSON.parse(
          await readFile(resolve(directory, "runtime-owners", name), "utf8"),
        );
        if (intent.completed !== true) {
          cleanShutdown = false;
          break;
        }
      }
      const processes = execFileSync("ps", ["-axww", "-o", "command="], { encoding: "utf8" });
      if (processes.includes(`--user-data-dir=${resolve(directory, "profiles")}/`))
        cleanShutdown = false;
    } catch {
      cleanShutdown = false;
    }
    if (cleanShutdown) await rm(directory, { recursive: true, force: true });
    else
      await testInfo.attach("retained-recovery-workspace", {
        body: directory,
        contentType: "text/plain",
      });
  }
});
