import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: ".",
  testMatch: "qualification.spec.ts",
  workers: 1,
  timeout: 90_000,
  reporter: "line",
});
