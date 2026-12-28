import { randomBytes } from "node:crypto";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { testOrigin } from "./tests/e2e/endpoint";
import { defineConfig } from "@playwright/test";

// Every service the suite starts shares one launch secret. The setup project
// delivers it through the launch-URL fragment, as the desktop shell does.
process.env.APERTURE_UI_SECRET ??= randomBytes(32).toString("hex");
// Workers inherit the run's path; saved launch state stays outside test artifacts.
process.env.APERTURE_E2E_LAUNCH_STATE ??= join(
  tmpdir(),
  `aperture-playwright-${randomBytes(24).toString("hex")}`,
  "launch.json",
);
export const launchState = process.env.APERTURE_E2E_LAUNCH_STATE;

export default defineConfig({
  testDir: "tests/e2e",
  globalSetup: "./tests/e2e/launch.lifecycle.ts",
  workers: 1,
  timeout: 90_000,
  use: {
    baseURL: testOrigin,
    viewport: { width: 1440, height: 960 },
    screenshot: "only-on-failure",
    trace: process.env.APERTURE_RELEASE_REQUIRED === "1" ? "off" : "retain-on-failure",
  },
  projects: [
    { name: "launch", testMatch: /launch\.setup\.ts/, use: { trace: "off", screenshot: "off" } },
    { name: "e2e", dependencies: ["launch"], use: { storageState: launchState } },
  ],
  webServer: {
    command: "bash scripts/e2e-server.sh",
    url: testOrigin + "/api/health",
    // Allow a fresh pinned Go toolchain to compile the service.
    timeout: 180_000,
    gracefulShutdown: { signal: "SIGTERM", timeout: 30_000 },
  },
});
