import { test, expect, type Page } from "@playwright/test";
import { api } from "./api";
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
    await entry.clear();
    await page.getByRole("heading", { level: 1 }).click();
    await page.keyboard.down("Space");
    await expect(page.locator(".window-caption")).toContainText("Listening");
    await sendSpeech(page, "scroll down", false);
    await expect(entry).toHaveValue("scroll down");
    await page.keyboard.up("Space");
    await expect(page.locator(".window-feedback")).toContainText("No speech recognized");
    await sendSpeech(page, "scroll down");
    await mic.click();
    await page.evaluate(() => (window as unknown as { partial: () => void }).partial());
    await expect(page.locator(".window-feedback")).toContainText("No speech recognized");
    await mic.click();
    await page.getByRole("button", { name: "New profile", exact: true }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await expect(page.locator(".window-feedback")).toContainText("cancelled");
    await sendSpeech(page, "scroll down");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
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
      for (const [i, label] of ["Agent ready", "Needs attention", "Your control"].entries()) {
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
