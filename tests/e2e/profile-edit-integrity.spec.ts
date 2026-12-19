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
