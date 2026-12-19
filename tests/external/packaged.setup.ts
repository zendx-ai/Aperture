import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, rm, stat } from "node:fs/promises";
import { tmpdir } from "node:os";
import { isAbsolute, join } from "node:path";
import { createInterface } from "node:readline";

// Keep the logged-in operating system user's home. Only the application
// workspace, browser profiles, token files, and service port belong to this run.
export default async function startCandidate() {
  const binary = process.env.APERTURE_RELEASE_APP;
  if (!binary || !isAbsolute(binary)) throw new Error("Missing absolute candidate path.");
  const root = await mkdtemp(join(tmpdir(), "aperture-clients-"));
  const data = join(root, "workspace");
  const secret = randomBytes(32).toString("hex");
  const host = Object.fromEntries(
    Object.entries(process.env).filter(([name]) => !name.startsWith("APERTURE_")),
  );
  const server = spawn(binary, ["serve", "--data-dir", data, "--port", "0"], {
    cwd: root,
    env: {
      ...host,
      APERTURE_DATA_DIR: data,
      APERTURE_PORT: "0",
      APERTURE_UI_SECRET: secret,
      APERTURE_TEST_DISPLAY: "headless",
    },
    stdio: ["ignore", "pipe", "ignore"],
  });
  const lines = createInterface({ input: server.stdout });
  const closed = once(server, "close").then(
    ([code]) => code === 0,
    () => false,
  );
  const terminate = () => {
    if (server.exitCode === null && server.signalCode === null) server.kill("SIGTERM");
  };
  process.once("exit", terminate);
  const cleanup = async () => {
    terminate();
    const deadline = setTimeout(() => server.kill("SIGKILL"), 45_000);
    const clean = await closed;
    clearTimeout(deadline);
    process.off("exit", terminate);
    if (!clean) throw new Error("Candidate did not shut down cleanly. Private test data retained.");
    await rm(root, { recursive: true, force: true });
  };
  const timer = setTimeout(terminate, 45_000);
  try {
    // Consume the launch secret in memory. Never emit the URL in test output.
    const launch = await Promise.race([once(lines, "line").then(([line]) => line), closed]);
    const match =
      typeof launch === "string" &&
      /^Open Aperture: (http:\/\/127\.0\.0\.1:[1-9]\d*)\/#bootstrap=(\w+)$/.exec(launch);
    if (!match || match[2] !== secret) throw new Error("Isolated candidate startup failed.");
    const token = join(data, "agent-token");
    for (const path of [token, join(data, "workspace.sqlite")]) {
      if (!(await stat(path)).isFile())
        throw new Error("Candidate did not use the requested workspace.");
    }
    process.env.APERTURE_EXTERNAL_TEST_URL = match[1];
    process.env.APERTURE_TOKEN_FILE = token;
    process.env.APERTURE_EXTERNAL_UI_SECRET = secret;
    return cleanup;
  } catch (error) {
    await cleanup();
    throw error;
  } finally {
    clearTimeout(timer);
    lines.close();
  }
}
