import { randomBytes } from "node:crypto";
import { defineConfig } from "@playwright/test";

// Every service the suite starts shares one launch secret. The setup project
// delivers it through the launch-URL fragment, as the desktop shell does.
process.env.APERTURE_UI_SECRET ??= randomBytes(32).toString("hex");
export const launchState = "test-results/.auth/launch.json";

export default defineConfig({
  testDir: "tests/e2e",
  workers: 1,
  timeout: 90_000,
  use: {
    baseURL: "http://127.0.0.1:4320",
    viewport: { width: 1440, height: 960 },
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
  projects: [
    { name: "launch", testMatch: /launch\.setup\.ts/ },
    { name: "e2e", dependencies: ["launch"], use: { storageState: launchState } },
  ],
  webServer: {
    command: "bash scripts/e2e-server.sh",
    url: "http://127.0.0.1:4320/api/health",
    // Allow a fresh pinned Go toolchain to compile the service.
    timeout: 180_000,
    gracefulShutdown: { signal: "SIGTERM", timeout: 30_000 },
  },
});
