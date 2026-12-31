import { api } from "./api";
import { expect, test as base } from "@playwright/test";
import { spawn } from "node:child_process";
import { chmod, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

// Checkpoints have no delete command. A dedicated real service keeps this test's
// saved state from affecting other E2E flows that share the suite's web server.
const test = base.extend<{ preinstallDataDir: string }>({
  // eslint-disable-next-line no-empty-pattern -- Playwright requires destructuring to discover fixture dependencies.
  preinstallDataDir: async ({}, use) => {
    const directory = await mkdtemp(join(tmpdir(), "aperture-persona-e2e-"));
    await chmod(directory, 0o700);
    try {
      await use(directory);
    } finally {
      await rm(directory, { recursive: true, force: true });
    }
  },
  baseURL: async ({ baseURL, playwright, preinstallDataDir }, use) => {
    if (!baseURL) throw new Error("The E2E suite must provide its local service URL");
    const bootstrap = await playwright.request.newContext({ baseURL });
    let executable: string;
    try {
      await bootstrap.get("/api/bootstrap", {
        headers: { "X-Aperture-Bootstrap": process.env.APERTURE_UI_SECRET ?? "" },
      });
      const response = await bootstrap.get("/api/connection");
      expect(response.ok(), await response.text()).toBeTruthy();
      const connection = (await response.json()) as {
        mcp: { command: string };
      };
      executable = connection.mcp.command;
    } finally {
      await bootstrap.dispose();
    }
    const child = spawn(
      executable,
      [
        "serve",
        "--data-dir",
        preinstallDataDir,
        "--port",
        "0",
        "--asset-dir",
        process.env.APERTURE_E2E_ASSET_DIR || resolve("dist"),
      ],
      { stdio: ["ignore", "pipe", "pipe"] },
    );
    let output = "";
    let errors = "";
    let spawnError: Error | undefined;
    child.stdout.on("data", (chunk) => {
      output += chunk.toString();
    });
    child.stderr.on("data", (chunk) => {
      errors = (errors + chunk.toString()).slice(-4000);
    });
    child.on("error", (error) => {
      spawnError = error;
    });
    try {
      let endpoint: string | undefined;
      for (let attempt = 0; attempt < 300; attempt++) {
        if (spawnError) throw spawnError;
        endpoint = output.match(/http:\/\/127\.0\.0\.1:\d+/)?.[0];
        if (endpoint) break;
        if (child.exitCode !== null) throw new Error(`Isolated service exited: ${errors}`);
        await delay(100);
      }
      if (!endpoint) throw new Error(`Isolated service did not become ready: ${errors}`);
      await use(endpoint);
    } finally {
      child.kill("SIGTERM");
      for (
        let attempt = 0;
        attempt < 50 && child.exitCode === null && child.signalCode === null;
        attempt++
      )
        await delay(100);
      if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
    }
  },
});

test("an uninstalled persona-chromium profile retains its seed, engine labels and setup destination", async ({
  page,
  preinstallDataDir,
}) => {
  const pageErrors: string[] = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  await page.goto(`/#bootstrap=${process.env.APERTURE_UI_SECRET}`);
  await expect(page.getByText("Local service connected")).toBeVisible({
    timeout: 30_000,
  });

  const { command, state } = api(page.request);

  const initial = await state();
  const personaEngine = initial.engines.find((engine) => engine.id === "persona-chromium");
  expect(personaEngine, "The runtime must explicitly expose persona-chromium").toBeDefined();
  expect(
    personaEngine!.available,
    "Run this preinstall test with a fresh private data directory",
  ).toBe(false);
  expect(personaEngine!.version).toBeNull();
  expect(personaEngine!.name).toContain("Persona Chromium");
  expect(personaEngine!.description).toContain("engine-level persona coherence");
  expect(personaEngine!.capabilities).toContain("engine-native-persona");
  expect(personaEngine!.capabilities).toContain("draw-time-canvas-invariant");
  expect(personaEngine!.capabilities).not.toContain("software-webgl");
  expect(personaEngine!.reason).toMatch(/setup-persona-chromium/);

  const suffix = Date.now().toString();
  const linuxName = `Existing Linux identity ${suffix}`;
  const personaName = `Persona identity ${suffix}`;
  const { profile: linuxProfile } = await command({
    type: "profile.create",
    input: {
      name: linuxName,
      engine: "fingerprint",
      seed: 13579,
    },
  });
  const { profile: personaProfile } = await command({
    type: "profile.create",
    input: {
      name: personaName,
      engine: "persona-chromium",
      seed: 424242,
    },
  });
  expect(linuxProfile?.engine).toBe("fingerprint");
  expect(personaProfile?.engine).toBe("persona-chromium");
  expect(personaProfile?.seed).toBe(424242);

  try {
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible();
    const profiles = page.getByRole("region", {
      name: "Profiles",
      exact: true,
    });
    const personaRow = profiles.locator(".profile-row").filter({ hasText: personaName });
    const linuxRow = profiles.locator(".profile-row").filter({ hasText: linuxName });
    await expect(personaRow).toContainText("Persona Chromium · Stealth C++");
    await expect(linuxRow).toContainText("Fingerprint Chromium · Linux worker");
    await expect(
      personaRow.getByRole("button", {
        name: `Start ${personaName}`,
        exact: true,
      }),
    ).toBeDisabled();
    await personaRow.getByRole("button", { name: new RegExp(`^${personaName}`) }).click();
    const viewer = page.getByRole("region", {
      name: "Browser viewer",
      exact: true,
    });
    await expect(viewer.locator(".desk-identity")).toContainText("Persona Chromium · Stealth C++");
    await expect(
      viewer.getByRole("button", { name: "Start session", exact: true }).first(),
    ).toBeDisabled();

    await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
    const dialog = page.getByRole("dialog", {
      name: "Edit profile",
      exact: true,
    });
    await expect(dialog.getByRole("combobox", { name: "Browser engine", exact: true })).toHaveValue(
      "persona-chromium",
    );
    await expect(dialog.locator(".engine-note")).toContainText("engine-level persona coherence");
    await expect(dialog.locator(".engine-note")).toContainText(personaEngine!.reason!);
    await dialog.getByText("Identity & display", { exact: true }).click();
    const seed = dialog.getByRole("spinbutton", { name: /^Identity seed/ });
    await expect(seed).toBeEnabled();
    await expect(seed).toHaveValue("424242");
    await seed.fill("424243");
    await dialog.getByRole("button", { name: "Save profile", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    const edited = await state();
    expect(edited.profiles.find((profile) => profile.id === personaProfile!.id)).toMatchObject({
      engine: "persona-chromium",
      seed: 424243,
    });
    expect(edited.profiles.find((profile) => profile.id === linuxProfile!.id)).toEqual(
      linuxProfile,
    );

    const start = await api(page.request).commandResponse({
      type: "session.start",
      profileId: personaProfile!.id,
    });
    expect(start.ok()).toBe(false);
    const failedStart = (await start.json()) as {
      error: { code: string; message: string };
    };
    expect(failedStart.error.code.toLowerCase()).toBe("engine_unavailable");
    expect(failedStart.error.message).toContain("The selected browser is unavailable.");
    const afterStart = await state();
    expect(
      afterStart.sessions.filter(
        (session) => session.profileId === personaProfile!.id && session.status === "running",
      ),
    ).toEqual([]);
    expect(afterStart.profiles.find((profile) => profile.id === personaProfile!.id)?.engine).toBe(
      "persona-chromium",
    );

    const { checkpoint } = await command({
      type: "checkpoint.create",
      profileId: personaProfile!.id,
    });
    expect(checkpoint?.engine).toBe("persona-chromium");
    await page.reload();
    await page.getByRole("button", { name: "Checkpoints", exact: true }).click();
    const saved = page.locator(".checkpoint-row").filter({ hasText: personaName });
    await expect(saved).toContainText("Persona Chromium · Stealth C++");

    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const engine = page.locator(".engine-row").filter({
      has: page.getByRole("heading", {
        name: "Persona Chromium · Stealth C++",
        exact: true,
      }),
    });
    await expect(engine.getByText("Unavailable", { exact: true })).toBeVisible();
    await expect(engine.getByText("Engine-native persona", { exact: true })).toBeVisible();
    await expect(engine.getByText("Draw-time Canvas invariant", { exact: true })).toBeVisible();
    await expect(engine.getByText("Qualification: Experimental", { exact: true })).toBeVisible();
    const connectionResponse = await page.request.get("/api/connection");
    expect(connectionResponse.ok()).toBeTruthy();
    const connection = (await connectionResponse.json()) as {
      mcp: { command: string; env: { APERTURE_DATA_DIR: string } };
    };
    expect(connection.mcp.env.APERTURE_DATA_DIR).toBe(preinstallDataDir);
    const setup = engine.locator(".engine-install code");
    await expect(setup).toContainText("setup-persona-chromium");
    await expect(setup).toContainText("<path-to-build-export>");
    await expect(setup).toContainText(connection.mcp.command);
    await expect(setup).toContainText("APERTURE_DATA_DIR=");
    await expect(setup).toContainText(connection.mcp.env.APERTURE_DATA_DIR);
    expect((await state()).profiles.find((profile) => profile.id === linuxProfile!.id)).toEqual(
      linuxProfile,
    );
    expect(pageErrors).toEqual([]);
  } finally {
    for (const profile of [personaProfile, linuxProfile]) {
      if (profile)
        await api(page.request).commandResponse({ type: "profile.delete", profileId: profile.id });
    }
  }
});
