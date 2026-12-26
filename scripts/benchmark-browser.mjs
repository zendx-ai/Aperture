#!/usr/bin/env node
// Local, synthetic HTTP-agent benchmark. Never connects to an existing workspace.
import assert from "node:assert/strict";
import {
  attachReader,
  controls,
  detachReader,
  nextList,
  readRows,
  refreshControls,
  rowText,
} from "./benchmark-reads.mjs";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import { createHash, randomUUID } from "node:crypto";
import { createServer } from "node:http";
import { createReadStream } from "node:fs";
import { access, chmod, mkdtemp, readFile, rm } from "node:fs/promises";
import { availableParallelism, cpus, loadavg, platform, release, tmpdir } from "node:os";
import { isAbsolute, join } from "node:path";
import { performance } from "node:perf_hooks";

const usage = `Usage: node scripts/benchmark-browser.mjs --baseline /absolute/aperture [--current /absolute/aperture] [--trials 7] [--chromium /absolute/chromium | --native-export /absolute/source-export [--current-native-export /absolute/other-export]] [--extended] [--live-rows] [--external-reads] [--smoke]
JSON results go to stdout; progress goes to stderr. Smoke runs one measured trial per variant and is not performance evidence.`;
const options = { trials: 7, smoke: false };
for (let i = 2; i < process.argv.length; i++) {
  const flag = process.argv[i];
  if (flag === "--help") {
    console.log(usage);
    process.exit(0);
  }
  if (["--smoke", "--extended", "--live-rows", "--external-reads"].includes(flag)) {
    options[flag.slice(2)] = true;
    continue;
  }
  if (
    ![
      "--baseline",
      "--current",
      "--trials",
      "--chromium",
      "--native-export",
      "--current-native-export",
    ].includes(flag) ||
    !process.argv[i + 1]
  )
    throw new Error(usage);
  options[flag.slice(2)] = process.argv[++i];
}
const nativeExport = options["native-export"];
const currentExport = options["current-native-export"];
const external = options["external-reads"];
const paths = [
  options.baseline,
  options.current,
  options.chromium,
  nativeExport,
  currentExport,
].filter(Boolean);
const routes = ["/form", "/rows"];
if (external) routes.push("/rows");
const engineId = nativeExport ? "native-fingerprint" : "chromium";
if (
  !options.baseline ||
  (nativeExport && options.chromium) ||
  (currentExport && (!options.current || !nativeExport)) ||
  !paths.every(isAbsolute)
)
  throw new Error(usage);
options.trials = options.smoke ? 1 : Number(options.trials);
if (
  !Number.isSafeInteger(options.trials) ||
  options.trials < (options.smoke ? 1 : 7) ||
  options.trials > 100
)
  throw new Error("Use 7–100 trials, or --smoke.");
for (const path of paths) await access(path);

const values = {
  first: "Synthetic",
  last: "Researcher",
  city: "Local City",
  note: "Verified benchmark note",
};
const confirmation = `Confirmed: ${Object.values(values).join(" | ")}`;
const form = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Aperture benchmark form</title><main><h1>Local synthetic form</h1>${Object.keys(
  values,
)
  .map((id) => `<label for="${id}">${id}</label><input id="${id}" type="text">`)
  .join(
    "",
  )}<button id="preview" type="button">Preview</button><button id="confirm" type="button">Confirm locally</button><p id="status">Ready</p></main><script>let previewed=false;const status=document.querySelector('#status');document.querySelector('#preview').onclick=()=>{previewed=true;status.textContent='Preview ready'};document.querySelector('#confirm').onclick=()=>{status.textContent=previewed?'Confirmed: '+['first','last','city','note'].map(id=>document.getElementById(id).value).join(' | '):'Missing preview'};</script></html>`;
const rows = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Aperture benchmark rows</title><main>${Array.from({ length: 30000 }, (_, i) => `<div class="row"><a href="/detail/${i}">${rowText(i)}</a></div>`).join("")}</main></html>`;
const fixtureRequests = { form: 0, rows: 0, controls: 0, next: 0 };
const fixture = createServer((req, res) => {
  if (req.method !== "GET" || req.headers.host !== new URL(fixtureURL).host) {
    res.writeHead(403).end();
    return;
  }
  res.setHeader("Cache-Control", "no-store");
  res.setHeader("Content-Type", "text/html; charset=utf-8");
  if (req.url === "/form") {
    fixtureRequests.form++;
    res.end(form);
  } else if (req.url === "/rows") {
    fixtureRequests.rows++;
    res.end(rows);
  } else if (options.extended && req.url === "/controls") {
    fixtureRequests.controls++;
    res.end(controls);
  } else if (options["live-rows"] && req.url === "/next") {
    fixtureRequests.next++;
    res.end(nextList);
  } else {
    res.statusCode = 404;
    res.end("Local fixture route unavailable");
  }
});
await new Promise((resolve) => fixture.listen(0, "127.0.0.1", resolve));
const fixtureURL = `http://127.0.0.1:${fixture.address().port}`;
const variants = [];
let interrupted = false;
let cleaning = false;
for (const signal of ["SIGINT", "SIGTERM"])
  process.once(signal, () => {
    interrupted = true;
  });
const report = {
  schema: 3,
  mode: options.smoke ? "smoke" : "warm",
  transport: external
    ? "HTTP agent commands plus a separate exclusive Puppeteer connection"
    : "HTTP agent commands",
  timestamp: new Date().toISOString(),
  trials: options.trials,
  warmups: 1,
  host: {
    platform: platform(),
    release: release(),
    architecture: process.arch,
    cores: cpus().length,
    availableParallelism: availableParallelism(),
    loadBefore: loadavg(),
  },
  fixture: {
    sha256: createHash("sha256").update(form).update(rows).digest("hex"),
    rows: 30000,
    returnedRows: 2,
    formFields: 4,
    clicks: 2,
    sessionsPerVariant: routes.length,
    ...(options.extended
      ? { controlsSHA256: createHash("sha256").update(controls).digest("hex") }
      : {}),
    ...(options["live-rows"]
      ? { catalogSHA256: createHash("sha256").update(nextList).digest("hex") }
      : {}),
  },
  limits: { requestTimeoutMs: 60000, responseBytes: 4 * 1024 * 1024 },
  order: [],
  variants: [],
  failures: 0,
  verdict: options.smoke ? "setup and correctness only" : "descriptive local timings",
};

function safeCode(error) {
  // Never publish arbitrary provider, browser, server, URL or filesystem messages.
  if (error?.code && /^[a-zA-Z0-9_]{1,80}$/.test(error.code)) return error.code;
  return error?.name === "AssertionError" ? "verification_failed" : "request_or_setup_failed";
}
function fail(code) {
  const error = new Error(code);
  error.code = code;
  return error;
}
async function jsonRequest(v, path, body, timeout = 60000) {
  if (interrupted && !cleaning) throw fail("interrupted");
  const response = await fetch(v.endpoint + path, {
    method: body ? "POST" : "GET",
    headers: {
      Authorization: `Bearer ${v.token}`,
      "X-Aperture-Client": v.client,
      ...(body ? { "Content-Type": "application/json" } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(timeout),
  });
  let size = 0;
  const chunks = [];
  for await (const chunk of response.body) {
    size += chunk.byteLength;
    if (size > report.limits.responseBytes) throw fail("response_too_large");
    chunks.push(chunk);
  }
  let result;
  try {
    result = JSON.parse(Buffer.concat(chunks).toString());
  } catch {
    throw fail("invalid_json");
  }
  if (!response.ok) throw fail(`http_${response.status}`);
  if (result.error) throw fail("command_error");
  return result;
}
async function command(v, input) {
  const body = { ...input, omitState: true };
  if (v.leases.has(body.sessionId) && body.type !== "session.observe")
    body.lease = v.leases.get(body.sessionId);
  if (["session.act", "session.batch"].includes(body.type)) body.requestId = randomUUID();
  const result = await jsonRequest(v, "/api/command", body);
  if (result.data?.lease) v.leases.set(result.data.lease.sessionId, result.data.lease);
  return result.data;
}
async function startVariant(label, binary, engineExport = nativeExport) {
  const dir = await mkdtemp(join(tmpdir(), "aperture-benchmark-"));
  await chmod(dir, 0o700);
  const env = Object.fromEntries(
    Object.entries(process.env).filter(([key]) => !key.startsWith("APERTURE_")),
  );
  if (options.chromium) env.APERTURE_CHROMIUM_PATH = options.chromium;
  const child = spawn(binary, ["serve", "--data-dir", dir, "--port", "0"], {
    cwd: dir,
    env,
    stdio: ["ignore", "pipe", "ignore"],
  });
  const v = {
    label,
    dir,
    child,
    endpoint: "",
    client: `benchmark-${randomUUID()}`,
    leases: new Map(),
    sessions: [],
    closed: false,
    exitCode: null,
  };
  variants.push(v);
  const exited = new Promise((resolve) => {
    child.once("exit", (code, signal) => {
      v.closed = true;
      v.exitCode = code;
      resolve({ code, signal });
    });
    child.once("error", () => {
      v.closed = true;
      resolve({ code: -1 });
    });
  });
  v.exited = exited;
  let buffer = "";
  const launch = new Promise((resolve, reject) => {
    child.stdout.on("data", (chunk) => {
      buffer = (buffer + chunk.toString()).slice(-16384);
      const match = buffer.match(/Open Aperture:\s+(http:\/\/127\.0\.0\.1:\d+)\//);
      if (match) {
        v.endpoint = match[1];
        buffer = "";
        resolve();
      }
    });
    exited.then(() => {
      if (!v.endpoint) reject(fail("service_start_failed"));
    });
  });
  let timer;
  try {
    await Promise.race([
      launch,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(fail("service_start_timeout")), 30000);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
  v.token = (await readFile(join(dir, "agent-token"), "utf8")).trim();
  const health = await jsonRequest(v, "/api/health");
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(binary)) hash.update(chunk);
  v.result = {
    label,
    binarySha256: hash.digest("hex"),
    version: health.version,
    samples: [],
    warmupFailures: 0,
    measuredFailures: 0,
    cleanupFailures: 0,
  };
  report.variants.push(v.result);
  if (engineExport) {
    const receipt = JSON.parse(await readFile(join(engineExport, "build-receipt.json"), "utf8"));
    const digest = receipt.buildId ?? receipt.bundleManifestSha256;
    assert.match(digest, /^[a-f0-9]{64}$/);
    v.result.engineBuild = digest;
    await promisify(execFile)(binary, ["setup-native-fingerprint", engineExport], {
      cwd: dir,
      env: { ...env, APERTURE_DATA_DIR: dir },
      timeout: 240000,
      maxBuffer: 1024 * 1024,
    });
  }
  const state = await jsonRequest(v, "/api/state");
  const engine = state.engines?.find((item) => item.kind === engineId || item.id === engineId);
  if (!engine?.available) throw fail("engine_unavailable");
  if (nativeExport && !engine.capabilities?.includes("canvas-text-variation"))
    throw fail("wrong_engine_capabilities");
  v.result.engine = { kind: engineId, version: engine.version, available: engine.available };
  for (const route of routes) {
    const data = await command(v, {
      type: "session.quick",
      engine: engineId,
      display: "headless",
      inputMode: "rules",
      url: fixtureURL + route,
      allowedOrigins: [fixtureURL],
    });
    const session = data.session;
    v.sessions.push(session.id);
    assert.equal(session.engine, engineId);
    if (nativeExport) assert.equal(session.engineFamily, "native-fingerprint");
    assert.equal(session.display, "headless");
    assert.equal(session.owner, v.client);
    assert.equal(data.lease?.owner, v.client);
    assert.ok(data.lease?.token);
    v.result.engine = {
      kind: session.engine,
      family: session.engineFamily,
      version: session.engineVersion,
      display: session.display,
    };
  }
  if (external) await attachReader(v, jsonRequest, fixtureURL);
  console.error(`${label}: started ${routes.length} owned headless sessions`);
  return v;
}
async function action(v, sessionId, action) {
  return command(v, { type: "session.act", sessionId, action });
}
async function observe(v, sessionId) {
  return (
    await command(v, { type: "session.observe", sessionId, interactiveOnly: true, maxElements: 20 })
  ).observation;
}
function verifyForm(observation, filled) {
  assert.equal(observation.title, "Aperture benchmark form");
  for (const [id, value] of Object.entries(values)) {
    const field = observation.elements.find((element) => element.name === id);
    assert.ok(field, `missing field ${id}`);
    assert.equal(field.value ?? "", filled ? value : "");
  }
  for (const name of ["Preview", "Confirm locally"])
    assert.ok(observation.elements.some((element) => element.name === name));
  if (filled) assert.ok(observation.text.includes(confirmation));
}
const workloads = [
  "interactiveObservation",
  "fullFormTurn",
  "batchedFormTurn",
  "guidedFormTurn",
  "largeDOMExtract",
];
const reads = [
  ...(options.extended ? ["evaluateBySelector", "evaluateByClass"] : []),
  ...(options["live-rows"] ? ["liveRows"] : []),
  ...(external ? ["externalBySelector", "externalByClass"] : []),
  ...(options["live-rows"] ? ["nextResults", "navigateRows"] : []),
];
workloads.push(...reads);
if (options.extended) workloads.push("replaceControls");
const turnActions = [
  { type: "navigate", url: fixtureURL + "/form" },
  ...Object.entries(values).map(([id, text]) => ({ type: "fill", selector: "#" + id, text })),
  { type: "click", selector: "#preview" },
  { type: "click", selector: "#confirm" },
];
async function workload(v, name) {
  if (reads.includes(name)) {
    const before = fixtureRequests.rows;
    const result = await readRows(v, name, command, fixtureURL);
    if (name === "navigateRows") assert.equal(fixtureRequests.rows, before + 1);
    return result;
  }
  if (name === "replaceControls") return refreshControls(v, command, fixtureURL);
  const [formSession, rowSession] = v.sessions;
  // Observation preparation is excluded; the complete form turn includes its navigation.
  if (name === "interactiveObservation")
    await action(v, formSession, { type: "navigate", url: fixtureURL + "/form" });
  const start = performance.now();
  const phases = {};
  const phase = async (label, task) => {
    const before = performance.now();
    const out = await task();
    phases[label] = performance.now() - before;
    return out;
  };
  let verified;
  if (name === "interactiveObservation") {
    const observation = await phase("observe", () => observe(v, formSession));
    verifyForm(observation, false);
    verified = { fields: 4, buttons: 2, requests: 1 };
  } else if (name !== "largeDOMExtract") {
    let observation;
    if (name === "batchedFormTurn") {
      const data = await phase("batch", () =>
        command(v, {
          type: "session.batch",
          sessionId: formSession,
          input: { actions: turnActions, observe: { interactiveOnly: true, maxElements: 20 } },
        }),
      );
      assert.equal(data.batch.completed, turnActions.length);
      assert.equal(data.batch.total, turnActions.length);
      observation = data.observation;
    } else {
      await phase("navigate", () => action(v, formSession, turnActions[0]));
      if (name === "guidedFormTurn") {
        const initial = await phase("observe", () => observe(v, formSession));
        verifyForm(initial, false);
        assert.ok(initial.text.includes("Ready"));
      }
      await phase("fourFills", async () => {
        for (const op of turnActions.slice(1, 5)) await action(v, formSession, op);
      });
      await phase("preview", () => action(v, formSession, turnActions[5]));
      if (name === "guidedFormTurn") {
        const preview = await phase("checkPreview", () => observe(v, formSession));
        assert.ok(preview.text.includes("Preview ready"));
      }
      await phase("confirm", () => action(v, formSession, turnActions[6]));
      observation = await phase("finalObserve", () => observe(v, formSession));
    }
    verifyForm(observation, true);
    verified = {
      navigations: 1,
      fields: 4,
      clicks: 2,
      confirmation: true,
      requests: name === "batchedFormTurn" ? 1 : name === "guidedFormTurn" ? 10 : 8,
    };
  } else {
    const extracted = await phase("extract", () =>
      command(v, {
        type: "session.extract",
        sessionId: rowSession,
        input: {
          selector: ".row",
          name: "Synthetic benchmark",
          query: "Local fixed rows",
          limit: 2,
          expectedCount: 30000,
        },
      }),
    );
    assert.equal(extracted.added, 2);
    assert.equal(extracted.duplicates, 0);
    const records = await phase("readRecords", () =>
      command(v, {
        type: "collection.records",
        collectionId: extracted.collection.id,
        input: { limit: 2 },
      }),
    );
    const items = records.collectionRecords.items;
    assert.equal(items.length, 2);
    assert.equal(records.collectionRecords.total, 2);
    for (let i = 0; i < 2; i++) {
      assert.equal(items[i].text, rowText(i));
      assert.equal(items[i].href, fixtureURL + "/detail/" + i);
      assert.equal(items[i].sourceUrl, fixtureURL + "/rows");
    }
    verified = { rows: 2, sourceRows: 30000, exactTextAndLinks: true, requests: 2 };
  }
  return { workload: name, durationMs: performance.now() - start, phasesMs: phases, verified };
}
async function sample(v, trial, warmup = false) {
  for (const name of workloads) {
    report.order.push({ variant: v.label, trial, workload: name, warmup });
    const start = performance.now();
    try {
      const result = await workload(v, name);
      if (!warmup) v.result.samples.push({ trial, ok: true, ...result });
    } catch (error) {
      report.failures++;
      v.result[warmup ? "warmupFailures" : "measuredFailures"]++;
      if (!warmup)
        v.result.samples.push({
          trial,
          workload: name,
          ok: false,
          elapsedMs: performance.now() - start,
          error: safeCode(error),
        });
      console.error(
        `${v.label}: ${warmup ? "warmup" : "trial " + trial} ${name} failed (${safeCode(error)})`,
      );
    }
  }
}
function median(sorted) {
  if (!sorted.length) return null;
  return (sorted[Math.floor((sorted.length - 1) / 2)] + sorted[Math.floor(sorted.length / 2)]) / 2;
}
function summarize(v) {
  v.result.summary = {};
  for (const workload of workloads) {
    const samples = v.result.samples.filter((s) => s.workload === workload);
    const durations = samples
      .filter((s) => s.ok)
      .map((s) => s.durationMs)
      .sort((a, b) => a - b);
    const count = durations.length;
    v.result.summary[workload] = {
      successful: count,
      failures: samples.length - count,
      medianMs: median(durations),
      p95Ms: count ? durations[Math.ceil(count * 0.95) - 1] : null,
      rangeMs: count ? [durations[0], durations.at(-1)] : null,
    };
  }
}

// Only compare complete runs. Keep matched trial differences separate
// from the ratio of each variant's overall median.
function compareWorkloads(baseline, current) {
  const comparisons = {};
  for (const workload of workloads) {
    const samples = (v) => v.samples.filter((s) => s.workload === workload);
    const old = samples(baseline);
    const savings = samples(current).map((s, i) => {
      assert.equal(s.trial, old[i].trial);
      return old[i].durationMs - s.durationMs;
    });
    assert.equal(savings.length, options.trials);
    comparisons[workload] = {
      pairs: savings.length,
      currentFaster: savings.filter((n) => n > 0).length,
      baselineFaster: savings.filter((n) => n < 0).length,
      ties: savings.filter((n) => n === 0).length,
      medianSavedMs: median(savings.sort((a, b) => a - b)),
    };
  }
  return comparisons;
}
async function cleanup(v) {
  let clean = true;
  if (v.externalSession) {
    try {
      await detachReader(v, jsonRequest);
    } catch {
      clean = false;
      v.result.cleanupFailures++;
      report.failures++;
    }
  }
  for (const sessionId of v.sessions) {
    try {
      await command(v, { type: "session.stop", sessionId });
    } catch {
      clean = false;
      if (v.result) v.result.cleanupFailures++;
      report.failures++;
    }
  }
  if (!v.closed) v.child.kill("SIGTERM");
  let timer;
  const graceful = await Promise.race([
    v.exited.then(() => true),
    new Promise((resolve) => {
      timer = setTimeout(() => resolve(false), 15000);
    }),
  ]);
  clearTimeout(timer);
  if (!graceful) {
    v.child.kill("SIGKILL");
    await v.exited;
    if (v.result) v.result.cleanupFailures++;
    report.failures++;
  }
  if (v.exitCode !== 0) {
    clean = false;
    if (v.result) v.result.cleanupFailures++;
    report.failures++;
  }
  // Never delete a potentially live browser directory after an unclean exit.
  if (clean && graceful) await rm(v.dir, { recursive: true, force: true });
  else {
    if (v.result) v.result.retainedForRecovery = true;
    console.error(v.label + ": retained a private benchmark workspace for recovery");
  }
}
try {
  await startVariant("baseline", options.baseline);
  if (options.current) await startVariant("current", options.current, currentExport);
  for (const v of variants) await sample(v, 0, true);
  for (let trial = 1; trial <= options.trials; trial++) {
    const order = trial % 2 === 1 ? variants : variants.slice().reverse();
    for (const v of order) {
      if (interrupted && !cleaning) throw fail("interrupted");
      await sample(v, trial);
    }
    console.error(`completed measured round ${trial}/${options.trials}`);
  }
} catch (error) {
  report.failures++;
  report.setupError = safeCode(error);
} finally {
  cleaning = true;
  for (const v of variants.reverse()) {
    try {
      await cleanup(v);
    } catch {
      report.failures++;
      if (v.result) v.result.cleanupFailures++;
    }
  }
  fixture.closeAllConnections();
  await new Promise((resolve) => fixture.close(resolve));
}
for (const v of variants) if (v.result) summarize(v);
if (report.failures) report.verdict = "incomplete run";
else if (!options.smoke && report.variants.length === 2) {
  report.comparisons = compareWorkloads(...report.variants);
}
report.fixture.requests = fixtureRequests;
report.host.loadAfter = loadavg();
console.log(JSON.stringify(report, null, 2));
if (report.failures) process.exitCode = 1;
