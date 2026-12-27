import { createServer } from "node:http";
import { once } from "node:events";
import { expect, test } from "@playwright/test";
import { api } from "./api";

for (const outsideSummary of [false, true]) {
  test(`a name-only edit preserves a shared proxy${outsideSummary ? " outside the summary" : " without credentials"}`, async ({
    page,
  }) => {
    const service = api(page.request);
    const suffix = `${Date.now()}-${outsideSummary}`;
    const proxy = (
      await service.command({
        type: "proxy.create",
        requestId: crypto.randomUUID(),
        input: {
          name: `Shared ${suffix}`,
          line: outsideSummary ? "http://saved:secret@shared.test:8080" : "http://shared.test:8080",
        },
      })
    ).proxy!;
    const first = (
      await service.command({
        type: "profile.create",
        input: { name: `Original ${suffix}`, proxyId: proxy.id },
      })
    ).profile!;
    const second = (
      await service.command({
        type: "profile.create",
        input: { name: `Other ${suffix}`, proxyId: proxy.id },
      })
    ).profile!;
    if (outsideSummary) {
      const pasted = await service.command({
        type: "proxy.paste",
        requestId: crypto.randomUUID(),
        input: {
          lines: Array.from(
            { length: 500 },
            (_, index) => `http://extra-${suffix}-${index}.test:8080`,
          ),
        },
      });
      expect(pasted.pasteOutcomes?.filter((item) => item.status === "created")).toHaveLength(500);
      const summary = await service.state();
      expect(summary.proxies.some((item) => item.id === proxy.id)).toBe(false);
      expect(summary.proxiesTruncated).toBe(true);
    }
    const before = await service.state();
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
    await page.locator(".profile-select").filter({ hasText: first.name }).click();
    await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
    await page.getByLabel("Profile name", { exact: true }).fill(`Renamed ${suffix}`);
    await page.getByRole("button", { name: "Save profile", exact: true }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const after = await service.state();
    expect(after.profiles.find((item) => item.id === first.id)).toMatchObject({
      name: `Renamed ${suffix}`,
      proxyId: proxy.id,
    });
    expect(after.profiles.find((item) => item.id === second.id)?.proxyId).toBe(proxy.id);
    expect(after.proxyCount).toBe(before.proxyCount);
    const saved = (await service.command({ type: "proxy.list", limit: 500 })).proxies!;
    // Resolve through the same public paging contract when the proxy lies beyond the summary.
    let matching = saved.items.find((item) => item.id === proxy.id);
    let cursor = saved.nextCursor;
    while (!matching && cursor) {
      const next = (await service.command({ type: "proxy.list", limit: 500, cursor })).proxies!;
      matching = next.items.find((item) => item.id === proxy.id);
      cursor = next.nextCursor;
    }
    expect(matching).toEqual(proxy);
  });
}

test("a profile keeps its required exit IP until explicitly unpinned", async ({ page }) => {
  const service = api(page.request);
  const name = "Exit policy " + Date.now();
  const proxy = (
    await service.command({
      type: "proxy.create",
      requestId: crypto.randomUUID(),
      input: { name: "Assigned gateway", line: "http://assigned.test:8080" },
    })
  ).proxy!;
  const first = (
    await service.command({ type: "profile.create", input: { name, proxyId: proxy.id } })
  ).profile!;
  const other = (
    await service.command({
      type: "profile.create",
      input: { name: "Shared gateway " + Date.now(), proxyId: proxy.id },
    })
  ).profile!;
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  await page.locator(".profile-select").filter({ hasText: first.name }).click();
  const edit = page.getByRole("button", { name: "Edit selected profile", exact: true });
  const dialog = page.getByRole("dialog", { name: "Edit profile" });
  const pin = dialog.getByRole("checkbox", { name: "Require a fixed exit IP", exact: true });
  const ip = dialog.getByRole("textbox", { name: "Expected exit IP", exact: true });
  const save = dialog.getByRole("button", { name: "Save profile", exact: true });
  await edit.click();
  await expect(pin).not.toBeChecked();
  await pin.check();
  await page.setViewportSize({ width: 390, height: 844 });
  await ip.fill("203.0.113.0/24");
  await save.click();
  await expect(dialog.getByRole("alert")).toContainText(/IPv4 or IPv6/i);
  await expect(dialog.getByRole("alert")).not.toContainText("null");
  await expect(dialog.getByRole("alert")).toBeInViewport();
  await expect(ip).toHaveValue("203.0.113.0/24");
  await expect(ip).toHaveAttribute("aria-invalid", "true");
  expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  await ip.fill("2001:0DB8::41");
  await expect(ip).toHaveAttribute("aria-invalid", "false");
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  await save.click();
  await expect(dialog).toHaveCount(0);
  const saved = await service.state();
  expect(saved.profiles.find((p) => p.id === first.id)).toMatchObject({
    proxyId: proxy.id,
    expectedProxyIp: "2001:db8::41",
  });
  expect(saved.profiles.find((p) => p.id === other.id)).not.toHaveProperty("expectedProxyIp");
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.getByRole("button", { name: "Proxies", exact: true }).click();
  await expect(page.getByTestId(`proxy-card-${proxy.id}`)).toContainText("Expected 2001:db8::41");
  await page.setViewportSize({ width: 390, height: 844 });
  const list = page.getByTestId("proxy-list");
  await expect(list).toBeVisible();
  expect(await list.evaluate((el) => el.scrollHeight <= el.clientHeight + 1)).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.setViewportSize({ width: 1440, height: 960 });
  await page.getByRole("button", { name: "Browser", exact: true }).click();
  await page.locator(".profile-select").filter({ hasText: first.name }).click();
  await edit.click();
  await expect(ip).toHaveValue("2001:db8::41");
  const enabled = dialog.getByRole("checkbox", {
    name: "Use a proxy for this profile",
    exact: true,
  });
  await enabled.uncheck();
  await save.click();
  await expect(dialog.getByRole("alert")).toContainText(/fixed exit IP/i);
  await expect(pin).toBeChecked();
  await enabled.check();
  await pin.uncheck();
  await save.click();
  await expect(dialog).toHaveCount(0);
  const cleared = (await service.state()).profiles.find((p) => p.id === first.id);
  expect(cleared?.proxyId).toBe(proxy.id);
  expect(cleared).not.toHaveProperty("expectedProxyIp");
});

test("older saved connections show fresh exit checks and blocked launches", async ({ page }) => {
  const service = api(page.request);
  const settings = (await service.state()).settings;
  const suffix = Date.now();
  // This upstream handles the controller's tunnel itself. It never connects to the Internet.
  let observed = "";
  const upstream = createServer();
  upstream.on("connect", (req, socket) => {
    socket.on("error", () => socket.destroy());
    if (req.url !== "echo.invalid:80" || !observed) {
      socket.end("HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\n\r\n");
      return;
    }
    socket.write("HTTP/1.1 200 Connection Established\r\n\r\n");
    socket.once("data", () => {
      const body = `ip=${observed}\nloc=US\n`;
      socket.end(
        `HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n${body}`,
      );
    });
  });
  upstream.listen(0, "127.0.0.1");
  await once(upstream, "listening");
  try {
    const addr = upstream.address();
    if (!addr || typeof addr === "string") throw new Error("No local proxy port");
    await service.command({
      type: "settings.update",
      input: {
        echoUrl: "http://echo.invalid/exit",
        echoIpField: null,
        echoCountryField: null,
        echoTimezoneField: null,
      },
    });
    const proxy = (
      await service.command({
        type: "proxy.create",
        requestId: crypto.randomUUID(),
        input: { name: `Assigned ${suffix}`, line: `http://127.0.0.1:${addr.port}` },
      })
    ).proxy!;
    await service.command({
      type: "proxy.paste",
      requestId: crypto.randomUUID(),
      input: {
        lines: Array.from(
          { length: 500 },
          (_, i) => `http://inventory-${suffix}-${i}.invalid:8080`,
        ),
      },
    });
    const profile = (
      await service.command({
        type: "profile.create",
        input: { name: `Office ${suffix}`, engine: "chromium" },
      })
    ).profile!;
    expect((await service.state()).proxies.some((p) => p.id === proxy.id)).toBe(false);
    await page.goto("/");
    await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
    await page.locator(".profile-select").filter({ hasText: profile.name }).click();
    await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
    const form = page.getByRole("dialog", { name: "Edit profile" });
    await form.locator("summary").filter({ hasText: "Proxy connection" }).click();
    await form.getByRole("checkbox", { name: "Use a proxy for this profile", exact: true }).check();
    await form.getByRole("button", { name: "Load all saved proxies", exact: true }).click();
    const saved = form.getByRole("combobox", { name: "Saved proxy", exact: true });
    await expect(saved.getByRole("option", { name: new RegExp(proxy.name) })).toHaveCount(1);
    await saved.selectOption({ value: proxy.id });
    await expect(saved).toHaveValue(proxy.id);
    await form.getByRole("checkbox", { name: "Require a fixed exit IP", exact: true }).check();
    const required = form.getByLabel("Expected exit IP", { exact: true });
    const assigned = "203.0.113.74";
    await required.fill(assigned);
    const check = form.getByRole("button", { name: /Check proxy/ });
    await check.click();
    await expect(form.getByText(/Check failed/)).toBeVisible();
    observed = "203.0.113.75";
    await check.click();
    await expect(form.getByText(observed, { exact: true })).toBeVisible();
    await expect(form.getByText("Last check differed")).toBeVisible();
    await expect(required).toHaveValue(assigned);
    await expect(form.getByText("Suggested for US")).toBeVisible();
    observed = "203.0.113.78";
    await service.command({ type: "proxy.check", proxyId: proxy.id });
    await expect(form.getByText(observed, { exact: true })).toBeVisible();
    await expect(form.getByText("Suggested for US")).toHaveCount(0);
    let rejectCheck = true;
    await page.route("**/api/command", async (route) => {
      if (!rejectCheck || route.request().postDataJSON()?.type !== "proxy.check")
        return route.continue();
      rejectCheck = false;
      await route.fulfill({
        status: 409,
        json: { error: { code: "proxy_check_changed", message: "Review the connection again." } },
      });
    });
    await check.click();
    await expect(form.getByRole("alert")).toContainText("Review the connection again.");
    await service.command({
      type: "proxy.update",
      proxyId: proxy.id,
      input: { name: `Updated ${suffix}` },
    });
    await expect(saved).toContainText(`Updated ${suffix}`);
    await expect(form.getByRole("alert")).toContainText("Review the connection again.");
    observed = "203.0.113.80";
    await service.command({ type: "proxy.check", proxyId: proxy.id });
    await expect(form.getByText(observed, { exact: true })).toBeVisible();
    await expect(form.getByRole("alert")).toHaveCount(0);
    await check.click();
    await form.getByRole("button", { name: /Use locale/ }).click();
    observed = "203.0.113.79";
    await service.command({ type: "proxy.check", proxyId: proxy.id });
    const save = form.getByRole("button", { name: "Save profile", exact: true });
    await expect(save).toBeDisabled();
    await form
      .getByRole("combobox", { name: "Proxy credentials", exact: true })
      .selectOption("keep");
    await expect(save).toBeDisabled();
    await form.getByRole("button", { name: "Keep as manual settings", exact: true }).click();
    await save.click();
    await expect(form).toHaveCount(0);
    await page.getByRole("tab", { name: "Details", exact: true }).click();
    const details = page.getByRole("tabpanel", { name: "Details", exact: true });
    await expect(details).toContainText(assigned);
    await expect(details).toContainText(`Updated ${suffix}`);
    await expect(details).toContainText(observed);
    await expect(details).toContainText("Last check differed");
    await page.getByRole("button", { name: "Proxies", exact: true }).click();
    await page.getByRole("button", { name: "Load all proxies", exact: true }).click();
    const card = page.getByTestId(`proxy-card-${proxy.id}`);
    await expect(card).toContainText("Last check differed", { timeout: 15000 });
    await card.getByRole("button", { name: "Check proxy", exact: true }).click();
    await expect(card).toContainText("Suggested timezone");
    observed = assigned;
    await service.command({ type: "proxy.check", proxyId: proxy.id });
    await expect(card).toContainText("Last check matched", { timeout: 15000 });
    await expect(card).not.toContainText("Suggested timezone");
    observed = "203.0.113.76";
    const blocked = await service.commandResponse({
      type: "session.start",
      profileId: profile.id,
      display: "headless",
    });
    expect(blocked.status()).toBe(409);
    expect((await blocked.json()).error).toMatchObject({
      code: "proxy_ip_mismatch",
      details: { proxyIpMismatch: { expected: assigned, observed } },
    });
    await expect(card).toContainText(observed, { timeout: 15000 });
    await expect(card).toContainText("Last check differed");
    let failInventory = true;
    let resume!: () => void;
    const delayed = new Promise<void>((resolve) => {
      resume = resolve;
    });
    await page.route("**/api/command", async (route) => {
      if (route.request().postDataJSON()?.type !== "proxy.list") return route.fallback();
      if (failInventory) {
        await route.fulfill({
          status: 503,
          json: { error: { message: "Inventory interrupted." } },
        });
        return;
      }
      await delayed;
      await route.fallback();
    });
    observed = assigned;
    await service.command({ type: "proxy.check", proxyId: proxy.id });
    const retry = page.getByRole("button", { name: "Retry loading", exact: true });
    await expect(retry).toBeVisible({ timeout: 15000 });
    try {
      failInventory = false;
      await retry.click();
      await expect(page.getByText("Refreshing saved connections…")).toBeVisible();
      await expect(card).toHaveCount(0);
    } finally {
      resume();
    }
    await expect(card).toContainText("Last check matched", { timeout: 15000 });
  } finally {
    upstream.close();
    await service.command({
      type: "settings.update",
      input: {
        echoUrl: settings.echoUrl ?? null,
        echoIpField: settings.echoIpField ?? null,
        echoCountryField: settings.echoCountryField ?? null,
        echoTimezoneField: settings.echoTimezoneField ?? null,
      },
    });
  }
});

test("a replacement credential draft stays with the reviewed gateway", async ({ page }) => {
  const service = api(page.request);
  const suffix = Date.now();
  const create = async (label: string) =>
    (
      await service.command({
        type: "proxy.create",
        requestId: crypto.randomUUID(),
        input: { name: `${label} ${suffix}`, line: `http://${label}.invalid:8080` },
      })
    ).proxy!;
  const a = await create("initial");
  const b = await create("second");
  const profile = (
    await service.command({
      type: "profile.create",
      input: { name: `Gateway edit ${suffix}`, proxyId: a.id },
    })
  ).profile!;
  const original = await service.state();
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.locator(".profile-select").filter({ hasText: profile.name }).click();
  await page.getByRole("button", { name: "Edit selected profile", exact: true }).click();
  const form = page.getByRole("dialog", { name: "Edit profile" });
  const credentials = form.getByRole("combobox", { name: "Proxy credentials", exact: true });
  const save = form.getByRole("button", { name: "Save profile", exact: true });
  await credentials.selectOption("replace");
  await form.getByLabel("Username", { exact: true }).fill("fixture");
  await form.getByLabel("Password", { exact: true }).fill("synthetic");
  await service.command({
    type: "proxy.update",
    proxyId: a.id,
    input: { host: "changed.invalid" },
  });
  await expect(form.getByRole("alert")).toContainText(/connection changed/i);
  await expect(form.getByRole("textbox", { name: "Proxy server", exact: true })).toHaveValue(
    "http://initial.invalid:8080",
  );
  await expect(save).toBeDisabled();
  await form.getByRole("button", { name: "Review updated connection", exact: true }).click();
  await expect(form.getByRole("textbox", { name: "Proxy server", exact: true })).toHaveValue(
    "http://changed.invalid:8080",
  );
  await credentials.selectOption("replace");
  await expect(form.getByLabel("Username", { exact: true })).toHaveValue("");
  await expect(form.getByLabel("Password", { exact: true })).toHaveValue("");
  await credentials.selectOption("clear");
  await form.getByRole("checkbox", { name: "Require a fixed exit IP", exact: true }).check();
  await form.getByLabel("Expected exit IP", { exact: true }).fill("203.0.113.2");
  await service.command({
    type: "profile.update",
    profileId: profile.id,
    input: { proxyId: b.id },
  });
  await save.click();
  await expect(form.getByRole("alert")).toContainText(/changed/i);
  const state = await service.state();
  expect(state.proxyCount).toBe(original.proxyCount);
  expect(state.profiles.find((p) => p.id === profile.id)).toMatchObject({ proxyId: b.id });
  expect(state.profiles.find((p) => p.id === profile.id)).not.toHaveProperty("expectedProxyIp");
});

test("the proxy editor rejects credential replacement on a changed endpoint", async ({ page }) => {
  const service = api(page.request);
  const proxy = (
    await service.command({
      type: "proxy.create",
      requestId: crypto.randomUUID(),
      input: { name: `Reviewed ${Date.now()}`, line: "http://reviewed.invalid:8080" },
    })
  ).proxy!;
  await page.goto("/");
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30000 });
  await page.getByRole("button", { name: "Proxies", exact: true }).click();
  await page
    .getByTestId(`proxy-card-${proxy.id}`)
    .getByRole("button", { name: "Edit", exact: true })
    .click();
  const editor = page.getByRole("dialog");
  await editor.getByRole("combobox", { name: "Credentials", exact: true }).selectOption("replace");
  await editor.getByLabel("Username", { exact: true }).fill("local-fixture");
  await editor.getByLabel("Password", { exact: true }).fill("synthetic");
  await service.command({
    type: "proxy.update",
    proxyId: proxy.id,
    input: { host: "different.invalid" },
  });
  await editor.getByRole("button", { name: "Save proxy", exact: true }).click();
  await expect(editor.getByRole("alert")).toContainText(/changed/i);
  expect(await editor.evaluate((el) => el.matches(":modal"))).toBe(true);
  await editor.getByRole("button", { name: "Cancel", exact: true }).click();
  await page
    .getByTestId(`proxy-card-${proxy.id}`)
    .getByRole("button", { name: "Edit", exact: true })
    .click();
  await expect(editor.getByPlaceholder("proxy.example.com", { exact: true })).toHaveValue(
    "different.invalid",
  );
  await editor.getByRole("combobox", { name: "Credentials", exact: true }).selectOption("replace");
  await expect(editor.getByLabel("Username", { exact: true })).toHaveValue("");
  await expect(editor.getByLabel("Password", { exact: true })).toHaveValue("");
  const after = (await service.state()).proxies.find((p) => p.id === proxy.id);
  expect(after).toMatchObject({
    host: "different.invalid",
    hasUsername: false,
    hasPassword: false,
    revision: proxy.revision + 1,
  });
});
