#!/usr/bin/env node
// Local-only macOS fixture study. Reports contain no tokens, paths or page state.
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { access, readFile } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { createBenchmarkFixture, digest } from "./benchmark-fixture.mjs";
import { performance } from "node:perf_hooks";
const usage =
  "node scripts/benchmark-resources.mjs --binary /absolute/Aperture [--chromium /absolute/chromium] [--reads 100]";
const options = { reads: 100 };
for (let i = 2; i < process.argv.length; i++) {
  const key = process.argv[i];
  if (key === "--help") {
    console.log(usage);
    process.exit(0);
  }
  assert.ok(["--binary", "--chromium", "--reads"].includes(key) && process.argv[i + 1], usage);
  options[key.slice(2)] = process.argv[++i];
}
assert.equal(process.platform, "darwin", "macOS required");
assert.ok(options.binary && isAbsolute(options.binary), usage);
assert.ok(!options.chromium || isAbsolute(options.chromium), usage);
options.reads = Number(options.reads);
assert.ok(
  Number.isSafeInteger(options.reads) && options.reads >= 1 && options.reads <= 1000,
  usage,
);
await access(options.binary);
if (options.chromium) await access(options.chromium);
const html = Buffer.from(
  '<!doctype html><meta charset="utf-8"><title>Resource fixture</title><link rel="icon" href="data:,"><main>Controlled local resource fixture</main>',
);
let fixtureRequests = 0;
const handleOrigin = (req, res, originURL) => {
  if (
    req.method !== "GET" ||
    req.headers.host !== new URL(originURL).host ||
    req.url !== "/index.html"
  ) {
    res.writeHead(403).end();
    return;
  }
  fixtureRequests++;
  res.writeHead(200, {
    "Content-Type": "text/html; charset=utf-8",
    "Content-Length": html.length,
    "Cache-Control": "no-store",
    "Content-Security-Policy": "default-src 'none'; img-src data:",
  });
  res.end(html);
};
const report = {
  schema: 1,
  measuredAt: new Date().toISOString(),
  fixtureOnly: true,
  platform: process.platform,
  arch: process.arch,
  readsPerPhase: options.reads,
  fixture: { bytes: html.length, sha256: digest(html) },
  sampling: {
    order: [0, 1, 3],
    settleMs: 6000,
    idleMs: 3000,
    warmupReads: 3,
    memoryIntervalMs: 250,
    requestConcurrency: 1,
    psFields: ["rss", "time"],
    rssUnit: "KiB (1024 bytes)",
    cpuUnit: "seconds",
    cpuResolutionSeconds: 0.01,
  },
  constraints: [
    "Server RSS is sampled using numeric ps for the owned server PID only; it excludes Chromium children and the Node harness.",
    "Process-tree sampling is omitted: no global process inventory or command lines are read.",
    "RSS includes shared mappings and is not unique physical memory. Session memory is the API-reported browser RSS sum, not host RAM.",
    "API memoryMb uses MiB (1024 squared bytes); values can be cached (approximately five seconds); sources and missing values are retained. Session sums can double-count shared pages.",
    "CPU is cumulative server user plus system CPU from ps, rounded to hundredths; short intervals can report zero. Child CPU is excluded.",
    "Timings include local HTTP, JSON parsing and server work; response body bytes exclude HTTP headers. Keep-alive uses fetch defaults.",
    "Single ascending run, not statistical inference; startup, host load, allocator retention and growing fixture profile history affect comparisons.",
    "Only loopback fixture traffic is forwarded by a required deny-by-default proxy; inherited APERTURE variables are removed and private profile directories are temporary.",
  ],
  samples: [],
  failures: 0,
};
const exec = promisify(execFile);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
function checkInterrupt() {
  harness.checkInterrupt();
}
async function sample() {
  checkInterrupt();
  const { stdout } = await exec(
    "/bin/ps",
    ["-p", String(harness.pid), "-o", "rss=", "-o", "time="],
    {
      timeout: 5000,
    },
  );
  const match = stdout.trim().match(/^(\d+)\s+(?:(\d+)-)?(\d+):(\d+(?:\.\d+)?)$/);
  assert.ok(match, "unexpected_numeric_ps_format");
  return {
    rssKiB: Number(match[1]),
    cpuSeconds: Number(match[2] ?? 0) * 86400 + Number(match[3]) * 60 + Number(match[4]),
  };
}
async function phase(work) {
  const before = await sample(),
    samples = [before];
  let active = true,
    sampleError;
  const sampler = (async () => {
    while (active) {
      await sleep(250);
      if (active) samples.push(await sample());
    }
  })().catch((error) => {
    sampleError = error;
  });
  const start = performance.now();
  let result, elapsedMs, after;
  try {
    result = await work();
    elapsedMs = performance.now() - start;
    after = await sample();
  } finally {
    active = false;
    await sampler;
  }
  if (sampleError) throw sampleError;
  samples.push(after);
  return {
    elapsedMs,
    serverCpuSeconds: Math.max(0, after.cpuSeconds - before.cpuSeconds),
    serverRssKiB: {
      before: before.rssKiB,
      after: after.rssKiB,
      min: Math.min(...samples.map((s) => s.rssKiB)),
      max: Math.max(...samples.map((s) => s.rssKiB)),
      mean: samples.reduce((n, s) => n + s.rssKiB, 0) / samples.length,
      samples: samples.length,
    },
    ...result,
  };
}
async function readState() {
  const start = performance.now();
  const response = await harness.fetchAPI("/api/state", {
    headers: {
      "Accept-Encoding": "identity",
    },
  });
  const body = await response.arrayBuffer();
  assert.ok(response.ok && body.byteLength < 8 * 1024 * 1024, "state_read_failed");
  assert.ok(
    !response.headers.get("content-encoding") ||
      response.headers.get("content-encoding") === "identity",
    "unexpected_encoding",
  );
  const state = JSON.parse(Buffer.from(body).toString("utf8"));
  assert.equal(state.sessions.length, sessions.size);
  return { state, bytes: body.byteLength, ms: performance.now() - start };
}
function memories(state) {
  const rows = state.sessions.map((s) => ({
    memoryMb: s.metrics?.memoryMb ?? null,
    physicalFootprintMb: s.metrics?.physicalFootprintMb ?? null,
    memorySource: s.metrics?.memorySource ?? "unavailable",
  }));
  return {
    sessions: rows,
    footprintSumMiB: rows.every((s) => s.physicalFootprintMb !== null)
      ? rows.reduce((n, s) => n + s.physicalFootprintMb, 0)
      : null,
    knownTotalMb: rows.reduce((n, s) => n + (s.memoryMb ?? 0), 0),
    missing: rows.filter((s) => s.memoryMb === null).length,
  };
}
const harness = createBenchmarkFixture({
  name: "resources",
  options,
  report,
  handleOrigin,
  connectionReuse: false,
});
const { api, command, evaluate, sessions } = harness;
try {
  await harness.start();
  const originURL = harness.originURL;
  report.binarySha256 = digest(await readFile(options.binary));
  report.version = (await api("/api/health")).version;
  const state = await api("/api/state");
  assert.ok(
    state.engines.some(
      (engine) => (engine.kind === "chromium" || engine.id === "chromium") && engine.available,
    ),
    "chromium_unavailable",
  );
  const engine = state.engines.find(
    (engine) => engine.id === "chromium" || engine.kind === "chromium",
  );
  report.engine = {
    id: "chromium",
    version: engine.version ?? null,
    engineFamily: engine.engineFamily ?? null,
  };
  assert.equal(state.sessions.length, 0, "workspace_not_empty");
  const proxyEntity = (
    await command({
      type: "proxy.create",
      input: {
        name: "Resource loopback only",
        scheme: "http",
        host: "127.0.0.1",
        port: harness.proxyPort,
      },
    })
  ).proxy;
  for (const count of [0, 1, 3]) {
    checkInterrupt();
    while (sessions.size < count) {
      const profile = (
        await command({
          type: "profile.create",
          input: {
            name: `Resource fixture ${sessions.size + 1}`,
            engine: "chromium",
            startUrl: "about:blank",
            proxyId: proxyEntity.id,
            proxyPolicy: "required",
          },
        })
      ).profile;
      const session = (
        await command({
          type: "session.start",
          profileId: profile.id,
          display: "headless",
          inputMode: "rules",
          allowedOrigins: [originURL],
        })
      ).session;
      assert.equal(session.display, "headless");
      assert.equal(session.proxyEnforced, true);
      await command({
        type: "session.act",
        sessionId: session.id,
        action: { type: "navigate", url: `${originURL}/index.html` },
      });
      const content = await evaluate(
        session.id,
        '({ text: document.querySelector("main").textContent })',
      );
      assert.equal(content.text, "Controlled local resource fixture");
    }
    await sleep(report.sampling.settleMs);
    for (let i = 0; i < 3; i++) await readState();
    const idle = await phase(async () => {
      await sleep(report.sampling.idleMs);
      return {};
    });
    const memoryBefore = memories((await readState()).state);
    const reads = await phase(async () => {
      const sizes = [],
        times = [];
      for (let i = 0; i < options.reads; i++) {
        checkInterrupt();
        const read = await readState();
        sizes.push(read.bytes);
        times.push(read.ms);
      }
      return {
        reads: options.reads,
        responseBodyBytes: {
          min: Math.min(...sizes),
          max: Math.max(...sizes),
          total: sizes.reduce((n, v) => n + v, 0),
        },
        timePerReadMs: {
          mean: times.reduce((n, v) => n + v, 0) / times.length,
          min: Math.min(...times),
          max: Math.max(...times),
        },
      };
    });
    report.samples.push({
      sessions: count,
      verifiedMatchingFixture: true,
      idle,
      reads,
      reportedMemoryBefore: memoryBefore,
      reportedMemoryAfter: memories((await readState()).state),
    });
  }
  report.fixtureRequests = fixtureRequests;
} catch (error) {
  report.failures++;
  report.failureStage = error.stage ?? report.stage;
  report.error =
    typeof error.code === "string" && /^[a-zA-Z_0-9]+$/.test(error.code)
      ? error.code
      : error.name === "AssertionError"
        ? "verification_failed"
        : error.name === "TimeoutError"
          ? "request_timeout"
          : "setup_or_request_failed";
} finally {
  await harness.cleanup();
}

delete report.stage;
console.log(JSON.stringify(report, null, 2));
process.exitCode = report.failures ? 1 : 0;
