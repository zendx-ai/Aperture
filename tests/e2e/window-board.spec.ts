import { test, expect, type Page } from "@playwright/test";
import { api } from "./api";
import { newTaskConfig } from "../../src/ui/task.editor";
import type { CommandResult } from "../../src/shared/types";

async function windows(page: Page) {
  page.setDefaultTimeout(15_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: "Windows", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Windows");
  return page.getByLabel("Window command", { exact: true });
}
async function launchPair(page: Page) {
  const { command, state } = api(page.request);
  const original = (await state()).settings.maxSessions;
  const slots = (await state()).sessions.filter(
    (s) => s.status === "running" || s.status === "starting" || s.cleanupPending,
  ).length;
  if (original - slots < 2)
    await command({ type: "settings.update", input: { maxSessions: slots + 2 } });
  const ids: string[] = [];
  const cleanup = async () => {
    for (const id of ids)
      if ((await state()).sessions.some((s) => s.id === id && s.status === "running"))
        await command({ type: "session.stop", sessionId: id });
    if (original - slots < 2)
      await command({ type: "settings.update", input: { maxSessions: original } });
  };
  try {
    for (const url of ["/lab", "/lab/tasks"]) {
      const current = (
        await command({
          type: "session.quick",
          engine: "chromium",
          url: new URL(url, page.url()).href,
          display: "headless",
        })
      ).session!;
      ids.push(current.id);
    }
    const cards = ids.map((id) => page.locator('[data-session="' + id + '"]'));
    const numbers: string[] = [];
    for (const card of cards) {
      await expect(card.locator("img")).toBeVisible({ timeout: 30000 });
      numbers.push((await card.getAttribute("data-window"))!);
    }
    return { command, state, ids, cards, numbers, cleanup };
  } catch (err) {
    await cleanup();
    throw err;
  }
}
test("stop from the window board identifies the exact window and leaves its neighbour running", async ({
  page,
}) => {
  await windows(page);
  const { ids, cards, numbers, state, cleanup } = await launchPair(page);
  try {
    const target = cards[1];
    const address = target.getByRole("textbox", { name: "Address for window " + numbers[1] });
    const url = new URL("/lab/tasks?q=lamp", page.url());
    await address.focus();
    await expect(address).toHaveValue(new URL("/lab/tasks", page.url()).href);
    await address.fill(url.href);
    await address.press("Enter");
    await expect(address).toHaveValue(url.host + "/lab/tasks?…", { timeout: 20_000 });
    await address.focus();
    await expect(address).toHaveValue(url.href);
    await address.press("Escape");
    await target
      .getByRole("button", { name: "Show full address for window " + numbers[1] })
      .click();
    await cards[0].locator(".window-identity").click();
    await expect(address).toHaveValue(url.href);
    await target
      .getByRole("button", { name: "Hide full address for window " + numbers[1] })
      .click();
    await expect(address).toHaveValue(url.host + "/lab/tasks?…");
    const stop = target.getByRole("button", { name: "Stop window " + numbers[1], exact: true });
    await stop.click();
    const confirm = page.getByRole("dialog", { name: new RegExp("Stop window " + numbers[1]) });
    await expect(confirm).toContainText("Quick session");
    await expect(confirm.getByRole("button", { name: "Keep running" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(stop).toBeFocused();
    await stop.click();
    await confirm.getByRole("button", { name: "Stop session", exact: true }).click();
    await expect(target).toHaveCount(0, { timeout: 25_000 });
    await expect(cards[0]).toBeVisible();
    expect((await state()).sessions.find((s) => s.id === ids[0])?.status).toBe("running");
  } finally {
    await cleanup();
  }
});
test("a stop failure remains visible after the window's control changes", async ({ page }) => {
  await windows(page);
  const pair = await launchPair(page);
  const [id] = pair.ids;
  const message = "Cleanup did not complete. Retry Stop before reopening this profile.";
  try {
    await page.route("**/api/command", async (route) => {
      const request = route.request().postDataJSON();
      if (request.type !== "session.stop" || request.sessionId !== id) return route.continue();
      // Revocation replaces the active controls before the stop response reaches the UI.
      await pair.command({ type: "session.release", sessionId: id });
      await expect(pair.cards[0].getByText("Available to agents")).toBeVisible();
      await route.fulfill({
        status: 502,
        json: { error: { code: "browser_stop_failed", message } },
      });
    });
    await pair.cards[0]
      .getByRole("button", { name: "Stop window " + pair.numbers[0], exact: true })
      .click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Stop session", exact: true })
      .click();
    await expect(page.getByRole("alert").filter({ hasText: message })).toBeVisible({
      timeout: 15000,
    });
    await expect(pair.cards[1]).toBeVisible();
  } finally {
    await page.unroute("**/api/command");
    await pair.cleanup();
  }
});

test("window board routes typed commands to the displayed target and reviews multi-window collection", async ({
  page,
}) => {
  test.setTimeout(140_000);
  const entry = await windows(page);
  const { ids, cards, numbers, cleanup } = await launchPair(page);
  try {
    await cards[0].locator(".window-identity").click();
    await entry.fill("scroll down");
    await cards[1].locator(".window-identity").click();
    const request = page.waitForResponse(
      (r) => r.url().endsWith("/api/command") && r.request().postDataJSON()?.type === "session.act",
    );
    await entry.press("Enter");
    const sent = await request;
    expect(sent.request().postDataJSON()).toMatchObject({
      sessionId: ids[1],
      action: { type: "scroll" },
      expectedTarget: {
        pageId: expect.any(String),
        revision: expect.any(Number),
        generation: expect.any(Number),
      },
    });
    expect(sent.ok()).toBeTruthy();
    await expect(page.getByRole("status").filter({ hasText: "Scrolled down" })).toBeVisible();
    await entry.fill("scroll up");
    await page.getByRole("button", { name: "Command examples" }).click();
    await page.keyboard.press("Escape");
    await expect(entry).toHaveValue("scroll up");
    await entry.fill("Windows " + numbers.join(" and ") + " collect articles");
    const received: Promise<CommandResult>[] = [];
    page.on("response", (r) => {
      if (
        r.url().endsWith("/api/command") &&
        r.request().postDataJSON()?.type === "session.extract"
      )
        received.push(r.json());
    });
    await entry.press("Enter");
    const review = page.getByRole("group", { name: "Review command" });
    await expect(review).toBeVisible();
    await expect(review.getByRole("heading")).toBeFocused();
    expect(received).toHaveLength(0);
    await review.getByRole("button", { name: /Confirm|Collect/ }).click();
    await expect.poll(() => received.length).toBe(2);
    const results = await Promise.all(received);
    expect(results.every((item) => !item.state)).toBeTruthy();
    expect(
      results.every((r) => r.data.collection && r.data.collection.recordCount > 0),
    ).toBeTruthy();
    expect(new Set(results.map((r) => r.data.collection!.profileId)).size).toBe(2);
    await expect(page.locator(".window-feedback")).toContainText(/record/i);
    await page.getByRole("button", { name: "Pause previews" }).click();
    await expect(page.getByText("Previews paused").first()).toBeVisible();
    await page.getByRole("button", { name: "Resume previews" }).click();
    await page.getByRole("button", { name: "Dismiss result" }).click();
    await page.setViewportSize({ width: 390, height: 844 });
    await cards[0].locator(".window-identity").click();
    await expect(
      page.getByRole("textbox", { name: "Address for window " + numbers[0] }),
    ).toBeVisible();
    await expect(
      page.getByRole("textbox", { name: "Address for window " + numbers[1] }),
    ).toHaveCount(0);
    await expect
      .poll(() =>
        Promise.all(
          cards.map((card) =>
            card.evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight),
          ),
        ),
      )
      .toEqual([true, true]);
    await expect
      .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
      .toBeTruthy();
  } finally {
    await cleanup();
  }
});

async function fakeSpeech(page: Page) {
  await page.addInitScript(() => {
    const testHost = window as unknown as {
      SpeechRecognition: unknown;
      partial: () => void;
      respond: (line: string, final: boolean) => void;
      finish: () => void;
    };
    testHost.SpeechRecognition = class {
      onstart?: () => void;
      onresult?: (e: unknown) => void;
      onend?: () => void;
      onerror?: (e: unknown) => void;
      start() {
        const receive = this.onresult;
        const finish = this.onend;
        testHost.respond = (line, final) =>
          receive?.({ results: [{ 0: { transcript: line }, isFinal: final }] });
        testHost.finish = () => finish?.();
        testHost.partial = () => {
          receive?.({
            results: [
              { 0: { transcript: "scroll down" }, isFinal: true },
              { 0: { transcript: "in window two" }, isFinal: false },
            ],
          });
          finish?.();
        };
        this.onstart?.();
      }
      stop() {
        this.onend?.();
      }
      abort() {}
    };
  });
}
async function sendSpeech(page: Page, line: string, final = true) {
  return page.evaluate(
    ({ line, final }) => {
      const host = window as unknown as {
        respond: (line: string, final: boolean) => void;
        finish: () => void;
      };
      host.respond(line, final);
      if (final) host.finish();
    },
    { line, final },
  );
}
test("voice ignores interim and late transcripts, never reuses a closed target and protects other controllers", async ({
  page,
}) => {
  test.setTimeout(150_000);
  await fakeSpeech(page);
  const entry = await windows(page);
  const { ids, numbers, cards, command, cleanup } = await launchPair(page);
  const sent: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/command") && r.postDataJSON()?.type === "session.act")
      sent.push(r.postDataJSON()?.sessionId);
  });
  try {
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page
      .getByRole("combobox", { name: "Speech recognition", exact: true })
      .selectOption("browser");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    const speak = page.getByRole("button", { name: "Start voice command" });
    await speak.click();
    await page.getByRole("button", { name: "Use browser speech" }).click();
    await expect(page.getByText(/Listening/).first()).toBeVisible();
    const phrase = "Window " + numbers[1] + ", scroll down.";
    await sendSpeech(page, phrase, false);
    await expect(entry).toHaveValue(phrase);
    expect(sent).toHaveLength(0);
    await page.keyboard.press("Escape");
    await sendSpeech(page, phrase);
    await expect(page.locator(".window-feedback")).toContainText(/cancelled/i);
    await speak.click();
    await sendSpeech(page, phrase);
    await expect(page.locator(".window-feedback")).toContainText("Scrolled down");
    expect(sent).toEqual([ids[1]]);
    await speak.click();
    await sendSpeech(page, "Window " + numbers[1] + ", type redwood into search products.");
    const review = page.getByRole("group", { name: "Review command" });
    await expect(review).toContainText("Type “redwood” into “Search products”");
    expect(sent).toEqual([ids[1]]);
    await review.locator(".primary").click();
    await expect(page.locator(".window-feedback")).toContainText("Typed into");
    expect(sent).toEqual([ids[1], ids[1]]);
    await speak.click();
    await command({ type: "session.stop", sessionId: ids[1] });
    await expect(cards[1]).toHaveCount(0, { timeout: 20000 });
    const replacement = (
      await command({
        type: "session.quick",
        engine: "chromium",
        url: new URL("/lab", page.url()).href,
        display: "headless",
      })
    ).session!;
    ids.push(replacement.id);
    await expect(page.locator('[data-session="' + replacement.id + '"]')).toBeVisible();
    await sendSpeech(page, phrase);
    await expect(page.locator(".window-feedback")).toContainText(/changed|cancelled|closed/i);
    await command({
      type: "session.attention",
      sessionId: ids[0],
      reason: "Operator review fixture",
    });
    await expect(cards[0]).toContainText("Needs attention");
    await entry.fill("Window " + numbers[0] + " scroll down");
    await entry.press("Enter");
    await expect(page.locator(".window-feedback")).toContainText(/control|attention/);
    expect(sent).toEqual([ids[1], ids[1]]);
  } finally {
    await cleanup();
  }
});

test("interrupting multi-window work blocks duplicate sends and leaves later windows untouched", async ({
  page,
}) => {
  test.setTimeout(140_000);
  const entry = await windows(page);
  const { ids, numbers, cleanup } = await launchPair(page);
  let release!: () => void;
  const blocked = new Promise<void>((resolve) => {
    release = resolve;
  });
  const actions: string[] = [];
  await page.route("**/api/command", async (route) => {
    const body = route.request().postDataJSON();
    if (body.type !== "session.act") return route.continue();
    actions.push(body.sessionId);
    const response = await route.fetch();

    await blocked;
    await route.fulfill({ response });
  });
  try {
    await entry.fill("Windows " + numbers.join(" and ") + " scroll down");
    await entry.press("Enter");
    await expect(page.locator(".window-caption")).toContainText("Scrolling");
    await expect.poll(() => actions.length, { timeout: 12000 }).toBe(1);
    await page.getByRole("button", { name: "Cancel command" }).click();
    await expect(page.locator(".window-feedback")).toContainText(/stopping|waiting/i);
    await expect(entry).toHaveAttribute("readonly", "");
    await expect(page.getByRole("button", { name: "Start voice command" })).toBeDisabled();
    release();
    await expect(page.locator(".window-feedback")).toContainText(/already sent/i);
    await expect(entry).toBeEditable();
    expect(actions).toEqual([ids[0]]);
    await entry.fill("Window " + numbers[1] + ", scroll up");
    await entry.press("Enter");
    await expect(page.locator(".window-feedback")).toContainText("Scrolled up");
    expect(actions).toEqual(ids);
  } finally {
    release();
    await cleanup();
  }
});

for (const [language, audio] of [
  ["en", process.env.APERTURE_TEST_VOICE_WAV],
  ["zh", process.env.APERTURE_TEST_VOICE_ZH_WAV],
] as const) {
  if (!audio) continue;
  test(
    "recorded speech reaches only window two through the local recognizer (" + language + ")",
    async ({ playwright, baseURL, storageState }) => {
      test.setTimeout(140_000);
      const browser = await playwright.chromium.launch({
        args: [
          "--use-fake-device-for-media-stream",
          "--use-fake-ui-for-media-stream",
          "--use-file-for-fake-audio-capture=" + audio,
        ],
      });
      try {
        const page = await browser.newPage({ baseURL, storageState });
        await windows(page);
        const { ids, numbers, cleanup } = await launchPair(page);
        try {
          expect(numbers).toEqual(["1", "2"]);
          if (language !== "en") {
            await page.getByRole("button", { name: "Voice settings" }).click();
            await page.getByRole("combobox", { name: "Command language" }).selectOption(language);
            await page.getByRole("button", { name: "Done", exact: true }).click();
          }
          const voice = page.waitForResponse(
            (r) => r.url().includes("/api/voice/transcribe?language=" + language),
            {
              timeout: 60000,
            },
          );
          const actions: string[] = [];
          page.on("request", (r) => {
            if (r.url().endsWith("/api/command") && r.postDataJSON()?.type === "session.act")
              actions.push(r.postDataJSON()?.sessionId);
          });
          await page.getByRole("button", { name: "Start voice command" }).click();
          expect((await voice).ok()).toBeTruthy();
          await expect(page.locator(".window-feedback")).toContainText(/Scrolled down.*Window 2/i);
          expect(actions).toEqual([ids[1]]);
        } finally {
          await cleanup();
        }
      } finally {
        await browser.close();
      }
    },
  );
}

test("push to talk stops on release, drops incomplete speech and cancels when the operator switches windows", async ({
  page,
}) => {
  test.setTimeout(145_000);
  await fakeSpeech(page);
  const entry = await windows(page);
  const { cards, cleanup } = await launchPair(page);
  const actions: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/command") && r.postDataJSON()?.type === "session.act")
      actions.push(r.postDataJSON().sessionId);
  });
  try {
    await cards[0].locator(".window-identity").click();
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Speech recognition" }).selectOption("browser");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    const mic = page.getByRole("button", { name: "Start voice command" });
    await mic.click();
    await page.getByRole("button", { name: "Use browser speech" }).click();
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await cards[1].locator(".window-identity").click();
    await expect(page.locator(".window-feedback")).toContainText("Command cancelled");
    await sendSpeech(page, "scroll down");
    await entry.fill("keep this");
    await entry.press("End");
    await entry.press("Space");
    await expect(entry).toHaveValue("keep this ");
    await entry.fill("Collect articles");
    await page.getByRole("heading", { level: 1 }).click();
    await page.keyboard.down("Space");
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await sendSpeech(page, "scroll down", false);
    await expect(entry).toHaveValue("scroll down");
    await page.keyboard.up("Space");
    await expect(page.locator(".window-feedback")).toContainText("No speech recognized");
    await expect(entry).toHaveValue("Collect articles");
    await sendSpeech(page, "scroll down");
    await expect(entry).toHaveValue("Collect articles");
    await mic.click();
    await page.evaluate(() => (window as unknown as { partial: () => void }).partial());
    await expect(page.locator(".window-feedback")).toContainText("No speech recognized");
    await expect(entry).toHaveValue("Collect articles");
    await mic.click();
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(page.locator(".window-feedback")).toContainText("cancelled");
    await sendSpeech(page, "scroll down");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(entry).toHaveValue("Collect articles");
    await expect(mic).toBeEnabled();
    expect(actions).toEqual([]);
  } finally {
    await cleanup();
  }
});

test("Windows cancels reviewed input on disconnection and restores live previews after reconnect", async ({
  page,
}) => {
  test.setTimeout(150_000);
  let offline = false;
  await page.route("**/api/events", (route) => route.abort());
  await page.route("**/api/state", (route) =>
    offline ? route.abort("internetdisconnected") : route.continue(),
  );
  await page.route("**/api/voice", (route) =>
    route.fulfill({ json: { available: false, reason: "Local speech is not configured." } }),
  );
  const entry = await windows(page);
  const { cards, cleanup } = await launchPair(page);
  const acted: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/command")) acted.push(r.postDataJSON()?.type);
  });
  try {
    const mic = page.getByRole("button", { name: "Start voice command" });
    await mic.click();
    await page.getByText("Set up local speech", { exact: true }).click();
    await expect(page.locator(".voice-preferences")).toContainText("APERTURE_WHISPER_CLI");
    await page.keyboard.press("Escape");
    await entry.fill("Collect articles");
    await entry.press("Enter");
    await expect(page.getByRole("group", { name: "Review command" })).toBeVisible();
    offline = true;
    const reconnect = page.getByRole("button", { name: "Reconnect", exact: true });
    await expect(reconnect).toBeVisible({ timeout: 20_000 });
    await expect(page.locator(".window-review")).toHaveCount(0);
    await expect(mic).toBeDisabled();
    await page.getByRole("heading", { level: 1 }).click();
    await page.keyboard.press("Space");
    await expect(page.locator(".voice-preferences")).toHaveCount(0);
    await expect(cards[0]).toContainText("Reconnect to see");
    offline = false;
    await reconnect.click();
    await expect(mic).toBeEnabled();
    await expect(cards[0].locator("img")).toBeVisible({ timeout: 20_000 });
    await expect(page.locator(".window-review")).toHaveCount(0);
    expect(acted).not.toContain("session.extract");
    expect(acted).not.toContain("session.act");
  } finally {
    offline = false;
    await cleanup();
  }
});

test("four live windows fit on desktop with a bounded preview queue and touch navigation", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await windows(page);
  const sessions = await launchPair(page);
  try {
    const more = await launchPair(page);
    try {
      const all = [...sessions.cards, ...more.cards];
      const four = page.locator(".window-card");
      await expect(four).toHaveCount(4);
      await expect(page.getByRole("button", { name: "Quick session", exact: true })).toBeDisabled();
      await expect(
        page.getByRole("button", { name: "Practice workspace", exact: true }),
      ).toBeDisabled();
      await page.getByRole("button", { name: "Pause previews" }).click();
      await expect(page.getByText("Previews paused")).toHaveCount(4);
      let pending = 0,
        highWater = 0;
      const requested = new Set<string>();
      let allow!: () => void;
      const held = new Promise<void>((resolve) => {
        allow = resolve;
      });
      await page.route("**/preview.jpg?overview=1", async (route) => {
        requested.add(route.request().url());
        pending++;
        highWater = Math.max(pending, highWater);
        await held;
        pending--;
        await route.continue();
      });
      try {
        await page.getByRole("button", { name: "Resume previews" }).click();
        await expect.poll(() => pending).toBe(2);
      } finally {
        allow();
      }
      await expect.poll(() => requested.size, { timeout: 20_000 }).toBe(4);
      expect(highWater).toBe(2);
      await page.unroute("**/preview.jpg?overview=1");
      await all[3].locator(".window-identity").click();
      await page.getByRole("textbox", { name: "Window command" }).fill("Window 4, show controls");
      await page.getByRole("button", { name: "Run window command" }).click();
      await expect(page.locator(".window-feedback")).toContainText("Window 4");
      await page.getByRole("button", { name: "Dismiss result" }).click();
      for (const size of [
        { width: 1440, height: 900 },
        { width: 1040, height: 768 },
        { width: 860, height: 620 },
        { width: 390, height: 844 },
      ]) {
        await page.setViewportSize(size);
        await expect
          .poll(() =>
            four.evaluateAll((cards) =>
              cards.every((card) => {
                const box = card.getBoundingClientRect();
                return (
                  box.top >= 0 &&
                  box.bottom <= innerHeight &&
                  box.left >= 0 &&
                  box.right <= innerWidth
                );
              }),
            ),
          )
          .toBe(true);
        await expect(page.getByRole("group", { name: "Controls for window 4" })).toBeVisible();
        if (size.width === 860) {
          await expect(
            page.getByRole("button", { name: "Stop window 4", exact: true }).getByText("Stop"),
          ).toBeInViewport({ ratio: 1 });
          await expect(page.getByTitle("Settings", { exact: true })).toBeInViewport({ ratio: 1 });
        }
      }
      await all[1].locator(".window-identity").click();
      await expect(page.getByRole("group", { name: "Controls for window 2" })).toBeVisible();
      await expect(page.getByRole("button", { name: "Scroll down in window 2" })).toBeEnabled();
      await expect(page.getByRole("textbox", { name: "Address for window 4" })).toHaveCount(0);
      await sessions.command({ type: "session.release", sessionId: sessions.ids[0] });
      await sessions.command({
        type: "session.attention",
        sessionId: sessions.ids[1],
        reason: "Check the review queue",
      });
      for (const [i, label] of [
        "Available to agents",
        "Needs attention",
        "Your control",
      ].entries()) {
        const status = all[i].locator(".window-control");
        await expect(status).toContainText(label);
        await expect(status).toBeVisible();
        await expect
          .poll(() => status.evaluate((e) => parseFloat(getComputedStyle(e).fontSize)))
          .toBeGreaterThanOrEqual(11);
      }
    } finally {
      await more.cleanup();
    }
  } finally {
    await sessions.cleanup();
  }
});

test("spoken plans save distinct results across windows and stop at the first check that fails", async ({
  page,
}) => {
  test.setTimeout(130_000);
  await fakeSpeech(page);
  const entry = await windows(page);
  const { numbers, ids, cleanup } = await launchPair(page);
  try {
    const sent: string[] = [];
    page.on("request", (request) => {
      if (!request.url().endsWith("/api/command")) return;
      const command = request.postDataJSON();
      if (command.type === "session.act" || command.type === "session.extract")
        sent.push((command.action?.type ?? "collect") + ":" + command.sessionId);
    });
    await entry.fill("Window " + numbers[0] + ", scroll down then delete profile");
    await entry.press("Enter");
    await expect(page.locator(".window-feedback.error")).toBeVisible();
    expect(sent).toEqual([]);
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Speech recognition" }).selectOption("browser");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByRole("button", { name: "Start voice command" }).click();
    await page.getByRole("button", { name: "Use browser speech" }).click();
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await sendSpeech(
      page,
      "Windows " + numbers.join(" and ") + ", scroll down then collect articles.",
    );
    const review = page.getByRole("group", { name: "Review command" });
    await expect(review).toContainText("Collect articles");
    await expect(review.getByRole("listitem")).toHaveCount(2);
    expect(sent).toEqual([]);
    await review.getByRole("button", { name: "Run plan" }).click();
    await expect(page.locator(".window-feedback")).toContainText("2 steps completed");
    await expect(page.locator(".window-captures button")).toHaveCount(2);
    expect(sent).toEqual([
      "scroll:" + ids[0],
      "scroll:" + ids[1],
      "collect:" + ids[0],
      "collect:" + ids[1],
    ]);
    await entry.fill(
      "Window " +
        numbers[0] +
        ", collect headings then check for Missing123xx then window " +
        numbers[1] +
        ", scroll up",
    );
    await entry.press("Enter");
    await review.getByRole("button", { name: "Run plan" }).click();
    await expect(page.locator(".window-feedback.error")).toContainText("Step 2 of 3");
    await expect(page.locator(".window-captures button")).toHaveCount(1);
    expect(sent.slice(4)).toEqual(["collect:" + ids[0], "wait:" + ids[0]]);
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Command language" }).selectOption("fr");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    const mic = page.getByRole("button", { name: "Start voice command" });
    await mic.click();
    await sendSpeech(page, "Collecte les articles puis une action inconnue");
    await expect(page.locator(".window-feedback.error")).toContainText("Examples");
    await expect(entry).toHaveValue("Collecte les articles puis une action inconnue");
    await mic.click();
    await sendSpeech(
      page,
      "Dans toutes les fenêtres, collecte les articles. Puis collecte les liens.",
    );
    await expect(review.getByRole("listitem")).toHaveCount(2);
    await expect(review.getByRole("listitem").nth(1)).toContainText(
      "Windows " + numbers.join(", ") + " · Collect links",
    );
    await review.getByRole("button", { name: "Cancel" }).click();
    expect(sent).toHaveLength(6);
  } finally {
    await cleanup();
  }
});

test("voice assignment works before launch and keeps static binding through cancellation and conflicting edits", async ({
  page,
}) => {
  await fakeSpeech(page);
  const entry = await windows(page);
  const { command, state } = api(page.request);
  const suffix = Date.now();
  const name = "Research " + suffix;
  const saved = (await command({ type: "profile.create", input: { name } })).profile!;
  const first = (
    await command({
      type: "proxy.create",
      requestId: "voice-" + suffix,
      input: { name: "Office " + suffix, server: "http://voice-" + suffix + ".invalid:81" },
    })
  ).proxy!;
  const get = async () => (await state()).profiles.find((p) => p.id === saved.id)!;
  try {
    await windows(page);
    await expect(entry).toBeVisible();
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Speech recognition" }).selectOption("browser");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByRole("button", { name: "Start voice command" }).click();
    await page.getByRole("button", { name: "Use browser speech" }).click();
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await sendSpeech(page, "Assign dynamic proxy " + first.name + " to profile " + name + ".");
    const review = page.getByRole("group", { name: "Review command" });
    const save = review.getByRole("button", { name: "Save assignment" });
    await expect(review).toContainText(first.host);
    expect((await get()).proxyId).toBeNull();
    await save.click();
    await expect(page.locator(".window-feedback")).toContainText("Saved connection");
    expect((await get()).proxyId).toBe(first.id);
    const fixed =
      "Assign static proxy " + first.name + " to profile " + name + " with IP 203.0.113.7";
    await entry.fill(fixed);
    await entry.press("Enter");
    await expect(review).toContainText("203.0.113.7");
    await review.getByRole("button", { name: "Cancel", exact: true }).click();
    expect((await get()).expectedProxyIp).toBeUndefined();
    await entry.fill(fixed);
    await entry.press("Enter");
    await expect(save).toBeVisible();
    await command({ type: "proxy.update", proxyId: first.id, input: { port: 82 } });
    await save.click();
    await expect(page.locator(".window-feedback.error")).toContainText(/changed/);
    expect((await get()).expectedProxyIp).toBeUndefined();
    await expect
      .poll(async () => {
        await entry.fill(fixed);
        await entry.press("Enter");
        await expect(review).toBeVisible();
        if ((await review.innerText()).includes(":82")) return true;
        await page.keyboard.press("Escape");
        return false;
      })
      .toBe(true);
    await save.click();
    await expect(page.locator(".window-feedback")).toContainText("Saved connection");
    expect((await get()).expectedProxyIp).toBe("203.0.113.7");
    await entry.fill("Assign dynamic proxy " + first.name + " to profile " + name);
    await entry.press("Enter");
    await expect(page.locator(".window-feedback.error")).toContainText("required IP");
  } finally {
    await command({
      type: "profile.update",
      profileId: saved.id,
      input: { proxyId: null, expectedProxyIp: null },
    });
    await command({ type: "proxy.delete", proxyId: first.id });
    await command({ type: "profile.delete", profileId: saved.id });
  }
});

test("assistant shares only approved context and rejects invalid suggestions before any step", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await fakeSpeech(page);
  await page.route("**/api/voice", (route) =>
    route.fulfill({
      json: { available: false, planner: { available: true, model: "Fixture only" } },
    }),
  );
  const entry = await windows(page);
  const { cards, numbers, ids, cleanup } = await launchPair(page);
  try {
    await cards[1].locator(".window-identity").click();
    const review = page.getByRole("group", { name: "Review command" });
    const requests: Record<string, unknown>[] = [];
    const sent: string[] = [];
    let steps = ["Window " + numbers[0] + ", scroll down", "All windows, click Submit"];
    await page.route("**/api/voice/plan", async (route) => {
      requests.push(route.request().postDataJSON());
      await route.fulfill({ json: { message: "Steps are a suggestion", steps } });
    });
    page.on("request", (r) => {
      if (!r.url().endsWith("/api/command")) return;
      const c = r.postDataJSON();
      if (c.type === "session.act" || c.type === "session.extract")
        sent.push((c.action?.type ?? "collect") + ":" + c.sessionId);
    });
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Speech recognition" }).selectOption("browser");
    const language = page.getByRole("combobox", { name: "Command language" });
    await expect(language.locator("option")).toHaveCount(17);
    await language.selectOption("es");
    await page.getByText("Other languages and regions", { exact: true }).click();
    await page.getByRole("textbox", { name: "Language code" }).fill("es_MX");
    await page.getByRole("button", { name: "Use code" }).click();
    await expect(language).toHaveValue("es-MX");
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByRole("button", { name: "Planning assistant" }).click();
    await expect(page.locator(".window-assistant")).toContainText("Fixture only");
    const mic = page.getByRole("button", { name: "Start voice command" });
    await mic.click();
    await page.getByRole("button", { name: "Use browser speech" }).click();
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await sendSpeech(page, "Recopila las noticias.");
    await expect(page.locator(".window-feedback.error")).toBeVisible();
    expect(requests).toEqual([
      {
        language: "es-MX",
        request: "Recopila las noticias.",
        selected: Number(numbers[1]),
        windows: [Number(numbers[1])],
      },
    ]);
    expect(sent).toEqual([]);
    steps = [
      "Window " + numbers[1] + ", type evergreen into Search products",
      "Window " + numbers[0] + ", collect articles",
    ];
    await page.getByRole("combobox", { name: "Assistant windows" }).selectOption("all");
    await expect(page.locator(".window-caption")).toContainText(
      "Assistant · Windows " + numbers.join(", "),
    );
    for (const card of cards) await expect(card).toHaveAttribute("data-selected", "true");
    await page.getByRole("checkbox", { name: /Review control names/ }).check();
    await entry.fill("Busca evergreen y guarda los artículos.");
    await entry.press("Enter");
    await expect(review).toContainText("Search products");
    expect(requests).toHaveLength(1);
    await review.getByRole("button", { name: "Send labels" }).click();
    await expect(review).toContainText("Review suggested plan");
    expect(requests[1].windows).toEqual(numbers.map(Number));
    expect(requests[1].controls).toContain("Search products");
    await review.getByRole("button", { name: "Run plan" }).click();
    await expect(review).toContainText("Type “evergreen” into “Search products”");
    expect(sent).toEqual([]);
    await review.getByRole("button", { name: /Type in window/ }).click();
    await expect(page.locator(".window-feedback")).toContainText("2 steps completed");
    expect(sent).toEqual(["fill:" + ids[1], "collect:" + ids[0]]);
    await expect(page.getByRole("checkbox", { name: /Review control names/ })).not.toBeChecked();
    steps = ["All windows, collect articles"];
    const incomplete = "In alle vensters, verzamel artikelen daarna verzamelings.";
    await entry.fill(incomplete);
    await entry.press("Enter");
    await expect(page.locator(".window-feedback.error")).toContainText("missed a step");
    await expect(review).toBeHidden();
    await expect(entry).toHaveValue(incomplete);
    expect(sent).toEqual(["fill:" + ids[1], "collect:" + ids[0]]);
    await windows(page);
    await page.getByRole("button", { name: "Voice settings" }).click();
    await expect(language).toHaveValue("es-MX");
    await expect(page.getByRole("button", { name: "Planning assistant" })).toHaveAttribute(
      "aria-pressed",
      "false",
    );
  } finally {
    await cleanup();
  }
});

test("a reviewed sequence binds each navigation to its returned page before collecting", async ({
  page,
}) => {
  test.setTimeout(160_000);
  const entry = await windows(page);
  const { ids, numbers, cleanup } = await launchPair(page);
  try {
    const destination = new URL("/lab/tasks", page.url()).href;
    const feedback = page.locator(".window-feedback");
    const review = page.getByRole("group", { name: "Review command" });
    const receipts: Promise<CommandResult>[] = [];
    page.on("response", (reply) => {
      if (
        reply.url().endsWith("/api/command") &&
        reply.request().postDataJSON().type === "session.extract"
      )
        receipts.push(reply.json());
    });
    await entry.fill("Window " + numbers[0] + ", open " + destination + " then collect articles");
    await entry.press("Enter");
    await review.getByRole("button", { name: "Run plan" }).click();
    await expect(review).toContainText(destination);
    await review.getByRole("button", { name: "Confirm action" }).click();
    await expect(review).toContainText("New page", { timeout: 30000 });
    expect(receipts).toHaveLength(0);
    await review.getByRole("button", { name: "Collect records" }).click();
    await expect(feedback).toContainText("2 steps completed");
    expect(receipts).toHaveLength(1);
    const result = await receipts[0];
    expect(result.data.collection?.profileId).toEqual(
      result.state?.sessions.find((s) => s.id === ids[0])?.profileId,
    );
    expect(result.data.collection?.recordCount).toBeGreaterThan(0);
  } finally {
    await cleanup();
  }
});

test("speech launches a saved profile and runs a named recipe with reviewed limits", async ({
  page,
}) => {
  test.setTimeout(210_000);
  await fakeSpeech(page);
  const { command, state } = api(page.request);
  await windows(page);
  const suffix = Date.now();
  const origin = new URL(page.url()).origin;
  const profile = (
    await command({
      type: "profile.create",
      input: { name: "Studio " + suffix, engine: "chromium", startUrl: origin + "/lab" },
    })
  ).profile!;
  const config = newTaskConfig(
    profile.id,
    (await command({ type: "task.defaults" })).taskDefaults!,
  );
  config.source = { url: origin + "/lab/tasks", ready: { selector: "#records", state: "visible" } };
  config.allowedOrigins = [origin];
  config.collection = {
    rows: "#records article",
    identity: ["id"],
    next: { kind: "next-link", selector: "a[rel=next]" },
    fields: [
      {
        name: "id",
        type: "string",
        source: { read: "attribute", attribute: "data-id" },
        required: true,
        normalize: "none",
      },
    ],
  };
  const task = (
    await command({
      type: "task.save",
      requestId: crypto.randomUUID(),
      input: { name: "Headlines " + suffix, config },
    })
  ).task!;
  await windows(page);
  const review = page.getByRole("group", { name: "Review command" });
  const button = page.getByRole("button", { name: "Start voice command" });
  await page.getByRole("button", { name: "Voice settings" }).click();
  await page.getByRole("combobox", { name: "Speech recognition" }).selectOption("browser");
  await page.getByRole("button", { name: "Done", exact: true }).click();
  await button.click();
  await page.getByRole("button", { name: "Use browser speech" }).click();
  await expect(page.locator(".window-caption")).toContainText("Listening");
  await sendSpeech(page, "Start profile " + profile.name + ".");
  await expect(review).toContainText(origin + "/lab");
  const launched = page.waitForResponse(
    (r) => r.url().endsWith("/api/command") && r.request().postDataJSON().type === "session.start",
    { timeout: 60000 },
  );
  await review.getByRole("button", { name: "Start browser" }).click();
  const s = ((await (await launched).json()) as CommandResult).data.session!;
  try {
    expect(s.profileId).toBe(profile.id);
    await expect(page.locator('[data-session="' + s.id + '"]')).toBeVisible();
  } finally {
    await command({ type: "session.stop", sessionId: s.id });
  }
  await expect(page.locator('[data-session="' + s.id + '"]')).toHaveCount(0, { timeout: 30000 });
  await button.click();
  await expect(page.locator(".window-caption")).toContainText("Listening");
  await sendSpeech(page, "Run task " + task.name + ".");
  await expect(review).toContainText(task.name);
  await expect(review).toContainText("records from");
  await expect(review).toContainText(origin);
  const started = page.waitForResponse(
    (r) => r.url().endsWith("/api/command") && r.request().postDataJSON().type === "run.start",
  );
  await review.getByRole("button", { name: "Queue run" }).click();
  const response = await started;
  expect(response.request().postDataJSON()).toMatchObject({
    taskId: task.id,
    input: { taskRevision: task.revision },
    expectedProfile: { id: profile.id },
  });
  await expect(page.locator(".window-feedback")).toContainText("Run queued");
  await page.getByRole("button", { name: "View run", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Tasks");
  await expect(page.locator(".task-detail")).toContainText(task.name);
  await expect(page.locator(".task-run")).toBeVisible();
  const run = ((await response.json()) as CommandResult).data.run!;
  await expect
    .poll(
      async () => (await command({ type: "run.get", runId: run.id, omitState: true })).run?.status,
      { timeout: 110000, intervals: [500, 1000, 2000] },
    )
    .toBe("completed");
  expect((await command({ type: "run.records", runId: run.id })).records?.items).toHaveLength(5);
  expect((await state()).runs.filter((r) => r.taskId === task.id)).toHaveLength(1);
  await command({
    type: "task.archive",
    taskId: task.id,
    requestId: crypto.randomUUID(),
    input: { expectedRevision: task.revision, archived: true },
  });
});

test("narrow voice help and long assignment reviews stay readable and editable", async ({
  page,
}) => {
  const entry = await windows(page);
  await page.setViewportSize({ width: 360, height: 740 });
  const examples = page.getByRole("button", { name: "Command examples" });
  const tray = page.locator(".windows-command .window-tray");
  const fits = async () => {
    await expect(tray).toBeVisible();
    await expect
      .poll(() => tray.evaluate((el) => el.scrollWidth - el.clientWidth))
      .toBeLessThanOrEqual(1);
    await expect
      .poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth))
      .toBeLessThanOrEqual(1);
  };
  await examples.click();
  await fits();
  const done = tray.getByRole("button", { name: "Done" });
  await expect(done).toBeInViewport();
  await tray.getByRole("button", { name: /Assign static proxy/ }).click();
  await expect(entry).toHaveValue(/Assign static proxy/);
  await page.getByRole("button", { name: "Voice settings" }).click();
  await page.getByRole("combobox", { name: "Command language" }).selectOption("de");
  await fits();
  await done.click();
  await examples.click();
  await fits();
  await tray.getByRole("button", { name: "Artikel sammeln", exact: true }).click();
  await expect(entry).toHaveValue("Artikel sammeln");
  await examples.click();
  await tray.getByRole("button", { name: /statischen Proxy/ }).click();
  await expect(entry).toHaveValue(/statischen Proxy/);
});

test("a first-time operator can find voice by goal, try a plan, and collect without typing", async ({
  page,
}) => {
  test.setTimeout(170000);
  await page.route("**/api/voice", (route) =>
    route.fulfill({ json: { available: false, planner: { available: false } } }),
  );
  await page.goto("/");
  await page.getByRole("button", { name: "Pages & profiles", exact: true }).click();
  const search = page.getByRole("combobox", { name: "Search pages" });
  await search.fill("voice");
  await expect(
    page
      .getByRole("dialog", { name: "Pages and profiles" })
      .getByRole("option", { selected: true }),
  ).toContainText("Windows");
  await search.press("Enter");
  const assistant = page.getByRole("button", { name: "Planning assistant" });
  await assistant.click();
  const setup = page.getByRole("region", { name: "Set up the assistant" });
  await expect(setup).toBeVisible();
  await expect(setup).toContainText("npm run setup:assistant");
  await setup.getByRole("button", { name: "Done" }).click();
  await expect(assistant).toBeFocused();
  const { cards, ids, cleanup } = await launchPair(page);
  try {
    const review = page.getByRole("group", { name: "Review command" });
    await page.getByRole("button", { name: "Collect from windows" }).click();
    await page.getByRole("combobox", { name: "Collect from", exact: true }).selectOption("all");
    await expect(page.locator(".window-caption")).toContainText("Collect · Windows");
    for (const card of cards) await expect(card).toHaveAttribute("data-selected", "true");
    await cards[1].locator(".window-identity").click();
    await expect(page.getByRole("combobox", { name: "Collect from", exact: true })).toHaveValue(
      ids[1],
    );
    await expect(cards[0]).toHaveAttribute("data-selected", "false");
    await page.getByRole("combobox", { name: "Collect from", exact: true }).selectOption("all");
    await cards[1].locator(".window-identity").click();
    await expect(page.getByRole("combobox", { name: "Collect from", exact: true })).toHaveValue(
      ids[1],
    );
    await page.getByRole("combobox", { name: "Collect from", exact: true }).selectOption("all");
    await page.getByRole("combobox", { name: "Content to collect" }).selectOption("articles");
    await page.getByRole("button", { name: "Review collection" }).click();
    await expect(review).toContainText("Collect articles");
    await expect(cards[0]).toHaveAttribute("data-selected", "true");
    await expect(cards[1]).toHaveAttribute("data-selected", "true");
    await review.getByRole("button", { name: "Collect records" }).click();
    await expect(page.locator(".window-captures button")).toHaveCount(2, { timeout: 30000 });
    await page.locator(".window-captures button").first().click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Collections");
  } finally {
    await cleanup();
  }
});

test("partial plan cancellation reports the action that finished and keeps long review buttons in view", async ({
  page,
}) => {
  test.setTimeout(140000);
  const entry = await windows(page);
  const { numbers, ids, cleanup } = await launchPair(page);
  try {
    await page.setViewportSize({ width: 390, height: 730 });
    const actions: string[] = [];
    page.on("request", (request) => {
      if (request.url().endsWith("/api/command") && request.postDataJSON().type === "session.act")
        actions.push(request.postDataJSON().sessionId);
    });
    const line =
      "Window " +
      numbers[0] +
      ", scroll down then window " +
      numbers[1] +
      ", type oak into Search products then " +
      Array(6).fill("all windows, collect articles").join(" then ");
    await entry.fill(line);
    await entry.press("Enter");
    const review = page.getByRole("group", { name: "Review command" });
    await expect(review.getByRole("button", { name: "Run plan" })).toBeInViewport();
    await expect(review.getByRole("button", { name: "Cancel" })).toBeInViewport();
    const more = review.getByRole("button", { name: "More details" });
    await expect(more).toBeEnabled();
    const approve = review.getByRole("button", { name: "Run plan" });
    const before = await approve.boundingBox();
    await more.focus();
    for (let page = 0; page < 8 && (await more.isEnabled()); page++) {
      await more.press("Enter");
    }
    await expect(more).toBeDisabled();
    await expect(more).toBeFocused();
    await more.press("Enter");
    await expect(approve).toBeInViewport();
    expect(await approve.boundingBox()).toEqual(before);
    await review.getByRole("region", { name: "Review details" }).press("Home");
    await expect(more).toBeEnabled();
    await review.getByRole("button", { name: "Edit request" }).click();
    await expect(entry).toHaveValue(line);
    expect(actions).toEqual([]);
    await entry.press("Enter");
    await review.getByRole("button", { name: "Run plan" }).click();
    await expect(review).toContainText("Search products");
    await review.getByRole("button", { name: "Cancel" }).click();
    await expect(page.locator(".window-feedback")).toContainText(/1 of 8/);
    await expect(page.locator(".window-feedback")).toContainText("Window " + numbers[0]);
    await expect(page.locator(".window-feedback")).toContainText(/scroll/i);
    expect(actions).toEqual([ids[0]]);
  } finally {
    await cleanup();
  }
});

test("an example in an empty workspace gives a next action and preserves the draft", async ({
  page,
}) => {
  const { command, state } = api(page.request);
  const initial = await state();
  const original = initial.settings.maxSessions;
  const slots = initial.sessions.filter(
    (s) => s.status === "running" || s.status === "starting" || s.cleanupPending,
  ).length;
  const known = new Set(initial.sessions.map((s) => s.id));
  await page.route("**/api/state", async (route) => {
    const response = await route.fetch();
    const data = await response.json();
    await route.fulfill({
      response,
      json: {
        ...data,
        sessions: data.sessions.filter((s: { id: string }) => !known.has(s.id)),
        settings: { ...data.settings, maxSessions: 1 },
        profiles: [],
        tasks: [],
        taskCount: 0,
      },
    });
  });
  const entry = await windows(page);
  await page.setViewportSize({ width: 390, height: 780 });
  await page.getByRole("button", { name: "Command examples", exact: true }).click();
  await page.getByRole("button", { name: "Collect articles", exact: true }).click();
  await expect(entry).toHaveValue("Collect articles");
  await expect(page.locator(".window-feedback")).toContainText(/open a practice|create a profile/i);
  await expect(page.getByRole("button", { name: "Run window command" })).toBeDisabled();
  await entry.fill("Collect links");
  await expect(page.locator(".window-feedback")).toContainText(/open a practice/i);
  let created: string | undefined;
  try {
    if (original !== slots + 1)
      await command({ type: "settings.update", input: { maxSessions: slots + 1 } });
    const pending = page.waitForResponse(
      (reply) =>
        reply.url().endsWith("/api/command") &&
        reply.request().postDataJSON()?.type === "session.quick",
    );
    await page.getByRole("button", { name: "Open practice window" }).click();
    const result = await pending;
    expect(result.ok()).toBeTruthy();
    created = ((await result.json()) as CommandResult).data.session!.id;
    await expect(page.getByRole("button", { name: "Run window command" })).toBeEnabled();
    await expect(entry).toHaveValue("Collect links");
    await expect(page.locator(".window-feedback")).toHaveCount(0);
    await expect(
      page.getByText("At capacity. Stop a session or raise the limit in Settings."),
    ).toBeVisible();
  } finally {
    await page.unrouteAll({ behavior: "wait" });
    if (created) await command({ type: "session.stop", sessionId: created });
    if (original !== slots + 1)
      await command({ type: "settings.update", input: { maxSessions: original } });
  }
});

test("a new group receipt never switches to a different collection during state refresh", async ({
  page,
}) => {
  test.setTimeout(155000);
  const entry = await windows(page);
  const { ids, command, state, cleanup, numbers } = await launchPair(page);
  try {
    const prior = await command({
      type: "session.extract",
      sessionId: ids[0],
      input: { name: "Previous capture", selector: "article", limit: 5 },
    });
    const snapshot = await state();
    const replies: Promise<CommandResult>[] = [];
    let stale = true;
    await page.route("**/api/state", (route) =>
      stale ? route.fulfill({ json: snapshot }) : route.continue(),
    );
    const readIds: string[] = [];
    page.on("request", (req) => {
      if (req.url().endsWith("/api/command") && req.postDataJSON().type === "collection.records")
        readIds.push(req.postDataJSON().collectionId);
    });
    page.on("response", (resp) => {
      if (
        resp.url().endsWith("/api/command") &&
        resp.request().postDataJSON().type === "session.extract"
      )
        replies.push(resp.json());
    });
    await entry.fill("Windows " + numbers.join(" and ") + ", collect headings");
    await entry.press("Enter");
    await page.getByRole("button", { name: "Collect records", exact: true }).click();
    const receipts = page.locator(".window-captures button");
    await expect(receipts).toHaveCount(2, { timeout: 25000 });
    const first = (await replies[0]).data.collection!;
    expect(first.id).not.toBe(prior.collection!.id);
    await receipts.first().click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Collections");
    await expect(page.getByRole("button", { name: "Refresh collections" })).toBeVisible();
    expect(readIds).toEqual([]);
    stale = false;
    await page.getByRole("button", { name: "Refresh collections" }).click();
    await expect.poll(() => readIds.length).toBeGreaterThan(0);
    expect(new Set(readIds)).toEqual(new Set([first.id]));
  } finally {
    await cleanup();
  }
});

test("cancellation preserves a definite failure that arrives after dispatch", async ({ page }) => {
  const entry = await windows(page);
  const { command } = api(page.request);
  const name = "Saved " + Date.now();
  const p = (await command({ type: "profile.create", input: { name } })).profile!;
  try {
    await windows(page);
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route("**/api/command", async (route) => {
      if (route.request().postDataJSON().type !== "session.start") return route.continue();
      await gate;
      await route.fulfill({
        status: 409,
        json: {
          error: { code: "profile_changed", message: "That connection changed during review." },
        },
      });
    });
    await entry.fill("Start profile " + name);
    await entry.press("Enter");
    const request = page.waitForRequest(
      (r) => r.url().endsWith("/api/command") && r.postDataJSON().type === "session.start",
    );
    await page.getByRole("button", { name: "Start browser", exact: true }).click();
    await request;
    try {
      await page.getByRole("button", { name: "Cancel command" }).click();
    } finally {
      release();
    }
    await expect(page.locator(".window-feedback")).toContainText(
      "That connection changed during review.",
    );
    await expect(page.locator(".window-feedback")).not.toContainText("Check any action");
  } finally {
    await command({ type: "profile.delete", profileId: p.id });
  }
});

test("Assistant checks the original language model before opening a microphone", async ({
  page,
}) => {
  test.setTimeout(120000);
  await page.addInitScript(() => {
    const host = window as unknown as { microphoneRequests: number };
    host.microphoneRequests = 0;
    Object.defineProperty(navigator.mediaDevices, "getUserMedia", {
      value: async () => {
        host.microphoneRequests++;
        throw new Error("Unexpected microphone request");
      },
    });
  });
  await page.route("**/api/voice", (route) =>
    route.fulfill({
      json: {
        available: true,
        largeUnavailable: true,
        languages: ["en", "es"],
        planner: { available: true, model: "local-test" },
      },
    }),
  );
  await windows(page);
  const { cleanup } = await launchPair(page);
  try {
    await page.getByRole("button", { name: "Voice settings" }).click();
    await page.getByRole("combobox", { name: "Command language" }).selectOption("es");
    await page.getByRole("checkbox", { name: /Translate local speech/ }).check();
    await expect(page.locator(".voice-preferences")).not.toContainText(
      "additional language model is unavailable",
    );
    await page.getByRole("button", { name: "Done", exact: true }).click();
    await page.getByRole("button", { name: "Planning assistant" }).click();
    await page.getByRole("button", { name: "Start voice command" }).click();
    await expect(page.locator(".voice-preferences")).toContainText(
      "additional language model is unavailable",
    );
    await expect(page.locator(".voice-preferences")).not.toContainText(
      "Local speech is configured",
    );
    await expect(page.getByRole("checkbox", { name: /Translate local speech/ })).toBeDisabled();
    expect(
      await page.evaluate(
        () => (window as unknown as { microphoneRequests: number }).microphoneRequests,
      ),
    ).toBe(0);
  } finally {
    await cleanup();
  }
});
