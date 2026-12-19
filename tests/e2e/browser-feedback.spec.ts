import { api } from "./api";
import { expect, test as base } from "@playwright/test";
import { createServer } from "node:http";
import type { CommandResult } from "../../src/shared/types";

const test = base.extend<{ practiceUrl: string }>({
  // eslint-disable-next-line no-empty-pattern -- This controlled page has no dependent fixtures.
  practiceUrl: async ({}, use) => {
    const server = createServer((_request, response) => {
      response.setHeader("Content-Type", "text/html");
      response.end(`<!doctype html><title>Click practice</title>
        <style>html,body { margin:0; height:100% } button { width:100%; height:100%; font:32px sans-serif }</style>
        <button id="practice">Clicks: 0</button>
        <script>let clicks=0;document.querySelector('button').onclick=event=>event.currentTarget.textContent='Clicks: '+(++clicks)</script>`);
    });
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    const address = server.address();
    if (!address || typeof address === "string")
      throw new Error("The click practice page did not start");
    try {
      await use(`http://127.0.0.1:${address.port}`);
    } finally {
      await new Promise<void>((resolve, reject) =>
        server.close((error) => (error ? reject(error) : resolve())),
      );
    }
  },
});

function signal() {
  let resolve = () => {};
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

test("browser clicks keep the page in place and command errors remain actionable", async ({
  page,
  practiceUrl,
}, testInfo) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command } = api(page.request, undefined, testInfo);
  const name = `Stable browser ${Date.now()}`;
  const { profile } = await command({
    type: "profile.create",
    input: {
      name,
      engine: "chromium",
      interaction: "instant",
      startUrl: practiceUrl,
    },
  });
  if (!profile) throw new Error("The practice profile was not created");
  const { session } = await command({ type: "session.start", profileId: profile.id });
  if (!session) throw new Error("The practice session did not start");
  await command({ type: "session.takeover", sessionId: session.id });

  let releaseResponse = () => {};
  const responseGate = new Promise<void>((resolve) => {
    releaseResponse = resolve;
  });
  let responseReady = () => {};
  const commandReady = new Promise<void>((resolve) => {
    responseReady = resolve;
  });
  let rejectClick = false;
  const failure = "The browser did not accept this click. Try again.";
  await page.route("**/api/command", async (route) => {
    const command = route.request().postDataJSON();
    if (command.type !== "session.act" || command.action?.type !== "pointer")
      return route.continue();
    if (rejectClick)
      return route.fulfill({
        status: 503,
        contentType: "application/json",
        body: JSON.stringify({ error: { code: "BROWSER_UNAVAILABLE", message: failure } }),
      });
    // Dispatch a real browser action, then hold its HTTP response so the UI's
    // pending state can be inspected without depending on machine speed.
    const response = await route.fetch();
    expect(response.ok(), await response.text()).toBeTruthy();
    responseReady();
    await responseGate;
    await route.fulfill({ response });
  });

  try {
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    await page.getByRole("button", { name: new RegExp(`^${name}`) }).click();
    await expect(page.getByText("You have control", { exact: true })).toBeVisible();
    const preview = page.locator(".preview-image");
    await expect(preview).toBeVisible();
    await expect
      .poll(() =>
        preview.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth > 0),
      )
      .toBe(true);
    const before = await preview.boundingBox();
    const workspaceBefore = await page.locator("#main-content").boundingBox();
    expect(before).not.toBeNull();
    await preview.click({ position: { x: 12, y: 12 } });
    await commandReady;
    // Pending state belongs to the clicked session; an unrelated Quick session stays usable.
    await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeEnabled();
    expect(await preview.boundingBox()).toEqual(before);
    expect(await page.locator("#main-content").boundingBox()).toEqual(workspaceBefore);
    await expect(page.getByText("Working…", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Stop", exact: true })).toBeEnabled();

    releaseResponse();
    await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeEnabled();
    expect(await preview.boundingBox()).toEqual(before);
    expect(await page.locator("#main-content").boundingBox()).toEqual(workspaceBefore);
    const first = await command({ type: "session.observe", sessionId: session.id });
    expect(first.observation?.text).toContain("Clicks: 1");

    const clickedAgain = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/command") &&
        response.request().postDataJSON()?.action?.type === "pointer",
    );
    await preview.click({ position: { x: 32, y: 32 } });
    expect((await clickedAgain).ok()).toBe(true);
    await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeEnabled();
    expect(await preview.boundingBox()).toEqual(before);
    expect(await page.locator("#main-content").boundingBox()).toEqual(workspaceBefore);
    const second = await command({ type: "session.observe", sessionId: session.id });
    expect(second.observation?.text).toContain("Clicks: 2");
    await expect(page.getByText("Working…", { exact: true })).toHaveCount(0);

    rejectClick = true;
    await preview.click({ position: { x: 12, y: 12 } });
    const alert = page.getByRole("alert").filter({ hasText: failure });
    await expect(alert).toBeVisible();
    await alert.getByRole("button", { name: "Dismiss notification" }).click();
    await expect(alert).not.toBeVisible();
  } finally {
    releaseResponse();
    await page.unrouteAll({ behavior: "wait" });
    await command({ type: "session.stop", sessionId: session.id });
    await command({ type: "profile.delete", profileId: profile.id });
  }
});

test("overlapping Stop responses preserve each session's feedback", async ({
  page,
  practiceUrl,
}) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command, state } = api(page.request);
  const started: { profileId: string; sessionId: string; name: string }[] = [];
  const stops = new Map<
    string,
    {
      pending: ReturnType<typeof signal>;
      release: ReturnType<typeof signal>;
      settled: ReturnType<typeof signal>;
    }
  >();
  await page.route("**/api/command", async (route) => {
    const intent = route.request().postDataJSON();
    const gate = intent.type === "session.stop" ? stops.get(intent.sessionId) : undefined;
    if (!gate) return route.continue();
    gate.pending.resolve();
    await gate.release.promise;
    try {
      const response = await route.fetch();
      expect(response.ok(), await response.text()).toBeTruthy();
      await route.fulfill({ response });
    } finally {
      gate.settled.resolve();
    }
  });
  try {
    for (const suffix of ["A", "B"]) {
      const name = `Concurrent stop ${suffix} ${Date.now()}`;
      const { profile } = await command({
        type: "profile.create",
        input: { name, engine: "chromium", interaction: "instant", startUrl: practiceUrl },
      });
      if (!profile) throw new Error("A concurrent Stop profile was not created");
      const { session } = await command({ type: "session.start", profileId: profile.id });
      if (!session) throw new Error("A concurrent Stop session did not start");
      started.push({ profileId: profile.id, sessionId: session.id, name });
      stops.set(session.id, { pending: signal(), release: signal(), settled: signal() });
    }
    const [first, second] = started;
    if (!first || !second) throw new Error("Two sessions are needed for concurrent Stop");
    const firstGate = stops.get(first.sessionId);
    const secondGate = stops.get(second.sessionId);
    if (!firstGate || !secondGate) throw new Error("Concurrent Stop gates are missing");
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    const viewer = page.getByRole("region", { name: "Browser viewer", exact: true });
    await page.getByRole("button", { name: new RegExp(`^${first.name}`) }).click();
    await viewer.getByRole("button", { name: "Stop", exact: true }).click();
    await firstGate.pending.promise;
    await expect(
      viewer.getByRole("button", { name: "Stopping browser…", exact: true }),
    ).toBeDisabled();
    await page.getByRole("button", { name: new RegExp(`^${second.name}`) }).click();
    await viewer.getByRole("button", { name: "Stop", exact: true }).click();
    await secondGate.pending.promise;
    await expect(
      viewer.getByRole("button", { name: "Stopping browser…", exact: true }),
    ).toBeDisabled();

    await page.getByRole("button", { name: new RegExp(`^${first.name}`) }).click();
    await expect(
      viewer.getByRole("button", { name: "Stopping browser…", exact: true }),
    ).toBeDisabled();
    await page.getByRole("button", { name: new RegExp(`^${second.name}`) }).click();
    firstGate.release.resolve();
    await firstGate.settled.promise;
    await expect
      .poll(
        async () => (await state()).sessions.find((item) => item.id === first.sessionId)?.status,
      )
      .toBe("stopped");
    // The second Stop is pending only for its own session; the stopped first profile can start.
    await expect(
      page.getByRole("button", { name: `Start ${first.name}`, exact: true }),
    ).toBeEnabled();
    await expect(
      viewer.getByRole("button", { name: "Stopping browser…", exact: true }),
    ).toBeDisabled();
    secondGate.release.resolve();
    await secondGate.settled.promise;
    await expect(
      viewer.getByRole("button", { name: "Stopping browser…", exact: true }),
    ).not.toBeVisible({ timeout: 30_000 });
  } finally {
    for (const gate of stops.values()) gate.release.resolve();
    await page.unrouteAll({ behavior: "wait" });
    for (const item of started) {
      const session = (await state()).sessions.find((session) => session.id === item.sessionId);
      if (session && (session.status === "running" || session.cleanupPending))
        await command({ type: "session.stop", sessionId: item.sessionId });
      await command({ type: "profile.delete", profileId: item.profileId });
    }
  }
});

test("browser start and stop feedback stays on the initiating controls", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command, state } = api(page.request);
  const name = `Lifecycle feedback ${Date.now()}`;
  const { profile } = await command({
    type: "profile.create",
    input: {
      name,
      engine: "chromium",
      interaction: "instant",
      startUrl: "http://127.0.0.1:4320/lab",
    },
  });
  if (!profile) throw new Error("The lifecycle practice profile was not created");
  const startPending = signal();
  const releaseStart = signal();
  const stopPending = signal();
  const releaseStop = signal();
  // Deliver the transient cleanup snapshot while the response is held open.
  let closing = false;
  await page.route("**/api/events", (route) => route.abort());
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as Awaited<ReturnType<typeof state>>;
    const current = snapshot.sessions.find((item) => item.profileId === profile.id);
    if (closing && current) current.cleanupPending = true;
    await route.fulfill({ response, json: snapshot });
  });
  await page.route("**/api/command", async (route) => {
    const type = route.request().postDataJSON()?.type;
    if (type === "session.start") {
      startPending.resolve();
      await releaseStart.promise;
    } else if (type === "session.stop") {
      stopPending.resolve();
      await releaseStop.promise;
    }
    await route.continue();
  });
  try {
    await page.reload();
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    await page.getByRole("button", { name: new RegExp(`^${name}`) }).click();
    const workspace = page.locator("#main-content");
    const beforeStart = await workspace.boundingBox();
    await page.getByRole("button", { name: `Start ${name}`, exact: true }).click();
    await startPending.promise;
    const viewer = page.getByRole("region", { name: "Browser viewer", exact: true });
    const starting = viewer
      .locator(".desk-heading")
      .getByRole("button", { name: "Starting browser…", exact: true });
    await expect(starting).toBeDisabled();
    await expect(starting).toHaveText("Starting…");
    expect(await workspace.boundingBox()).toEqual(beforeStart);
    await expect(page.getByText("Working…", { exact: true })).toHaveCount(0);
    releaseStart.resolve();
    await expect(page.getByText("You have control", { exact: true })).toBeVisible({
      timeout: 30_000,
    });

    const beforeStop = await workspace.boundingBox();
    await viewer.getByRole("button", { name: "Stop", exact: true }).click();
    await stopPending.promise;
    const stopping = viewer.getByRole("button", { name: "Stopping browser…", exact: true });
    await expect(stopping).toBeDisabled();
    await expect(stopping).toHaveText("Stopping…");
    expect(await workspace.boundingBox()).toEqual(beforeStop);
    await expect(page.getByText("Working…", { exact: true })).toHaveCount(0);
    closing = true;
    await expect(viewer.getByRole("heading", { name: "Closing the browser" })).toBeVisible({
      timeout: 10_000,
    });
    await expect(stopping).toHaveCount(1);
    await expect(viewer.getByText("Browser cleanup needs another attempt")).not.toBeVisible();
    closing = false;
    releaseStop.resolve();
    await expect(stopping).not.toBeVisible({ timeout: 30_000 });
    await expect(
      viewer.locator(".desk-heading").getByRole("button", { name: "Start session", exact: true }),
    ).toBeEnabled();
  } finally {
    releaseStart.resolve();
    releaseStop.resolve();
    await page.unrouteAll({ behavior: "wait" });
    const session = (await state()).sessions.find((item) => item.profileId === profile.id);
    if (session && (session.status === "running" || session.cleanupPending))
      await command({ type: "session.stop", sessionId: session.id });
    await command({ type: "profile.delete", profileId: profile.id });
  }
});

test("practice launch reports progress on both practice controls", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  const { command, state } = api(page.request);
  const createPending = signal();
  const releaseCreate = signal();
  const startPending = signal();
  const releaseStart = signal();
  let profileId: string | undefined;
  let rejectCreate = false;
  const failure = "Unable to create the practice profile. Try again.";
  await page.route("**/api/command", async (route) => {
    const intent = route.request().postDataJSON();
    if (intent.type === "profile.create" && intent.input?.tags?.includes("practice")) {
      if (rejectCreate)
        return route.fulfill({
          status: 503,
          contentType: "application/json",
          body: JSON.stringify({ error: { code: "WORKSPACE_UNAVAILABLE", message: failure } }),
        });
      createPending.resolve();
      await releaseCreate.promise;
      const response = await route.fetch();
      const result: CommandResult = await response.json();
      profileId = result.data.profile?.id;
      return route.fulfill({ response });
    }
    if (intent.type === "session.start" && intent.profileId === profileId) {
      startPending.resolve();
      await releaseStart.promise;
    }
    await route.continue();
  });
  try {
    const viewer = page.getByRole("region", { name: "Browser viewer", exact: true });
    const before = await page.locator("#main-content").boundingBox();
    await viewer.getByRole("button", { name: "Try the practice workspace", exact: true }).click();
    await createPending.promise;
    await expect(page.locator(".practice-nav")).toHaveAccessibleName("Starting practice browser…");
    await expect(
      viewer.getByRole("button", { name: "Starting practice browser…", exact: true }),
    ).toBeDisabled();
    expect(await page.locator("#main-content").boundingBox()).toEqual(before);
    releaseCreate.resolve();
    await startPending.promise;
    await expect(page.locator(".practice-nav")).toHaveAccessibleName("Starting practice browser…");
    await expect(
      viewer.getByRole("button", { name: "Starting practice browser…", exact: true }),
    ).toBeDisabled();
    releaseStart.resolve();
    await expect(page.getByText("You have control", { exact: true })).toBeVisible({
      timeout: 30_000,
    });
    await expect(page.locator(".practice-nav")).toHaveAccessibleName("Practice workspace");
    await expect(page.getByText("Working…", { exact: true })).toHaveCount(0);
    rejectCreate = true;
    await page.locator(".practice-nav").click();
    await expect(page.getByRole("alert").filter({ hasText: failure })).toBeVisible();
    await expect(page.locator(".practice-nav")).toHaveAccessibleName("Practice workspace");
    await expect(page.locator(".practice-nav")).toBeEnabled();
  } finally {
    releaseCreate.resolve();
    releaseStart.resolve();
    await page.unrouteAll({ behavior: "wait" });
    if (profileId) {
      const session = (await state()).sessions.find((item) => item.profileId === profileId);
      if (session && (session.status === "running" || session.cleanupPending))
        await command({ type: "session.stop", sessionId: session.id });
      await command({ type: "profile.delete", profileId });
    }
  }
});
