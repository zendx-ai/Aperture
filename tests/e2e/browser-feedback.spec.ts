import { testOrigin } from "./endpoint";
import { api } from "./api";
import { expect, test as base } from "@playwright/test";
import { createServer } from "node:http";
import type { CommandResult, Session } from "../../src/shared/types";

const test = base.extend<{ practiceUrl: string; filterSession: Session }>({
  // eslint-disable-next-line no-empty-pattern -- This controlled page has no dependent fixtures.
  practiceUrl: async ({}, use) => {
    const server = createServer((_request, response) => {
      response.setHeader("Content-Type", "text/html");
      response.end(`<!doctype html><title>Click practice</title>
        <style>html,body { margin:0; height:100% } button { width:100%; height:100%; font:32px sans-serif }</style>
        <button id="practice">Clicks: 0</button>
        <script>let clicks=0;document.querySelector('button').onclick=event=>{
          event.currentTarget.textContent='Clicks: '+(++clicks);
          if(location.pathname==='/route') {
            history.replaceState({},'', '/route?q='+clicks);
            document.title='Filter '+clicks;
          }
        }</script>`);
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
  filterSession: async ({ page, practiceUrl }, use) => {
    await page.goto("/");
    const { command } = api(page.request);
    const name = "Filter test " + Date.now();
    const profile = (
      await command({
        type: "profile.create",
        input: { name, interaction: "instant", startUrl: practiceUrl + "/route" },
      })
    ).profile!;
    const session = (
      await command({ type: "session.start", profileId: profile.id, display: "headless" })
    ).session!;
    try {
      await page.reload();
      await page.locator(".profile-select").filter({ hasText: name }).click();
      await expect(page.locator(".preview-image")).toBeVisible({ timeout: 20_000 });
      await use(session);
    } finally {
      await page.unrouteAll({ behavior: "wait" });
      await command({ type: "session.stop", sessionId: session.id });
      await command({ type: "profile.delete", profileId: profile.id });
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

test("a same-document filter change preserves typing and fences the prior frame", async ({
  page,
  practiceUrl,
  filterSession: session,
}) => {
  const { command } = api(page.request);
  const gate = signal();
  try {
    const image = page.locator(".preview-image");
    const original = await image.elementHandle();
    const oldURL = await image.evaluate((img: HTMLImageElement) => img.src);
    const future = new URL(oldURL);
    future.searchParams.set("generation", String(session.generation + 1));
    expect((await page.request.get(future.href)).status()).toBe(409);
    future.searchParams.delete("generation");
    expect((await page.request.get(future.href)).status()).toBe(400);
    await page.route("**/preview.jpg*", async (route) => {
      await gate.promise;
      await route.continue();
    });
    const manual = page.getByLabel("Text for focused browser element", { exact: true });
    await manual.fill("Draft for this document");
    const address = page.getByLabel("Browser address", { exact: true });
    await address.fill(practiceUrl + "/next");
    await command({
      type: "session.act",
      sessionId: session.id,
      requestId: crypto.randomUUID(),
      action: { type: "click", selector: "#practice" },
    });
    await expect(page.locator(".browser-tab.active")).toContainText("Filter 1", {
      timeout: 12_000,
    });
    await expect(address).toBeFocused();
    await expect(address).toHaveValue(practiceUrl + "/next");
    await expect(manual).toHaveValue("Draft for this document");
    expect(await original!.evaluate((img) => img.isConnected)).toBe(true);
    await expect(image).toBeHidden();
    expect((await page.request.get(oldURL)).status()).toBe(409);
    gate.resolve();
    await expect(image).toBeVisible({ timeout: 15_000 });
    await command({
      type: "session.act",
      sessionId: session.id,
      requestId: crypto.randomUUID(),
      action: { type: "navigate", url: practiceUrl + "/another" },
    });
    await expect(address).toHaveValue(practiceUrl + "/another", { timeout: 12_000 });
    await expect(manual).toHaveValue("");
  } finally {
    gate.resolve();
  }
});

test("successive preview conflicts each request fresh state before recovery", async ({
  page,
  filterSession,
}) => {
  const refreshed = new Set<number>();
  let conflicts = 0;
  await page.route("**/api/state", async (route) => {
    refreshed.add(conflicts);
    await route.continue();
  });
  // The next image is stale until the client retrieves the updated page revision.
  await page.route("**/api/sessions/" + filterSession.id + "/preview.jpg*", async (route) => {
    if (refreshed.has(2)) return route.continue();
    conflicts = refreshed.has(1) ? 2 : 1;
    await route.fulfill({ status: 409, contentType: "application/json", body: "{}" });
  });
  await expect(page.getByText("Preview is temporarily unavailable")).toBeVisible({
    timeout: 6_000,
  });
  await expect(page.locator(".preview-image")).toBeVisible({ timeout: 9_000 });
  expect([...refreshed]).toEqual(expect.arrayContaining([1, 2]));
});

test("a buffered wheel gesture stays on the original filter while a click is pending", async ({
  page,
  filterSession: session,
}) => {
  const { command } = api(page.request);
  const image = page.locator(".preview-image");
  const hold = signal();
  const scrolls: number[] = [];
  try {
    // Keep the desk busy after a real click and queue a scroll on its result.
    await page.route("**/api/command", async (route) => {
      const { action } = route.request().postDataJSON();
      if (action?.type === "scroll") scrolls.push(action.y);
      if (action?.type !== "pointer") return route.continue();
      const response = await route.fetch();
      expect(response.ok()).toBeTruthy();
      await hold.promise;
      await route.fulfill({ response });
    });
    await image.click({ position: { x: 26, y: 26 } });
    const title = page.locator(".browser-tab.active");
    await expect(title).toContainText("Filter 1", { timeout: 10_000 });
    await expect(image).toHaveAttribute("alt", /Filter 1/);
    await expect(image).toBeVisible();
    const wheel = (deltaY: number) =>
      image.evaluate(
        (img, deltaY) =>
          img.dispatchEvent(
            new WheelEvent("wheel", {
              deltaY,
              bubbles: true,
              cancelable: true,
            }),
          ),
        deltaY,
      );
    expect(await wheel(350)).toBe(false);
    await command({
      type: "session.act",
      sessionId: session.id,
      requestId: crypto.randomUUID(),
      action: { type: "click", selector: "#practice" },
    });
    await expect(title).toContainText("Filter 2", { timeout: 10_000 });
    await expect(image).toBeVisible();
    const accepted = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/command") &&
        response.request().postDataJSON()?.action?.type === "pointer",
    );
    hold.resolve();
    await accepted;
    await expect(page.getByRole("button", { name: "Stop", exact: true })).toBeEnabled();
    // A gesture on the new filter must arrive on its own, without the earlier delta.
    expect(await wheel(101)).toBe(false);
    await expect.poll(() => scrolls).toEqual([101]);
  } finally {
    hold.resolve();
  }
});

test("a new document cannot display or receive input through the previous preview", async ({
  page,
}) => {
  const { command } = api(page.request);
  await page.goto("/");
  const name = "Preview handoff " + Date.now();
  const profile = (
    await command({
      type: "profile.create",
      input: { name, startUrl: new URL("/lab", page.url()).href },
    })
  ).profile!;
  const session = (
    await command({ type: "session.start", profileId: profile.id, display: "headless" })
  ).session!;
  const gate = signal();
  try {
    await page.reload();
    await page.locator(".profile-select").filter({ hasText: name }).click();
    const viewer = page.locator(".preview-container");
    await expect(viewer).toHaveAttribute("aria-busy", "false", { timeout: 20_000 });
    const draft = page.getByLabel("Text for focused browser element", { exact: true });
    const oldURL = await viewer.locator("img").evaluate((img: HTMLImageElement) => img.src);
    await draft.fill("For the first tab only");
    await page.route("**/preview.jpg*", async (route) => {
      await gate.promise;
      await route.continue();
    });
    const address = page.getByLabel("Browser address", { exact: true });
    await address.fill(new URL("/lab/tasks", page.url()).href);
    await address.press("Enter");
    await expect(page.locator(".browser-tab.active")).toContainText("Collection practice", {
      timeout: 20_000,
    });
    await expect(viewer).toHaveAttribute("aria-busy", "true");
    // An earlier poll may reach the server after the page changed but before the UI learns of it.
    expect((await page.request.get(oldURL)).status()).toBe(409);
    await expect(viewer.getByText("Opening live preview…")).toBeVisible();
    await expect(draft).toHaveValue("");
    await expect(viewer.locator("img")).toHaveJSProperty("naturalWidth", 0);
    gate.resolve();
    await expect(viewer).toHaveAttribute("aria-busy", "false", { timeout: 20_000 });
    await expect(viewer.getByRole("img", { name: /Collection practice/ })).toBeVisible();
  } finally {
    gate.resolve();
    await command({ type: "session.stop", sessionId: session.id });
    await command({ type: "profile.delete", profileId: profile.id });
  }
});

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
      startUrl: `${testOrigin}/lab`,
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
