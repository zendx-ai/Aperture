import { api } from "./api";
import { expect, test as base } from "@playwright/test";
import { execFile, spawn } from "node:child_process";
import { chmod, mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";

// Checkpoints have no delete command. A dedicated real service keeps this test's
// saved state from affecting other E2E flows that share the suite's web server.
const test = base.extend<{ preinstallDataDir: string }>({
  // eslint-disable-next-line no-empty-pattern -- Playwright requires destructuring to discover fixture dependencies.
  preinstallDataDir: async ({}, use) => {
    const directory = await mkdtemp(join(tmpdir(), "aperture-native-canvas-e2e-"));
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

test("an installed native Canvas engine creates, controls and restarts a profile through the UI", async ({
  page,
  baseURL,
  preinstallDataDir,
}) => {
  const exportDirectory = process.env.APERTURE_TEST_NATIVE_CANVAS_EXPORT;
  test.skip(
    !exportDirectory,
    "Set APERTURE_TEST_NATIVE_CANVAS_EXPORT to a real source-built export",
  );
  test.setTimeout(8 * 60_000);
  page.setDefaultTimeout(30_000);
  const pageErrors: string[] = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  await page.goto(`/#bootstrap=${process.env.APERTURE_UI_SECRET}`);
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });

  const { state } = api(page.request);

  const connectionResponse = await page.request.get("/api/connection");
  expect(connectionResponse.ok(), await connectionResponse.text()).toBeTruthy();
  const connection = (await connectionResponse.json()) as {
    mcp: { command: string; env: { APERTURE_DATA_DIR: string } };
  };
  expect(connection.mcp.env.APERTURE_DATA_DIR).toBe(preinstallDataDir);
  expect(
    (await state()).engines.find((engine) => engine.id === "native-fingerprint")?.available,
  ).toBe(false);
  // Exercise the public installer with the actual build; a rejected export must
  // fail this opt-in acceptance test, never turn into an unavailable-engine skip.
  await promisify(execFile)(
    connection.mcp.command,
    ["setup-native-fingerprint", resolve(exportDirectory!)],
    {
      env: { ...process.env, APERTURE_DATA_DIR: preinstallDataDir },
      timeout: 4 * 60_000,
      maxBuffer: 1024 * 1024,
    },
  );
  const receipt = JSON.parse(
    await readFile(join(resolve(exportDirectory!), "build-receipt.json"), "utf8"),
  ) as { version: string };
  expect(receipt.version).toMatch(/^\d+\.\d+\.\d+\.\d+$/);
  const installed = (await state()).engines.find((engine) => engine.id === "native-fingerprint");
  expect(installed).toMatchObject({ available: true, version: receipt.version });
  expect(installed?.capabilities).toEqual(
    expect.arrayContaining(["canvas-text-variation", "native-webgl"]),
  );

  await page.reload();
  await expect(page.getByText("Local service connected")).toBeVisible();
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  const engineRow = page.locator(".engine-row").filter({
    has: page.getByRole("heading", { name: "Native Chromium · Canvas privacy", exact: true }),
  });
  await expect(engineRow.getByText("Available", { exact: true })).toBeVisible();
  await expect(engineRow).toContainText(receipt.version);
  await page.getByRole("button", { name: "Browser", exact: true }).click();

  const profileName = "Installed native Canvas UI acceptance";
  const seed = 424243;
  const practiceURL = `${baseURL}/lab`;
  await page.getByRole("button", { name: "New profile", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "New profile", exact: true });
  await editor.getByLabel("Profile name", { exact: true }).fill(profileName);
  await editor
    .getByRole("combobox", { name: "Browser engine", exact: true })
    .selectOption("native-fingerprint");
  await expect(editor.locator(".engine-note")).toContainText(receipt.version);
  await expect(editor.getByRole("combobox", { name: "Profile mode", exact: true })).toHaveCount(0);
  await editor.getByLabel("Start page", { exact: true }).fill(practiceURL);
  await editor
    .getByRole("combobox", { name: /^(?:Default )?input pacing$/i })
    .selectOption("instant");
  await editor.getByText("Identity & display", { exact: true }).click();
  await editor.getByRole("spinbutton", { name: /^Canvas text seed/ }).fill(String(seed));
  await editor.getByRole("button", { name: "Create profile", exact: true }).click();
  await expect(editor).not.toBeVisible();
  const profile = (await state()).profiles.find((item) => item.name === profileName);
  expect(profile).toMatchObject({
    engine: "native-fingerprint",
    seed,
    startUrl: practiceURL,
  });

  const viewer = page.getByRole("region", { name: "Browser viewer", exact: true });
  const profileRow = page
    .getByRole("region", { name: "Profiles", exact: true })
    .locator(".profile-row")
    .filter({ hasText: profileName });
  const sessionIDs: string[] = [];
  try {
    for (const run of ["first launch", "restart"]) {
      await profileRow.getByRole("button", { name: `Start ${profileName}`, exact: true }).click();
      await expect(page.getByText("You have control", { exact: true })).toBeVisible({
        timeout: 120_000,
      });
      const running = (await state()).sessions.find(
        (session) => session.profileId === profile!.id && session.status === "running",
      );
      expect(running, run).toBeDefined();
      expect(running!.engine).toBe("native-fingerprint");
      expect(running!.engineVersion.split("/").at(-1)).toBe(receipt.version);
      expect(sessionIDs).not.toContain(running!.id);
      sessionIDs.push(running!.id);
      await expect(viewer.locator(".desk-identity")).toContainText(
        "Native Chromium · Canvas privacy",
      );
      await page.getByRole("tab", { name: "Details", exact: true }).click();
      const details = page.getByRole("tabpanel", { name: "Details", exact: true });
      await expect(details).toContainText(running!.engineVersion);
      await expect(details).toContainText(String(seed));
      const preview = viewer.locator(".preview-image");
      await expect(preview).toBeVisible();
      await expect
        .poll(() =>
          preview.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0),
        )
        .toBe(true);

      await page.getByRole("tab", { name: "Inspect", exact: true }).click();
      const inspector = page.getByRole("tabpanel", { name: "Inspect", exact: true });
      await inspector.getByRole("button", { name: "Observe", exact: true }).click();
      await inspector.getByText("Page text", { exact: true }).click();
      const text = inspector.locator(".text-observation pre");
      await expect(text).toContainText("5 practice records");
      await inspector.getByRole("combobox", { name: "Action", exact: true }).selectOption("type");
      await inspector.getByLabel("CSS selector", { exact: true }).fill("#search");
      await inspector.getByLabel("Text", { exact: true }).fill("中文");
      await inspector.getByRole("button", { name: "Run action", exact: true }).click();
      await expect(
        inspector.getByText("The page may have changed. Observe again before using a reference.", {
          exact: true,
        }),
      ).toBeVisible();
      await inspector.getByRole("button", { name: "Observe", exact: true }).click();
      await expect(text).toContainText("1 visible practice records");
      await expect(text).toContainText("让浏览器理解你的工作");
      await viewer.getByRole("button", { name: "Stop", exact: true }).click();
      await expect(
        profileRow.getByRole("button", { name: `Start ${profileName}`, exact: true }),
      ).toBeEnabled();
      expect((await state()).sessions.find((session) => session.id === running!.id)?.status).toBe(
        "stopped",
      );
      await page.reload();
      await expect(page.getByText("Local service connected")).toBeVisible();
      expect((await state()).profiles.find((item) => item.id === profile!.id)).toMatchObject({
        engine: "native-fingerprint",
        seed,
      });
    }
    await profileRow.getByRole("button", { name: new RegExp(`^${profileName}`) }).click();
    await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
    const savedEditor = page.getByRole("dialog", { name: "Edit profile", exact: true });
    await expect(
      savedEditor.getByRole("combobox", { name: "Browser engine", exact: true }),
    ).toHaveValue("native-fingerprint");
    await savedEditor.getByText("Identity & display", { exact: true }).click();
    await expect(savedEditor.getByRole("spinbutton", { name: /^Canvas text seed/ })).toHaveValue(
      String(seed),
    );
    await savedEditor.getByRole("button", { name: "Close profile editor", exact: true }).click();
    expect(pageErrors).toEqual([]);
  } finally {
    for (const sessionId of sessionIDs) {
      await api(page.request).commandResponse({ type: "session.stop", sessionId });
    }
    if (profile)
      await api(page.request).commandResponse({ type: "profile.delete", profileId: profile.id });
  }
});

test("an uninstalled native Canvas profile retains its seed, engine labels and setup destination", async ({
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
  const nativeEngine = initial.engines.find((engine) => engine.id === "native-fingerprint");
  expect(nativeEngine, "The runtime must explicitly expose native Canvas privacy").toBeDefined();
  expect(
    nativeEngine!.available,
    "Run this preinstall test with a fresh private data directory",
  ).toBe(false);
  expect(nativeEngine!.version).toBeNull();
  expect(nativeEngine!.name).toContain("Canvas privacy");
  expect(nativeEngine!.description).toContain("seeded Canvas text variation");
  expect(nativeEngine!.capabilities).toContain("canvas-text-variation");
  expect(nativeEngine!.capabilities).toContain("native-webgl");
  expect(nativeEngine!.capabilities).not.toContain("software-webgl");
  expect(nativeEngine!.reason).toMatch(/setup-native-fingerprint|Intel macOS/i);

  const suffix = Date.now().toString();
  const linuxName = `Existing Linux identity ${suffix}`;
  const nativeName = `Native Canvas identity ${suffix}`;
  const { profile: linuxProfile } = await command({
    type: "profile.create",
    input: {
      name: linuxName,
      engine: "fingerprint",
      seed: 13579,
    },
  });
  const { profile: nativeProfile } = await command({
    type: "profile.create",
    input: {
      name: nativeName,
      engine: "native-fingerprint",
      seed: 424242,
    },
  });
  expect(linuxProfile?.engine).toBe("fingerprint");
  expect(nativeProfile?.engine).toBe("native-fingerprint");
  expect(nativeProfile?.seed).toBe(424242);

  try {
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible();
    const profiles = page.getByRole("region", {
      name: "Profiles",
      exact: true,
    });
    const nativeRow = profiles.locator(".profile-row").filter({ hasText: nativeName });
    const linuxRow = profiles.locator(".profile-row").filter({ hasText: linuxName });
    await expect(nativeRow).toContainText("Native Chromium · Canvas privacy");
    await expect(linuxRow).toContainText("Fingerprint Chromium · Linux worker");
    await expect(
      nativeRow.getByRole("button", {
        name: `Start ${nativeName}`,
        exact: true,
      }),
    ).toBeDisabled();
    await nativeRow.getByRole("button", { name: new RegExp(`^${nativeName}`) }).click();
    const viewer = page.getByRole("region", {
      name: "Browser viewer",
      exact: true,
    });
    await expect(viewer.locator(".desk-identity")).toContainText(
      "Native Chromium · Canvas privacy",
    );
    await expect(
      viewer.getByRole("button", { name: "Start session", exact: true }).first(),
    ).toBeDisabled();

    await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
    const dialog = page.getByRole("dialog", {
      name: "Edit profile",
      exact: true,
    });
    await expect(dialog.getByRole("combobox", { name: "Browser engine", exact: true })).toHaveValue(
      "native-fingerprint",
    );
    await expect(dialog.locator(".engine-note")).toContainText("seeded Canvas text variation");
    await expect(dialog.locator(".engine-note")).toContainText(nativeEngine!.reason!);
    await dialog.getByText("Identity & display", { exact: true }).click();
    const seed = dialog.getByRole("spinbutton", { name: /^Canvas text seed/ });
    await expect(seed).toBeEnabled();
    await expect(seed).toHaveValue("424242");
    await seed.fill("424243");
    await dialog.getByRole("button", { name: "Save profile", exact: true }).click();
    await expect(dialog).not.toBeVisible();
    const edited = await state();
    expect(edited.profiles.find((profile) => profile.id === nativeProfile!.id)).toMatchObject({
      engine: "native-fingerprint",
      seed: 424243,
    });
    expect(edited.profiles.find((profile) => profile.id === linuxProfile!.id)).toEqual(
      linuxProfile,
    );

    const start = await api(page.request).commandResponse({
      type: "session.start",
      profileId: nativeProfile!.id,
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
        (session) => session.profileId === nativeProfile!.id && session.status === "running",
      ),
    ).toEqual([]);
    expect(afterStart.profiles.find((profile) => profile.id === nativeProfile!.id)?.engine).toBe(
      "native-fingerprint",
    );

    const { checkpoint } = await command({
      type: "checkpoint.create",
      profileId: nativeProfile!.id,
    });
    expect(checkpoint?.engine).toBe("native-fingerprint");
    await page.reload();
    await page.getByRole("button", { name: "Checkpoints", exact: true }).click();
    const saved = page.locator(".checkpoint-row").filter({ hasText: nativeName });
    await expect(saved).toContainText("Native Chromium · Canvas privacy");

    await page.getByRole("button", { name: "Settings", exact: true }).click();
    const engine = page.locator(".engine-row").filter({
      has: page.getByRole("heading", {
        name: "Native Chromium · Canvas privacy",
        exact: true,
      }),
    });
    await expect(engine.getByText("Unavailable", { exact: true })).toBeVisible();
    await expect(engine.getByText("Canvas text variation", { exact: true })).toBeVisible();
    await expect(engine.getByText("Native WebGL", { exact: true })).toBeVisible();
    await expect(engine.getByText("Qualification: Experimental", { exact: true })).toBeVisible();
    const connectionResponse = await page.request.get("/api/connection");
    expect(connectionResponse.ok()).toBeTruthy();
    const connection = (await connectionResponse.json()) as {
      mcp: { command: string; env: { APERTURE_DATA_DIR: string } };
    };
    expect(connection.mcp.env.APERTURE_DATA_DIR).toBe(preinstallDataDir);
    const setup = engine.locator(".engine-install code");
    await expect(setup).toContainText("setup-native-fingerprint");
    await expect(setup).toContainText("<path-to-build-export>");
    await expect(setup).toContainText(connection.mcp.command);
    await expect(setup).toContainText("APERTURE_DATA_DIR=");
    await expect(setup).toContainText(connection.mcp.env.APERTURE_DATA_DIR);
    expect((await state()).profiles.find((profile) => profile.id === linuxProfile!.id)).toEqual(
      linuxProfile,
    );
    expect(pageErrors).toEqual([]);
  } finally {
    for (const profile of [nativeProfile, linuxProfile]) {
      if (profile)
        await api(page.request).commandResponse({ type: "profile.delete", profileId: profile.id });
    }
  }
});
