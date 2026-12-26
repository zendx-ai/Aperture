import { test, expect, chromium } from "@playwright/test";
import puppeteer from "puppeteer-core";
import { readFile } from "node:fs/promises";
import { createServer, request } from "node:http";
import type {
  Command,
  CommandResult,
  ExternalAttachment,
  Session,
  WorkspaceState,
} from "../../src/shared/types";

// Parent-only qualification against an isolated running service. This suite
// starts explicit headless Sessions through the API, never a client-owned browser.
function endpoint() {
  const url = process.env.APERTURE_EXTERNAL_TEST_URL;
  if (!url) throw new Error("Set APERTURE_EXTERNAL_TEST_URL to an isolated Aperture service.");
  return url;
}
async function headers(secret?: string) {
  if (secret)
    return {
      Authorization: `Bearer ${secret}`,
      "X-Aperture-Client": "external-qualification",
      "Content-Type": "application/json",
    };
  const path = process.env.APERTURE_TOKEN_FILE;
  if (!path) throw new Error("Set APERTURE_TOKEN_FILE to the isolated service's admin credential.");
  return {
    Authorization: `Bearer ${(await readFile(path, "utf8")).trim()}`,
    "X-Aperture-Client": "external-qualification",
    "Content-Type": "application/json",
  };
}
async function command(input: Command, secret?: string): Promise<CommandResult> {
  const response = await fetch(`${endpoint()}/api/command`, {
    method: "POST",
    headers: await headers(secret),
    body: JSON.stringify(input),
  });
  if (!response.ok)
    throw new Error(
      `Aperture ${input.type} failed with HTTP ${response.status}: ${await response.text()}`,
    );
  return response.json();
}
async function attach(id: string, secret?: string): Promise<ExternalAttachment> {
  const result = await command(
    { type: "session.attach", sessionId: id, requestId: crypto.randomUUID() },
    secret,
  );
  if (!result.data.attachment) throw new Error("Attachment reply missing");
  return result.data.attachment;
}
async function humanRequest(path: string, body: unknown) {
  const secret = process.env.APERTURE_EXTERNAL_UI_SECRET;
  if (!secret)
    throw new Error(
      "Set APERTURE_EXTERNAL_UI_SECRET to the isolated service's UI bootstrap secret.",
    );
  const response = await fetch(`${endpoint()}/api/bootstrap`, {
    headers: { "X-Aperture-Bootstrap": secret },
  });
  const cookie = response.headers.get("set-cookie")?.split(";")[0];
  if (!response.ok || !cookie) throw new Error("Human bootstrap failed");
  const result = await fetch(`${endpoint()}${path}`, {
    method: "POST",
    headers: { Cookie: cookie, "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  expect(result.ok).toBeTruthy();
  return result;
}
async function humanCommand(input: Command) {
  return humanRequest("/api/command", input);
}
async function externalCredential() {
  const response = await humanRequest("/api/connection/tokens", {
    name: "External qualification",
    scope: "admin",
  });
  const result: { token: string; metadata: { id: string } } = await response.json();
  return result;
}
async function session(proxy: string, rememberProfile: (id: string) => void): Promise<Session> {
  const created = await command({
    type: "profile.create",
    input: {
      name: `External ${crypto.randomUUID()}`,
      timezone: "Asia/Shanghai",
      locale: "zh-CN",
      viewport: { width: 1000, height: 700 },
      ...(proxy
        ? { proxyLine: `http://lab-user:lab-password@${proxy.replace(/^https?:\/\//, "")}` }
        : {}),
    },
  });
  if (!created.data.profile) throw new Error("Profile missing");
  rememberProfile(created.data.profile.id);
  const started = await command({
    type: "session.start",
    profileId: created.data.profile.id,
    display: "headless",
  });
  if (!started.data.session) throw new Error("Session missing");
  return started.data.session;
}
async function waitingForInspection(id: string) {
  await expect
    .poll(async () => {
      const response = await fetch(`${endpoint()}/api/state`, { headers: await headers() });
      const result: WorkspaceState = await response.json();
      return result.sessions.find((item) => item.id === id)?.control;
    })
    .toBe("attention");
}
async function completedDownload(sessionId: string) {
  let artifactId: string | undefined;
  await expect
    .poll(async () => {
      const result = await command({ type: "session.downloads", sessionId });
      const download = result.data.downloads?.find(
        (item) =>
          item.suggestedName === "external-qualification.txt" && item.status === "completed",
      );
      artifactId = download?.artifactId;
      return artifactId ?? "";
    })
    .not.toBe("");
  if (!artifactId) throw new Error("Aperture download artifact missing");
  const file = await fetch(`${endpoint()}/api/artifacts/${artifactId}/file`, {
    headers: await headers(),
  });
  expect(file.ok).toBeTruthy();
  expect(await file.text()).toBe("Synthetic external download\n");
}
function addDownloadLink() {
  const link = document.createElement("a");
  link.id = "external-download";
  link.href = URL.createObjectURL(
    new Blob(["Synthetic external download\n"], { type: "text/plain" }),
  );
  link.download = "external-qualification.txt";
  link.textContent = "Download synthetic external fixture";
  document.body.append(link);
}
async function authenticatedProxy() {
  let accepted = 0;
  const server = createServer((incoming, outgoing) => {
    if (
      incoming.headers["proxy-authorization"] !==
      `Basic ${Buffer.from("lab-user:lab-password").toString("base64")}`
    ) {
      outgoing.writeHead(407, { "Proxy-Authenticate": 'Basic realm="external-lab"' });
      outgoing.end();
      return;
    }
    const destination = new URL(incoming.url || "/", endpoint());
    if (
      destination.port !== new URL(endpoint()).port ||
      !["localhost", "127.0.0.1"].includes(destination.hostname)
    ) {
      outgoing.writeHead(403);
      outgoing.end();
      return;
    }
    accepted++;
    const forwarded = { ...incoming.headers };
    delete forwarded["proxy-authorization"];
    const upstream = request(
      destination,
      { method: incoming.method, headers: forwarded },
      (response) => {
        outgoing.writeHead(response.statusCode || 502, response.headers);
        response.pipe(outgoing);
      },
    );
    upstream.on("error", () => {
      outgoing.writeHead(502);
      outgoing.end();
    });
    incoming.pipe(upstream);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Proxy address missing");
  return {
    url: `http://127.0.0.1:${address.port}`,
    count: () => accepted,
    close: () =>
      new Promise<void>((resolve, reject) => {
        server.close((error) => (error ? reject(error) : resolve()));
        server.closeAllConnections();
      }),
  };
}

for (const client of ["Playwright", "Puppeteer"]) {
  test(`${client}: identity, popup, OOPIF, dialog, download policy, disconnect, revoke and takeover`, async () => {
    const proxy = await authenticatedProxy();
    let profileId = "";
    let started: Session | undefined;
    let issued: { token: string; metadata: { id: string } } | undefined;
    const failures: unknown[] = [];
    try {
      const s = (started = await session(proxy.url, (id) => {
        profileId = id;
      }));
      let credential = (issued = await externalCredential());
      const a = await attach(s.id, credential.token);
      if (client === "Playwright") {
        const browser = await chromium.connectOverCDP(a.httpUrl, {
          noDefaults: true,
          timeout: 15_000,
        });
        try {
          const context = browser.contexts()[0];
          if (!context) throw new Error("Default context missing");
          const page = await context.newPage();
          await page.goto(`${endpoint()}/lab`);
          await expect(page.locator("#search")).toBeVisible();
          expect(
            await page.evaluate(() => ({
              locale: navigator.language,
              timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
            })),
          ).toEqual({ locale: "zh-CN", timezone: "Asia/Shanghai" });
          await page.evaluate(() => {
            window.open(`${location.origin}/lab/article/1`);
          });
          await expect.poll(() => context.pages().length).toBeGreaterThan(1);
          const alternate = new URL("/lab", endpoint());
          alternate.hostname = "localhost";
          await page.evaluate((url) => {
            const frame = document.createElement("iframe");
            frame.src = url;
            document.body.append(frame);
          }, alternate.toString());
          await expect.poll(() => page.frames().length).toBeGreaterThan(1);
          await expect
            .poll(async () =>
              page.frames()[1]?.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone),
            )
            .toBe("Asia/Shanghai");
          const answered = new Promise<void>((resolve, reject) => {
            page.once("dialog", (dialog) => {
              void dialog.accept("external answer").then(resolve, reject);
            });
          });
          expect(await page.evaluate(() => prompt("Synthetic external dialog"))).toBe(
            "external answer",
          );
          await answered;
          const cdp = await context.newCDPSession(page);
          let clientDownloads = 0;
          page.on("download", () => {
            clientDownloads++;
          });
          const browserCDP = await browser.newBrowserCDPSession();
          browserCDP.on("Browser.downloadWillBegin", () => {
            clientDownloads++;
          });
          browserCDP.on("Browser.downloadProgress", () => {
            clientDownloads++;
          });
          await page.evaluate(addDownloadLink);
          // The popup opened as the foreground tab, and Chrome pauses animation
          // frames in the background opener that Playwright's click waits for.
          await page.bringToFront();
          await page.locator("#external-download").click();
          await completedDownload(s.id);
          expect(clientDownloads).toBe(0);
          await expect(
            cdp.send("Emulation.setTimezoneOverride", { timezoneId: "UTC" }),
          ).rejects.toThrow("Aperture policy");
          await expect(
            cdp.send("Browser.setDownloadBehavior", { behavior: "allow" }),
          ).rejects.toThrow("Aperture policy");
          await expect(cdp.send("Fetch.enable")).rejects.toThrow("unsupported");
          expect(proxy.count()).toBeGreaterThan(0);
        } finally {
          await browser.close();
        }
      } else {
        const browser = await puppeteer.connect({
          browserURL: a.httpUrl,
          defaultViewport: null,
          protocolTimeout: 15_000,
        });
        try {
          const page = await browser.newPage();
          await page.goto(`${endpoint()}/lab`);
          await page.waitForSelector("#search");
          expect(
            await page.evaluate(() => ({
              locale: navigator.language,
              timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
            })),
          ).toEqual({ locale: "zh-CN", timezone: "Asia/Shanghai" });
          await page.evaluate(() => {
            window.open(`${location.origin}/lab/article/1`);
          });
          await expect.poll(async () => (await browser.pages()).length).toBeGreaterThan(1);
          const alternate = new URL("/lab", endpoint());
          alternate.hostname = "localhost";
          await page.evaluate((url) => {
            const frame = document.createElement("iframe");
            frame.src = url;
            document.body.append(frame);
          }, alternate.toString());
          await expect.poll(() => page.frames().length).toBeGreaterThan(1);
          await expect
            .poll(async () =>
              page.frames()[1]?.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone),
            )
            .toBe("Asia/Shanghai");
          const answered = new Promise<void>((resolve, reject) => {
            page.once("dialog", (dialog) => {
              void dialog.accept("external answer").then(resolve, reject);
            });
          });
          expect(await page.evaluate(() => prompt("Synthetic external dialog"))).toBe(
            "external answer",
          );
          await answered;
          const cdp = await page.createCDPSession();
          let clientDownloads = 0;
          const browserCDP = await browser.target().createCDPSession();
          browserCDP.on("Browser.downloadWillBegin", () => {
            clientDownloads++;
          });
          browserCDP.on("Browser.downloadProgress", () => {
            clientDownloads++;
          });
          await page.evaluate(addDownloadLink);
          // As for Playwright: the popup took the foreground, so bring the opener back.
          await page.bringToFront();
          await page.click("#external-download");
          await completedDownload(s.id);
          expect(clientDownloads).toBe(0);
          await expect(
            cdp.send("Emulation.setTimezoneOverride", { timezoneId: "UTC" }),
          ).rejects.toThrow("Aperture policy");
          await expect(
            cdp.send("Browser.setDownloadBehavior", { behavior: "allow" }),
          ).rejects.toThrow("Aperture policy");
          await expect(cdp.send("Fetch.enable")).rejects.toThrow("unsupported");
          expect(proxy.count()).toBeGreaterThan(0);
        } finally {
          await browser.disconnect();
        }
      }
      await waitingForInspection(s.id);
      for (const end of ["takeover", "rotate", "revoke"]) {
        const a = await attach(s.id, credential.token);
        let connected: () => boolean;
        if (client === "Playwright") {
          const browser = await chromium.connectOverCDP(a.httpUrl, {
            noDefaults: true,
            timeout: 15_000,
          });
          connected = () => browser.isConnected();
        } else {
          const browser = await puppeteer.connect({
            browserURL: a.httpUrl,
            defaultViewport: null,
            protocolTimeout: 15_000,
          });
          connected = () => browser.connected;
        }
        if (end === "takeover") await humanCommand({ type: "session.takeover", sessionId: s.id });
        else {
          const response = await humanRequest(
            `/api/connection/tokens/${credential.metadata.id}/${end}`,
            {},
          );
          if (end === "rotate") credential = await response.json();
        }
        await expect.poll(connected).toBe(false);
        await waitingForInspection(s.id);
      }
    } catch (error) {
      failures.push(error);
    } finally {
      const cleanup: Array<() => Promise<unknown>> = [];
      const sessionId = started?.id;
      const credentialId = issued?.metadata.id;
      if (sessionId) cleanup.push(() => humanCommand({ type: "session.stop", sessionId }));
      if (credentialId)
        cleanup.push(() => humanRequest(`/api/connection/tokens/${credentialId}/revoke`, {}));
      if (profileId) cleanup.push(() => humanCommand({ type: "profile.delete", profileId }));
      cleanup.push(() => proxy.close());
      for (const release of cleanup) {
        try {
          await release();
        } catch (error) {
          failures.push(error);
        }
      }
    }
    if (failures.length) throw new AggregateError(failures, "External qualification failed");
  });
}

test("Browser desk external takeover reports inspection and preserves attention", async ({
  page,
}) => {
  let profileId = "";
  let started: Session | undefined;
  let external: Awaited<ReturnType<typeof puppeteer.connect>> | undefined;
  try {
    started = await session("", (id) => {
      profileId = id;
    });
    await humanCommand({
      type: "session.attention",
      sessionId: started.id,
      reason: "Inspect the original obstacle.",
    });
    const attachment = await attach(started.id);
    external = await puppeteer.connect({
      browserURL: attachment.httpUrl,
      defaultViewport: null,
      protocolTimeout: 15000,
    });
    const stateResponse = await fetch(`${endpoint()}/api/state`, { headers: await headers() });
    const state: WorkspaceState = await stateResponse.json();
    const profile = state.profiles.find((item) => item.id === profileId);
    if (!profile) throw new Error("External profile missing");
    const secret = process.env.APERTURE_EXTERNAL_UI_SECRET;
    if (!secret) throw new Error("Set APERTURE_EXTERNAL_UI_SECRET for the isolated UI.");
    await page.goto(`${endpoint()}/#bootstrap=${encodeURIComponent(secret)}`);
    await page.getByRole("button", { name: "Windows", exact: true }).click();
    const tile = page.locator('[data-session="' + started.id + '"]');
    await expect(tile).toContainText("External control");
    await expect(tile.locator("img")).toHaveCount(0);
    await tile.locator(".window-identity").click();
    const entry = page.getByRole("textbox", { name: "Window command" });
    await entry.fill("scroll down");
    await entry.press("Enter");
    await expect(page.locator(".window-feedback")).toContainText("isn’t ready for input");
    expect(external.connected).toBe(true);
    await page.getByRole("button", { name: "Browser", exact: true }).click();
    await page
      .locator(".profile-row")
      .filter({ hasText: profile.name })
      .locator(".profile-select")
      .click();
    const panel = page.getByRole("group", { name: "External control", exact: true });
    await expect(panel).toBeVisible();
    await expect(panel).toContainText("Previous attention: Inspect the original obstacle.");
    await page.getByRole("button", { name: "Take control", exact: true }).click();
    await expect(
      page.getByText("External control ended. Inspect the session before resuming.", {
        exact: true,
      }),
    ).toBeVisible();
    await expect(page.getByText("You now control this session.", { exact: true })).toHaveCount(0);
    await expect(panel).toBeHidden();
    await expect.poll(() => external?.connected ?? false).toBe(false);
    await waitingForInspection(started.id);
  } finally {
    await external?.disconnect();
    if (started) await humanCommand({ type: "session.stop", sessionId: started.id });
    if (profileId) await humanCommand({ type: "profile.delete", profileId });
  }
});
