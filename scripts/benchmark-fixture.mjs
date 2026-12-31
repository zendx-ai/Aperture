// Shared synthetic fixture lifecycle. Never connects to an existing workspace.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { createServer, request } from "node:http";
import { chmod, mkdtemp, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { tmpdir } from "node:os";

export const digest = (value) => createHash("sha256").update(value).digest("hex");
export function failure(code) {
  return Object.assign(new Error(code), { code });
}

export function createBenchmarkFixture({
  name,
  options,
  report,
  handleOrigin,
  connectionReuse = false,
}) {
  let originURL;
  const origin = createServer((req, res) => handleOrigin(req, res, originURL));
  const listen = (server) =>
    new Promise((resolve, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", resolve);
    });
  let denied = 0,
    forwarded = 0,
    reusedToOrigin = 0,
    reusedToProxy = 0;
  const proxySockets = new WeakSet();
  const proxy = createServer((req, res) => {
    let url;
    try {
      url = new URL(req.url);
    } catch {
      denied++;
      res.writeHead(403).end();
      return;
    }
    // Validate the complete authority before opening any outbound connection. No DNS.
    if (url.origin !== originURL || url.username || url.password || req.method !== "GET") {
      denied++;
      res.writeHead(403).end();
      return;
    }
    forwarded++;
    if (connectionReuse) {
      if (proxySockets.has(req.socket)) reusedToProxy++;
      proxySockets.add(req.socket);
    }
    const upstream = request(
      {
        hostname: "127.0.0.1",
        port: origin.address().port,
        path: url.pathname + url.search,
        method: "GET",
        headers: {
          host: new URL(originURL).host,
          "accept-encoding": req.headers["accept-encoding"] ?? "",
        },
        timeout: 10000,
      },
      (response) => {
        if (connectionReuse && upstream.reusedSocket) reusedToOrigin++;
        res.writeHead(response.statusCode, response.headers);
        response.on("error", () => res.destroy());
        response.pipe(res);
      },
    );
    upstream.on("timeout", () => upstream.destroy());
    upstream.on("error", () => {
      if (!res.headersSent) res.writeHead(502);
      res.end();
    });
    req.on("aborted", () => upstream.destroy());
    upstream.end();
  });
  proxy.on("connect", (_req, socket) => {
    denied++;
    socket.on("error", () => socket.destroy());
    socket.end("HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n");
  });
  let dir,
    child,
    endpoint,
    token,
    exited,
    childExitCode,
    closed = false,
    interrupted = false;
  const sessions = new Set(),
    leases = new Map();
  const client = `${name}-${randomUUID()}`;
  for (const signal of ["SIGINT", "SIGTERM"])
    process.once(signal, () => {
      interrupted = true;
    });
  function fetchAPI(path, init = {}) {
    return fetch(endpoint + path, {
      ...init,
      headers: {
        Authorization: `Bearer ${token}`,
        "X-Aperture-Client": client,
        ...init.headers,
      },
      signal: AbortSignal.timeout(60000),
    });
  }
  async function api(path, body) {
    const response = await fetchAPI(path, {
      method: body ? "POST" : "GET",
      headers: {
        "Content-Type": "application/json",
      },
      body: body ? JSON.stringify(body) : undefined,
    });
    const text = await response.text();
    if (text.length > 8 * 1024 * 1024) throw failure("response_limit");
    const result = JSON.parse(text);
    if (!response.ok || result.error)
      throw Object.assign(
        failure(
          /^[a-zA-Z_]+$/.test(result.error?.code) ? result.error.code : `http_${response.status}`,
        ),
        { stage: report.stage },
      );
    return result;
  }
  async function command(input) {
    report.stage = input.type;
    const result = await api("/api/command", {
      ...input,
      omitState: true,
      ...(["proxy.create", "session.act", "session.evaluate"].includes(input.type)
        ? { requestId: randomUUID() }
        : {}),
      ...(leases.has(input.sessionId) &&
      [
        "session.act",
        "session.evaluate",
        "session.stop",
        "session.pageLoading",
        "session.fetch",
      ].includes(input.type)
        ? { lease: leases.get(input.sessionId) }
        : {}),
    });
    if (result.data?.lease) leases.set(result.data.lease.sessionId, result.data.lease);
    if (result.data?.session?.id && input.type === "session.start")
      sessions.add(result.data.session.id);
    return result.data;
  }
  async function evaluate(sessionId, expression) {
    const data = await command({
      type: "session.evaluate",
      sessionId,
      expression,
      timeoutMs: 30000,
    });
    assert.equal(data.evaluation.type, "json");
    assert.equal(data.evaluation.truncated, false);
    return data.evaluation.value;
  }
  async function start() {
    await listen(origin);
    originURL = `http://127.0.0.1:${origin.address().port}`;
    await listen(proxy);
    dir = await mkdtemp(join(tmpdir(), `aperture-${name}-`));
    await chmod(dir, 0o700);
    const env = Object.fromEntries(
      Object.entries(process.env).filter(([key]) =>
        ["PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "SystemRoot", "WINDIR"].includes(key),
      ),
    );
    env.TMPDIR = dir;
    if (options.chromium) env.APERTURE_CHROMIUM_PATH = options.chromium;
    child = spawn(options.binary, ["serve", "--data-dir", dir, "--port", "0"], {
      cwd: dir,
      env,
      stdio: ["ignore", "pipe", "ignore"],
    });
    exited = new Promise((resolve) => {
      child.once("exit", (code) => {
        childExitCode = code;
        closed = true;
        resolve();
      });
      child.once("error", () => {
        closed = true;
        resolve();
      });
    });
    let buffer = "",
      timer;
    try {
      await Promise.race([
        new Promise((resolve) =>
          child.stdout.on("data", (chunk) => {
            buffer = (buffer + chunk).slice(-16384);
            const match = buffer.match(/Open Aperture:\s+(http:\/\/127\.0\.0\.1:\d+)\//);
            if (match) {
              endpoint = match[1];
              buffer = "";
              resolve();
            }
          }),
        ),
        exited.then(() => {
          throw failure("service_exited");
        }),
        new Promise((_, reject) => {
          timer = setTimeout(() => reject(failure("startup_timeout")), 30000);
        }),
      ]);
    } finally {
      clearTimeout(timer);
    }
    token = (await readFile(join(dir, "agent-token"), "utf8")).trim();
  }
  async function cleanup() {
    let clean = true;
    for (const sessionId of sessions) {
      try {
        await command({ type: "session.stop", sessionId });
      } catch {
        clean = false;
      }
    }
    if (child && !closed) child.kill("SIGTERM");
    if (exited) {
      let timer;
      const graceful = await Promise.race([
        exited.then(() => true),
        new Promise((resolve) => {
          timer = setTimeout(() => resolve(false), 15000);
        }),
      ]);
      clearTimeout(timer);
      if (!graceful) {
        clean = false;
        child.kill("SIGKILL");
        await exited;
      }
    }
    if (childExitCode !== undefined && childExitCode !== 0) clean = false;
    proxy.closeAllConnections();
    origin.closeAllConnections();
    await Promise.all([
      new Promise((resolve) => proxy.close(resolve)),
      new Promise((resolve) => origin.close(resolve)),
    ]);
    if (dir && clean) await rm(dir, { recursive: true, force: true });
    report.cleanup = { clean, privateWorkspaceRetained: Boolean(dir && !clean) };
    report.proxy = {
      forwarded,
      deniedNonFixture: denied,
      ...(connectionReuse ? { reusedToProxy, reusedToOrigin } : {}),
    };
    if (!clean) report.failures++;
  }
  return {
    start,
    cleanup,
    api,
    command,
    evaluate,
    fetchAPI,
    sessions,
    get originURL() {
      return originURL;
    },
    get proxyPort() {
      return proxy.address().port;
    },
    get forwarded() {
      return forwarded;
    },
    get pid() {
      return child.pid;
    },
    checkInterrupt() {
      if (interrupted) throw failure("interrupted");
    },
  };
}
