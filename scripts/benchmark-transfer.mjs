#!/usr/bin/env node
// Synthetic loopback-only benchmark. Use --cache to verify repeat anonymous reads in a fresh workspace.
import assert from "node:assert/strict";
import { access, readFile } from "node:fs/promises";
import { isAbsolute } from "node:path";
import { createBenchmarkFixture, digest, failure } from "./benchmark-fixture.mjs";
import { performance } from "node:perf_hooks";
import { brotliCompressSync, gzipSync, deflateSync } from "node:zlib";

const usage =
  "node scripts/benchmark-transfer.mjs --binary /absolute/Aperture [--chromium /absolute/chromium] [--trials 3] [--cache]";
const options = { trials: 3, cache: false };
for (let i = 2; i < process.argv.length; i++) {
  const key = process.argv[i];
  if (key === "--cache") {
    options.cache = true;
    continue;
  }
  if (key === "--help") {
    console.log(usage);
    process.exit(0);
  }
  if (!["--binary", "--chromium", "--trials"].includes(key) || !process.argv[i + 1])
    throw new Error(usage);
  options[key.slice(2)] = process.argv[++i];
}
assert.ok(options.binary && isAbsolute(options.binary), usage);
assert.ok(!options.chromium || isAbsolute(options.chromium), usage);
options.trials = Number(options.trials);
assert.ok(
  Number.isSafeInteger(options.trials) && options.trials >= 1 && options.trials <= 30,
  usage,
);
await access(options.binary);
if (options.chromium) await access(options.chromium);
const browserDigest = `async value => Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(value))), b => b.toString(16).padStart(2, '0')).join('')`;
const products = Array.from({ length: 1200 }, (_, id) => ({
  id,
  name: `Synthetic product ${id}`,
  description: "Locally generated useful inventory description.",
  price: id + 100,
}));
const meaningful = products
  .map((p) => `<li data-id="${p.id}">${p.name}: ${p.description} Price ${p.price}</li>`)
  .join("");
const html = Buffer.from(
  `<!doctype html><html><meta charset="utf-8"><title>Transfer fixture</title><link rel="icon" href="data:,"><main><h1>Synthetic inventory</h1><ul>${meaningful}</ul></main><script src="./app.js"></script><img src="./image.svg" alt="Synthetic chart"><audio preload="auto" src="./audio.wav"></audio></html>`,
);
const json = Buffer.from(JSON.stringify({ products }));
const script = Buffer.from(
  'document.documentElement.dataset.script="loaded";\n' +
    "// Synthetic script payload\n".repeat(4000),
);
const image = Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="blue"/></svg>',
);
const audio = Buffer.alloc(44 + 128000);
audio.write("RIFF");
audio.writeUInt32LE(audio.length - 8, 4);
audio.write("WAVEfmt ", 8);
audio.writeUInt32LE(16, 16);
audio.writeUInt16LE(1, 20);
audio.writeUInt16LE(1, 22);
audio.writeUInt32LE(8000, 24);
audio.writeUInt32LE(16000, 28);
audio.writeUInt16LE(2, 32);
audio.writeUInt16LE(16, 34);
audio.write("data", 36);
audio.writeUInt32LE(audio.length - 44, 40);
const assets = {
  "index.html": [html, "text/html; charset=utf-8"],
  "data.json": [json, "application/json"],
  "app.js": [script, "text/javascript"],
  "image.svg": [image, "image/svg+xml"],
  "audio.wav": [audio, "audio/wav"],
};
const compressed = new Map(
  Object.values(assets).map(([body]) => [
    body,
    { br: brotliCompressSync(body), gzip: gzipSync(body), deflate: deflateSync(body) },
  ]),
);
function negotiate(header) {
  const offers = String(header ?? "")
    .split(",")
    .map((part) => {
      const [name, ...params] = part.trim().split(";");
      const q = params.find((p) => p.trim().startsWith("q="));
      return [name.toLowerCase(), q ? Number(q.trim().slice(2)) : 1];
    });
  return (
    ["br", "gzip", "deflate"].find((name) =>
      offers.some(([offer, q]) => offer === name && q > 0),
    ) ?? "identity"
  );
}
const requests = [];
const handleOrigin = (req, res, originURL) => {
  const match = /^\/(identity|compressed|public)\/([a-z.]+)$/.exec(req.url ?? "");
  if (
    req.method !== "GET" ||
    req.headers.host !== new URL(originURL).host ||
    !match ||
    !assets[match[2]]
  ) {
    res.writeHead(403).end();
    return;
  }
  const [body, mime] = assets[match[2]];
  const encoding = match[1] !== "identity" ? negotiate(req.headers["accept-encoding"]) : "identity";
  const wire = encoding === "identity" ? body : compressed.get(body)[encoding];
  const row = {
    mode: match[1],
    resource: match[2],
    acceptEncoding: String(req.headers["accept-encoding"] ?? ""),
    encoding,
    bodyBytes: body.length,
    encodedBodyBytes: wire.length,
    bodySha256: digest(body),
    finished: false,
  };
  requests.push(row);
  res.on("finish", () => {
    row.finished = true;
  });
  res.writeHead(200, {
    "Content-Type": mime,
    "Content-Length": wire.length,
    "Cache-Control": match[1] === "public" ? "public, max-age=120" : "no-store",
    Vary: "Accept-Encoding",
    ...(encoding !== "identity" ? { "Content-Encoding": encoding } : {}),
  });
  res.end(wire);
};
const report = {
  schema: 1,
  fixtureOnly: true,
  trials: options.trials,
  fixture: Object.fromEntries(
    Object.entries(assets).map(([name, [body]]) => [
      name,
      { bytes: body.length, sha256: digest(body) },
    ]),
  ),
  samples: [],
  constraints: [
    "Encoded fixture body bytes exclude HTTP headers; API transfer bytes retain Chromium semantics.",
    "Profiles exist only in a new temporary workspace and are deleted with it after clean shutdown.",
    "Timings are descriptive local measurements.",
    "Repeat reads are measured separately from full page loads. The fixture proxy owns its own connection pool.",
  ],
  failures: 0,
};
const harness = createBenchmarkFixture({
  name: "transfer",
  options,
  report,
  handleOrigin,
  connectionReuse: true,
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
  const required = (
    await command({
      type: "profile.create",
      input: {
        name: "Synthetic missing proxy",
        engine: "chromium",
        startUrl: "about:blank",
        proxyPolicy: "required",
      },
    })
  ).profile;
  try {
    await command({
      type: "session.start",
      profileId: required.id,
      display: "headless",
      allowedOrigins: [originURL],
    });
    throw failure("missing_proxy_launch_accepted");
  } catch (error) {
    if (error.code !== "proxy_required") throw error;
    report.noProxyRequired = { rejected: true, code: error.code };
  }
  const proxyEntity = (
    await command({
      type: "proxy.create",
      input: {
        name: "Loopback fixture only",
        scheme: "http",
        host: "127.0.0.1",
        port: harness.proxyPort,
      },
    })
  ).proxy;
  if (options.cache) report.publicReads = [];
  for (let trial = 1; trial <= options.trials; trial++) {
    // Reverse order between trials to reduce fixed-order timing bias.
    const modes = [
      { encoding: "identity", policy: "normal" },
      { encoding: "compressed", policy: "normal" },
      { encoding: "compressed", policy: "minimal-ssr" },
    ];
    if (trial % 2 === 0) modes.reverse();
    for (const mode of modes) {
      harness.checkInterrupt();
      const profile = (
        await command({
          type: "profile.create",
          input: {
            name: `Synthetic ${trial} ${mode.encoding} ${mode.policy}`,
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
      try {
        if (mode.policy === "minimal-ssr")
          await command({
            type: "session.pageLoading",
            sessionId: session.id,
            input: { preset: "minimal-ssr" },
          });
        const offset = requests.length,
          proxyBefore = harness.forwarded,
          start = performance.now();
        await command({
          type: "session.act",
          sessionId: session.id,
          action: { type: "navigate", url: `${originURL}/${mode.encoding}/index.html` },
        });
        const content = await evaluate(
          session.id,
          `(async () => ({ count: document.querySelectorAll('main li').length, textSha256: await (${browserDigest})(document.querySelector('main').textContent), script: document.documentElement.dataset.script === 'loaded' }))()`,
        );
        assert.equal(content.count, products.length);
        assert.equal(
          content.textSha256,
          digest(
            "Synthetic inventory" +
              products.map((p) => `${p.name}: ${p.description} Price ${p.price}`).join(""),
          ),
        );
        assert.equal(content.script, mode.policy === "normal");
        const decoded = await evaluate(
          session.id,
          `(async () => { const r = await fetch('./data.json'); const text = await r.text(); const data = JSON.parse(text); return { sha256: await (${browserDigest})(text), count: data.products.length }; })()`,
        );
        assert.equal(decoded.count, products.length);
        assert.equal(decoded.sha256, digest(json));
        const files = (
          await command({
            type: "session.files",
            sessionId: session.id,
            limit: 500,
            timeoutMs: 10000,
          })
        ).files;
        assert.ok(files, "files_missing");
        const fixture = requests.slice(offset);
        assert.equal(fixture.filter((r) => r.resource === "index.html").length, 1);
        assert.equal(fixture.filter((r) => r.resource === "data.json").length, 1);
        assert.ok(fixture.every((r) => r.finished));
        assert.equal(harness.forwarded - proxyBefore, fixture.length);
        if (mode.encoding === "compressed")
          assert.ok(
            fixture
              .filter((r) => ["index.html", "data.json"].includes(r.resource))
              .every((r) => r.encoding !== "identity"),
            "compression_not_negotiated",
          );
        if (mode.policy === "normal") {
          assert.ok(fixture.some((r) => r.resource === "app.js"));
          assert.ok(fixture.some((r) => r.resource === "audio.wav"));
        } else {
          assert.ok(
            !fixture.some((r) => ["app.js", "audio.wav", "image.svg"].includes(r.resource)),
          );
          assert.ok(files.items.some((r) => r.resource === "script" && r.outcome === "blocked"));
          assert.ok(files.items.some((r) => r.resource === "media" && r.outcome === "blocked"));
          assert.ok(files.items.some((r) => r.resource === "image" && r.outcome === "placeholder"));
        }
        if (options.cache) {
          assert.equal(files.droppedEvents, 0);
          assert.equal(files.droppedBefore, 0);
          for (const [resource, kind] of [
            ["index.html", "document"],
            ["data.json", "fetch"],
          ]) {
            const wire = fixture.find((r) => r.resource === resource);
            const observed = files.items.find(
              (r) => r.resource === kind && r.url.endsWith("/" + resource),
            );
            assert.equal(observed?.contentEncoding, wire.encoding, "actual_encoding_mismatch");
          }
        }
        report.samples.push({
          trial,
          ...mode,
          durationMs: performance.now() - start,
          verified: {
            html: true,
            json: true,
            scriptLoaded: content.script,
            mainTextSha256: content.textSha256,
          },
          fixture: {
            requests: fixture.length,
            bodyBytes: fixture.reduce((n, r) => n + r.bodyBytes, 0),
            encodedBodyBytes: fixture.reduce((n, r) => n + r.encodedBodyBytes, 0),
            responses: fixture,
          },
          browser: {
            total: files.total,
            matched: files.matched,
            transferBytes: files.knownTransferBytes,
            unknownTransfers: files.unknownTransfers,
            totals: files.totals,
            droppedBefore: files.droppedBefore,
            droppedEvents: files.droppedEvents,
            truncated: files.truncated,
            wait: files.wait,
            items: files.items.map(
              ({ resource, outcome, transferBytes, bodyBytes, contentEncoding }) => ({
                resource,
                outcome,
                transferBytes,
                bodyBytes,
                ...(contentEncoding ? { contentEncoding } : {}),
              }),
            ),
          },
        });
        if (options.cache && mode.policy === "minimal-ssr") {
          for (const [resource, body] of [
            ["index.html", html],
            ["data.json", json],
          ]) {
            const url = originURL + "/public/" + resource;
            for (const expected of ["miss", "hit"]) {
              report.stage = "repeat-" + expected;
              const count = harness.forwarded,
                startRead = performance.now();
              const { fetch: result } = await command({
                type: "session.fetch",
                sessionId: session.id,
                input: { url, cache: "public" },
              });
              assert.equal(result.status, 200);
              assert.equal(result.cacheStatus, expected);
              assert.equal(digest(result.body), digest(body));
              assert.equal(harness.forwarded - count, expected === "miss" ? 1 : 0);
              const bytes = requests.at(-1).encodedBodyBytes;
              assert.equal(result.encodedBytes, expected === "miss" ? bytes : 0);
              if (expected === "hit") assert.equal(result.savedBytes, bytes);
              report.publicReads.push({
                trial,
                resource,
                result: expected,
                proxyRequests: harness.forwarded - count,
                encoding: result.contentEncoding,
                encodedBodyBytes: result.encodedBytes,
                avoidedBodyBytes: result.savedBytes ?? 0,
                verified: true,
                elapsedMs: performance.now() - startRead,
              });
            }
          }
          report.cacheStats = (await command({ type: "cache.stats" })).cacheStats;
          assert.equal(report.cacheStats.hits, trial * 2);
          assert.equal(report.cacheStats.requests, trial * 4);
          assert.equal(report.cacheStats.hitRate, 0.5);
        }
      } finally {
        await command({ type: "session.stop", sessionId: session.id });
        sessions.delete(session.id);
      }
    }
  }
} catch (error) {
  report.failures++;
  report.failureStage = error.stage ?? report.stage;
  report.error = /^[a-zA-Z_0-9]+$/.test(error.code ?? "")
    ? error.code
    : error.name === "AssertionError"
      ? "verification_failed"
      : "setup_or_request_failed";
} finally {
  await harness.cleanup();
}

delete report.stage;
console.log(JSON.stringify(report, null, 2));
process.exitCode = report.failures ? 1 : 0;
