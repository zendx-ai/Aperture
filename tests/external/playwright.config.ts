import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  testMatch: "qualification.spec.ts",
  workers: 1,
  forbidOnly: true,
  globalSetup: process.env.APERTURE_RELEASE_APP ? "./packaged.setup.ts" : undefined,
  globalTimeout: 8 * 60_000,
  timeout: 90_000,
  reporter: "line",
});
