import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "tests/e2e",
  workers: 1,
  fullyParallel: false,
  timeout: 90_000,
  use: {
    baseURL: "http://127.0.0.1:4320",
    viewport: { width: 1440, height: 960 },
    headless: true,
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
  webServer: {
    command: "bash scripts/e2e-server.sh",
    url: "http://127.0.0.1:4320/api/health",
    timeout: 60_000,
    reuseExistingServer: false,
  },
});
