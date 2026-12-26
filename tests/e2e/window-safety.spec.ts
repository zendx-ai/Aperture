import { test, expect, type Page } from "@playwright/test";
import { createServer, type RequestListener } from "node:http";
import { once } from "node:events";
import { api } from "./api";

async function fixture(handler: RequestListener) {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw Error("Missing local address");
  return {
    url: "http://127.0.0.1:" + address.port,
    close: () => {
      server.closeAllConnections();
      server.close();
    },
  };
}
async function open(page: Page, url: string, check: (sessionId: string) => Promise<void>) {
  page.setDefaultTimeout(15_000);
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "Windows", exact: true }).click();
  const { command } = api(page.request);
  const session = (
    await command({
      type: "session.quick",
      engine: "chromium",
      display: "headless",
      url: new URL(url, page.url()).href,
    })
  ).session!;
  try {
    const tile = page.locator('[data-session="' + session.id + '"]');
    await expect(tile.locator("img")).toBeVisible({ timeout: 25_000 });
    await tile.locator(".window-identity").click();
    await check(session.id);
  } finally {
    await command({ type: "session.stop", sessionId: session.id });
  }
}
async function submit(page: Page, line: string) {
  const input = page.getByRole("textbox", { name: "Window command" });
  await input.fill(line);
  await input.press("Enter");
}

test("window review refuses foreign frame input and changed controls on the same page", async ({
  page,
}) => {
  const embedded = await fixture((_, res) => {
    res.setHeader("Content-Type", "text/html");
    res.end('<input aria-label="Foreign field">');
  });
  const top = await fixture((_, res) => {
    res.setHeader("Content-Type", "text/html");
    res.end(`<button id="preview" onclick="document.title='acted'">Preview</button>
     <input aria-label="Search" id="search" type="text"><iframe src="${embedded.url}"></iframe>`);
  });
  try {
    await open(page, top.url, async (sessionId) => {
      const initial = (
        await api(page.request).command({
          type: "session.observe",
          sessionId,
          interactiveOnly: true,
        })
      ).observation!;
      const other = initial.elements.find((el) => el.name === "Foreign field");
      expect(other?.frame.origin).toBe(embedded.url);
      const sent: string[] = [];
      page.on("request", (request) => {
        if (
          request.url().endsWith("/api/command") &&
          request.postDataJSON()?.type === "session.act"
        )
          sent.push(request.postDataJSON().action.type);
      });
      const error = page.locator(".window-feedback.error");
      const review = page.getByRole("group", { name: "Review command" });
      await submit(page, "Type redwood into Foreign field");
      await expect(error).toContainText(/embedded|another site|different site/i);
      await expect(review).toHaveCount(0);
      await submit(page, "Type evergreen into Search");
      await expect(review).toContainText(top.url);
      await review.locator(".primary").click();
      await expect(page.locator(".window-feedback")).toContainText(/Typed into/);
      expect(sent).toEqual(["fill"]);
      const filled = (
        await api(page.request).command({
          type: "session.observe",
          sessionId,
          interactiveOnly: true,
        })
      ).observation!;
      expect(filled.elements.find((item) => item.name === "Search")?.value).toBe("evergreen");
      sent.length = 0;
      for (const [line, mutation] of [
        ["click Preview", "document.querySelector('#preview').textContent='Publish'"],
        [
          "Type redwood into Search",
          "document.querySelector('#search').autocomplete='one-time-code'",
        ],
      ]) {
        await submit(page, line);
        await expect(review).toBeVisible();
        await api(page.request).command({
          type: "session.evaluate",
          sessionId,
          requestId: crypto.randomUUID(),
          expression: mutation,
        });
        await review.locator(".primary").click();
        await expect(error).toContainText(/review again|changed|ordinary text|unique control/i);
        await expect(review).toHaveCount(0);
      }
      expect(sent).toHaveLength(0);
      const after = (await api(page.request).command({ type: "session.observe", sessionId }))
        .observation!;
      expect(after.revision).toBe(initial.revision);
      expect(after.title).not.toBe("acted");
    });
  } finally {
    top.close();
    embedded.close();
  }
});

test("window input rechecks the reviewed control after focus and pointer entry", async ({
  page,
}) => {
  const top = await fixture((_, res) => {
    res.setHeader("Content-Type", "text/html");
    res.end(`<title>Ready</title>
      <input aria-label="Search" onfocus="this.autocomplete='one-time-code'" oninput="document.title='typed'">
      <button style="margin:60px" onpointerenter="this.textContent='Publish'" onclick="document.title='clicked'">Preview</button>`);
  });
  try {
    await open(page, top.url, async (sessionId) => {
      for (const command of ["Type evergreen into Search", "Click Preview"]) {
        await submit(page, command);
        const review = page.getByRole("group", { name: "Review command" });
        await expect(review).toBeVisible();
        await review.locator(".primary").click();
        await expect.soft(page.locator(".window-feedback")).toContainText(/changed|review again/i);
        const result = (await api(page.request).command({ type: "session.observe", sessionId }))
          .observation!;
        expect.soft(result.title).toBe("Ready");
        if (command.startsWith("Type"))
          expect(result.elements.find((e) => e.name === "Search")?.sensitive).toBe(true);
        else expect(result.elements.some((e) => e.name === "Publish")).toBe(true);
      }
    });
  } finally {
    top.close();
  }
});

test("collection reports a node limit before the first readable text", async ({ page }) => {
  const top = await fixture((_, res) => {
    res.setHeader("Content-Type", "text/html");
    res.end(
      `<article id="deep">${"<span></span>".repeat(5100)}Last text</article>
       <article id="short">Second match</article>`,
    );
  });
  try {
    await open(page, top.url, async (sessionId) => {
      for (const [selector, expected] of [
        ["#deep", 0],
        ["article", 1],
      ] as const) {
        const result = await api(page.request).command({
          type: "session.extract",
          sessionId,
          input: { selector, limit: 1 },
        });
        expect(result.added).toBe(expected);
        expect(result.collection?.omittedByReadLimit).toBe(true);
        expect(result.collection?.terminationReason).toMatch(/omitted.*node limit/i);
        if (expected === 0) {
          const append = await api(page.request).command({
            type: "session.extract",
            sessionId,
            input: { selector: "#short", collectionId: result.collection!.id },
          });
          expect(append.added).toBe(1);
          expect(append.collection?.omittedByReadLimit).toBe(true);
        }
      }
    });
  } finally {
    top.close();
  }
});

test("live preview refreshes a changed document even without a workspace command", async ({
  page,
}) => {
  let move = "wait";
  const top = await fixture((req, res) => {
    res.setHeader("Cache-Control", "no-store");
    if (req.url === "/signal") {
      res.end(move);
      return;
    }
    res.setHeader("Content-Type", "text/html");
    res.end(
      req.url === "/next"
        ? `<title>After</title><button>New control</button>
          <script>const timer=setInterval(async()=>{if(await (await fetch("/signal")).text()==="route"){
          clearInterval(timer);history.pushState({},"","/route");document.querySelector("button").textContent="Route control";
          }},200)</script>`
        : '<title>Before</title><p>Waiting</p><script>setInterval(async()=>{if(await (await fetch("/signal")).text()==="go")location.replace("/next")},200)</script>',
    );
  });
  try {
    await open(page, top.url, async (sessionId) => {
      const tile = page.locator('[data-session="' + sessionId + '"]');
      await expect(tile.locator(".window-location input")).toHaveValue(new URL(top.url).host);
      move = "go";
      await expect(tile.locator(".window-location input")).toHaveValue(
        new URL(top.url).host + "/next",
        { timeout: 12_000 },
      );
      await expect(tile.locator("img")).toBeVisible({ timeout: 15_000 });
      await submit(page, "Show controls");
      await expect(page.locator(".window-labels")).toContainText("New control");
      move = "route";
      await expect(tile.locator(".window-location input")).toHaveValue(
        new URL(top.url).host + "/route",
        { timeout: 12_000 },
      );
      await submit(page, "Show controls");
      await expect(page.locator(".window-labels")).toContainText("Route control");
    });
  } finally {
    top.close();
  }
});

for (const provider of ["local", "browser"]) {
  test(
    "a delayed " + provider + " microphone never starts after losing focus",
    async ({ page }) => {
      await page.route("**/api/voice", (route) => route.fulfill({ json: { available: true } }));
      await page.addInitScript(() => {
        const host = window as unknown as {
          SpeechRecognition: unknown;
          lateStart?: () => void;
          wasStopped: boolean;
        };
        host.wasStopped = false;
        host.SpeechRecognition = class {
          onstart?: () => void;
          start() {
            const start = this.onstart;
            host.lateStart = () => start?.();
          }
          abort() {
            host.wasStopped = true;
          }
          stop() {
            host.wasStopped = true;
          }
        };
        Object.defineProperty(navigator.mediaDevices, "getUserMedia", {
          value: () =>
            new Promise((resolve) => {
              host.lateStart = () =>
                resolve({
                  getTracks: () => [
                    {
                      stop: () => {
                        host.wasStopped = true;
                      },
                    },
                  ],
                });
            }),
        });
      });
      await open(page, "/lab", async () => {
        const mic = page.getByRole("button", { name: "Start voice command" });
        await page.getByRole("button", { name: "Voice settings" }).click();
        await page.getByRole("combobox", { name: "Speech recognition" }).selectOption(provider);
        await page.getByRole("button", { name: "Done", exact: true }).click();
        await mic.click();
        if (provider === "browser")
          await page.getByRole("button", { name: "Use browser speech" }).click();
        await expect(page.locator(".window-caption")).toContainText("Connecting");
        await page.evaluate(() => {
          Object.defineProperty(document, "hasFocus", { configurable: true, value: () => false });
          window.dispatchEvent(new Event("blur"));
          (window as unknown as { lateStart: () => void }).lateStart();
        });
        await expect(page.locator(".window-feedback")).toContainText(
          /cancelled|focus|return to Aperture/i,
        );
        await expect
          .poll(() =>
            page.evaluate(() => (window as unknown as { wasStopped: boolean }).wasStopped),
          )
          .toBe(true);
        await expect(mic).toBeEnabled();
        await page.evaluate(() => {
          Reflect.deleteProperty(document, "hasFocus");
          window.dispatchEvent(new Event("focus"));
        });
        await expect(page.locator(".window-caption")).not.toContainText("Listening");
        await submit(page, "Scroll down");
        await expect(page.locator(".window-feedback")).toContainText("Scrolled down");
      });
    },
  );
}
