import { expect, test as setup } from "@playwright/test";
import { stat, writeFile } from "node:fs/promises";
import { dirname } from "node:path";
import { launchState } from "../../playwright.config";

setup("only the launch URL grants the trusted interface", async ({ browser, page, baseURL }) => {
  // A managed browser can load this origin, but without the secret it must
  // not receive human authority.
  const outsider = await browser.newContext({ baseURL });
  const stranger = await outsider.newPage();
  await stranger.goto("/");
  await expect(stranger.getByText(/Open Aperture from the desktop app/)).toBeVisible({
    timeout: 30_000,
  });
  expect((await stranger.request.get("/api/state")).status()).toBe(401);
  await outsider.close();

  await page.goto(`/#bootstrap=${process.env.APERTURE_UI_SECRET}`);
  await expect(page.getByText("Local service connected")).toBeVisible({ timeout: 30_000 });
  expect(new URL(page.url()).hash).toBe("");
  expect((await stat(dirname(launchState))).mode & 0o777).toBe(0o700);
  await writeFile(launchState, JSON.stringify(await page.context().storageState()), {
    mode: 0o600,
    flag: "wx",
  });
  expect((await stat(launchState)).mode & 0o777).toBe(0o600);
});
