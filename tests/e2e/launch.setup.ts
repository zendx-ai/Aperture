import { expect, test as setup } from "@playwright/test";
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
  await page.context().storageState({ path: launchState });
});
