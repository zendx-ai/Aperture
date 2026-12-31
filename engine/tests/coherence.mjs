#!/usr/bin/env node
// Tier-1 rendering & coherence gate for Aperture Chromium engines.
// Supports --selftest, --baseline, --executable <path>, --browser-arg=<arg>, and --persona-chromium.
import { spawn, execFile as rawExec } from "node:child_process";
import { promisify } from "node:util";
import { createServer } from "node:http";
import { mkdtemp, chmod, rm, access } from "node:fs/promises";
import { constants as fsConstants } from "node:fs";
import { join, dirname } from "node:path";
import { tmpdir, homedir } from "node:os";
import { fileURLToPath } from "node:url";
import { createInterface } from "node:readline";
import assert from "node:assert/strict";

const exec = promisify(rawExec);
const here = dirname(fileURLToPath(import.meta.url));

function parseArgs(argv) {
  const opts = {
    selftest: false,
    baseline: false,
    personaChromium: false,
    executable: "",
    browserArgs: [],
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--selftest") opts.selftest = true;
    else if (a === "--baseline") opts.baseline = true;
    else if (a === "--persona-chromium") opts.personaChromium = true;
    else if (a === "--executable") {
      if (i + 1 >= argv.length) throw new Error("--executable requires a path");
      opts.executable = argv[++i];
    } else if (a.startsWith("--executable=")) {
      opts.executable = a.slice("--executable=".length);
    } else if (a === "--browser-arg") {
      if (i + 1 >= argv.length) throw new Error("--browser-arg requires a value");
      opts.browserArgs.push(argv[++i]);
    } else if (a.startsWith("--browser-arg=")) {
      opts.browserArgs.push(a.slice("--browser-arg=".length));
    } else {
      throw new Error(`Unknown argument: ${a}`);
    }
  }
  return opts;
}

export function classifyCheck(name, ok, required, detail = "") {
  if (ok) return { name, status: "PASS", required, detail };
  return { name, status: required ? "FAIL" : "KNOWN_GAP", required, detail };
}

export function vendorFamily(label) {
  const s = String(label || "").toLowerCase();
  if (!s) return "";
  if (s.includes("apple")) return "apple";
  if (s.includes("intel")) return "intel";
  if (s.includes("nvidia") || s.includes("geforce") || s.includes("rtx") || s.includes("gtx")) return "nvidia";
  if (s.includes("amd") || s.includes("radeon") || s.includes("ati")) return "amd";
  if (s.includes("qualcomm") || s.includes("adreno")) return "qualcomm";
  if (s.includes("swiftshader") || s.includes("llvmpipe") || s.includes("softpipe") || s.includes("subzero")) return "software";
  return "";
}

export function evaluateCoherenceChecks(sample, { personaChromium = false, hostGpuExpected = true } = {}) {
  const results = [];

  // 1. measuretext-grid
  const mtOk =
    sample.measureText.width1 > 0 &&
    sample.measureText.width1 === sample.measureText.width2 &&
    sample.measureText.width1 === sample.measureText.widthAfterDraw;
  results.push(classifyCheck("measuretext-grid", mtOk, true, JSON.stringify(sample.measureText)));

  // 2. worker-vs-main-text
  const wtOk =
    sample.mainTextMetrics.width > 0 &&
    sample.mainTextMetrics.width === sample.workerTextMetrics.width &&
    sample.mainTextMetrics.actualBoundingBoxRight === sample.workerTextMetrics.actualBoundingBoxRight;
  results.push(
    classifyCheck(
      "worker-vs-main-text",
      wtOk,
      true,
      `main=${sample.mainTextMetrics.width} worker=${sample.workerTextMetrics.width}`,
    ),
  );

  // 3. worker-vs-main-pixels
  const wpOk = Boolean(sample.mainCanvasHash) && sample.mainCanvasHash === sample.workerCanvasHash;
  results.push(
    classifyCheck(
      "worker-vs-main-pixels",
      wpOk,
      true,
      `main=${sample.mainCanvasHash} worker=${sample.workerCanvasHash}`,
    ),
  );

  // 4. blank-solid-canvas-invariance
  const blankOk =
    sample.blank.transparentAllZero &&
    sample.blank.solidExactMatch &&
    sample.blank.subrectExactMatch;
  results.push(classifyCheck("blank-solid-canvas-invariance", blankOk, true, JSON.stringify(sample.blank)));

  // 5. bcr-vs-range
  const rectTol = 0.05;
  const bcrOk =
    sample.rects.element.width > 0 &&
    Math.abs(sample.rects.element.width - sample.rects.range.width) <= rectTol &&
    Math.abs(sample.rects.element.height - sample.rects.range.height) <= rectTol &&
    Math.abs(sample.rects.element.left - sample.rects.range.left) <= rectTol &&
    Math.abs(sample.rects.element.top - sample.rects.range.top) <= rectTol;
  results.push(classifyCheck("bcr-vs-range", bcrOk, true, JSON.stringify(sample.rects)));

  // 6. read-vs-export-png
  const exportOk = Boolean(sample.png.toDataURLMatches && sample.png.toBlobMatches);
  results.push(classifyCheck("read-vs-export-png", exportOk, true, JSON.stringify(sample.png)));

  // 7. webgl-webgpu-vendor-match
  const webglFam = vendorFamily(sample.gpu.webglRenderer || sample.gpu.webglVendor);
  const webgpuFam = vendorFamily(sample.gpu.webgpuVendor || sample.gpu.webgpuDescription);
  const sysFam = (sample.gpu.systemDevices || []).map(vendorFamily).filter(Boolean);
  let gpuOk = true;
  let gpuDetail = `webgl=${webglFam || "none"} webgpu=${webgpuFam || "none"} sys=${sysFam.join(",") || "none"}`;
  if (webglFam && webgpuFam && webglFam !== "software" && webgpuFam !== "software" && webglFam !== webgpuFam) {
    gpuOk = false;
  }
  if (hostGpuExpected && webglFam && webglFam !== "software" && sysFam.length > 0 && !sysFam.includes("software") && !sysFam.includes(webglFam)) {
    gpuOk = false;
  }
  results.push(classifyCheck("webgl-webgpu-vendor-match", gpuOk, true, gpuDetail));

  // 8. ua-ch-platform-parity
  const uaMajorMatch = String(sample.identity.userAgent || "").match(/Chrome\/(\d+)\./);
  const uaMajor = uaMajorMatch ? Number(uaMajorMatch[1]) : 0;
  const chBrand = (sample.identity.brands || []).find((b) => /Chromium|Google Chrome/i.test(b.brand));
  const chMajor = chBrand ? Number(String(chBrand.version).split(".")[0]) : uaMajor;
  const uaOS = /Windows/i.test(sample.identity.userAgent)
    ? "windows"
    : /Macintosh|Mac OS X/i.test(sample.identity.userAgent)
      ? "macos"
      : /Android/i.test(sample.identity.userAgent)
        ? "android"
        : /Linux/i.test(sample.identity.userAgent)
          ? "linux"
          : "";
  const chOS = String(sample.identity.chPlatform || "").toLowerCase();
  const normalizedChOS = chOS.includes("win")
    ? "windows"
    : chOS.includes("mac")
      ? "macos"
      : chOS.includes("android")
        ? "android"
        : chOS.includes("linux")
          ? "linux"
          : "";
  const uaChOk =
    uaMajor > 0 &&
    uaMajor === chMajor &&
    (!uaOS || !normalizedChOS || uaOS === normalizedChOS);
  results.push(
    classifyCheck(
      "ua-ch-platform-parity",
      uaChOk,
      true,
      `uaMajor=${uaMajor} chMajor=${chMajor} uaOS=${uaOS} chOS=${normalizedChOS}`,
    ),
  );

  // 9. input-coalescing
  const icOk = Boolean(sample.inputCoalescing.supported && sample.inputCoalescing.orderedAndFinalMatched);
  results.push(
    classifyCheck(
      "input-coalescing",
      icOk,
      personaChromium,
      sample.inputCoalescing.detail || (icOk ? "batch delivered" : "method unavailable"),
    ),
  );

  return results;
}

function runSelftest() {
  const good = {
    measureText: { width1: 120.5, width2: 120.5, widthAfterDraw: 120.5 },
    mainTextMetrics: { width: 120.5, actualBoundingBoxRight: 119.2 },
    workerTextMetrics: { width: 120.5, actualBoundingBoxRight: 119.2 },
    mainCanvasHash: "abc123",
    workerCanvasHash: "abc123",
    blank: { transparentAllZero: true, solidExactMatch: true, subrectExactMatch: true },
    rects: {
      element: { left: 10, top: 20, width: 100, height: 18 },
      range: { left: 10, top: 20, width: 100, height: 18 },
    },
    png: { toDataURLMatches: true, toBlobMatches: true },
    gpu: { webglVendor: "Google Inc. (AMD)", webglRenderer: "ANGLE (AMD Radeon)", webgpuVendor: "amd", systemDevices: ["AMD Radeon RX 6800 XT"] },
    identity: {
      userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
      chPlatform: "macOS",
      brands: [{ brand: "Chromium", version: "150.0.7871.186" }],
    },
    inputCoalescing: { supported: false, orderedAndFinalMatched: false, detail: "-32601" },
  };
  const baseline = evaluateCoherenceChecks(good, { personaChromium: false });
  assert.equal(baseline.length, 9);
  assert.equal(baseline.filter((c) => c.status === "FAIL").length, 0);
  assert.equal(baseline.find((c) => c.name === "input-coalescing").status, "KNOWN_GAP");

  const strict = evaluateCoherenceChecks(good, { personaChromium: true });
  assert.equal(strict.find((c) => c.name === "input-coalescing").status, "FAIL");

  const strictPass = evaluateCoherenceChecks(
    { ...good, inputCoalescing: { supported: true, orderedAndFinalMatched: true, detail: "3/3" } },
    { personaChromium: true },
  );
  assert.equal(strictPass.filter((c) => c.status !== "PASS").length, 0);

  // Negative controls must fail.
  const bad = structuredClone(good);
  bad.workerCanvasHash = "deadbeef";
  bad.blank.solidExactMatch = false;
  bad.png.toBlobMatches = false;
  bad.gpu.webgpuVendor = "nvidia";
  bad.identity.chPlatform = "Windows";
  const neg = evaluateCoherenceChecks(bad, { personaChromium: false });
  for (const name of [
    "worker-vs-main-pixels",
    "blank-solid-canvas-invariance",
    "read-vs-export-png",
    "webgl-webgpu-vendor-match",
    "ua-ch-platform-parity",
  ]) {
    assert.equal(neg.find((c) => c.name === name).status, "FAIL", `${name} negative control must fail`);
  }
  const spoofedMatched = structuredClone(good);
  spoofedMatched.gpu = { webglVendor: "Google Inc. (Intel)", webglRenderer: "ANGLE (Intel UHD)", webgpuVendor: "intel", systemDevices: ["AMD Radeon RX 6800 XT"] };
  assert.equal(
    evaluateCoherenceChecks(spoofedMatched, { personaChromium: true, hostGpuExpected: true }).find((c) => c.name === "webgl-webgpu-vendor-match").status,
    "FAIL",
    "hostGpuExpected=true must fail when webgl differs from sys",
  );
  assert.equal(
    evaluateCoherenceChecks(spoofedMatched, { personaChromium: true, hostGpuExpected: false }).find((c) => c.name === "webgl-webgpu-vendor-match").status,
    "PASS",
    "hostGpuExpected=false must pass when webgl matches webgpu",
  );
  const spoofedMismatched = structuredClone(spoofedMatched);
  spoofedMismatched.gpu.webgpuVendor = "amd";
  assert.equal(
    evaluateCoherenceChecks(spoofedMismatched, { personaChromium: true, hostGpuExpected: false }).find((c) => c.name === "webgl-webgpu-vendor-match").status,
    "FAIL",
    "hostGpuExpected=false must still fail when webgl differs from webgpu",
  );
  console.log(JSON.stringify({ mode: "selftest", pass: true, checks: 9, negativeControls: 7 }));
}

async function resolveDefaultExecutable() {
  const candidates = [
    process.env.APERTURE_TEST_CHROME,
    join(homedir(), ".cache/aperture-native-rendering/150.0.7871.186/build/export-release-intel/Chromium.app/Contents/MacOS/Chromium"),
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
  ].filter(Boolean);
  for (const p of candidates) {
    try {
      await access(p, fsConstants.X_OK);
      return p;
    } catch {}
  }
  throw new Error("No executable Chromium browser found; pass --executable <path>");
}

class CDPClient {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", resolve, { once: true });
      this.ws.addEventListener("error", reject, { once: true });
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(String(ev.data));
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(Object.assign(new Error(msg.error.message), { code: msg.error.code }));
        else resolve(msg.result);
      }
    });
  }
  async send(method, params = {}, sessionId) {
    await this.ready;
    const id = this.nextId++;
    const payload = { id, method, params };
    if (sessionId) payload.sessionId = sessionId;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify(payload));
    });
  }
  close() {
    this.ws.close();
  }
}

async function waitForDevToolsURL(proc) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("Timed out waiting for Chromium DevTools URL")), 20000);
    const onLine = (line) => {
      const m = line.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    };
    createInterface({ input: proc.stderr }).on("line", onLine);
    proc.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Chromium exited early with code ${code}`));
    });
  });
}

async function runLive(opts) {
  const executable = opts.executable || (await resolveDefaultExecutable());
  const harnessDir = await mkdtemp(join(tmpdir(), "aperture-coherence-"));
  const profileDir = await mkdtemp(join(tmpdir(), "aperture-coherence-profile-"));
  await chmod(harnessDir, 0o700);
  await chmod(profileDir, 0o700);

  const workerCode = `
    onmessage = async () => {
      const c = new OffscreenCanvas(180, 48);
      const ctx = c.getContext('2d', { willReadFrequently: true });
      ctx.font = '16px sans-serif';
      const metrics = ctx.measureText('Aperture Coherence 0123');
      ctx.fillStyle = '#112233';
      ctx.fillRect(0, 0, 180, 48);
      ctx.fillStyle = '#eef4ff';
      ctx.fillText('Aperture Coherence 0123', 8, 30);
      const data = ctx.getImageData(0, 0, 180, 48).data;
      const digest = await crypto.subtle.digest('SHA-256', data);
      const hash = Array.from(new Uint8Array(digest)).map(b => b.toString(16).padStart(2, '0')).join('');
      postMessage({
        metrics: { width: metrics.width, actualBoundingBoxRight: metrics.actualBoundingBoxRight },
        hash,
      });
    };
  `;
  const fixture = createServer((req, res) => {
    if (req.url === "/worker.js") {
      res.setHeader("Content-Type", "application/javascript");
      res.end(workerCode);
      return;
    }
    res.setHeader("Content-Type", "text/html");
    res.end(`<!doctype html><meta charset="utf-8"><body style="margin:0"><span id="probe" style="display:inline-block;font:16px sans-serif;margin:12px">Aperture Rect Probe</span></body>`);
  });
  await new Promise((resolve) => fixture.listen(0, "127.0.0.1", resolve));
  const origin = `http://127.0.0.1:${fixture.address().port}`;

  await exec("go", ["build", "-o", join(harnessDir, "decode-png"), join(here, "decode-png.go")]);
  const decoder = spawn(join(harnessDir, "decode-png"), [], { stdio: ["pipe", "pipe", "inherit"] });
  const decodeReplies = [];
  createInterface({ input: decoder.stdout }).on("line", (line) => decodeReplies.shift()?.(JSON.parse(line)));
  const decodePNG = async (dataUrl) => {
    const encoded = dataUrl.split(",")[1];
    const reply = new Promise((resolve) => decodeReplies.push(resolve));
    decoder.stdin.write(encoded + "\n");
    const out = await reply;
    if (out.error) throw new Error(out.error);
    return Buffer.from(out.pixels, "base64");
  };

  const launchArgs = [
    "--headless=new",
    "--no-first-run",
    "--no-default-browser-check",
    ...(process.platform === "darwin" ? ["--use-mock-keychain"] : []),
    `--user-data-dir=${profileDir}`,
    "--remote-debugging-port=0",
    "--remote-debugging-address=127.0.0.1",
    "--window-size=1280,720",
    ...opts.browserArgs,
    "about:blank",
  ];
  const child = spawn(executable, launchArgs, { stdio: ["ignore", "ignore", "pipe"] });
  let cdp;
  try {
    const wsUrl = await waitForDevToolsURL(child);
    cdp = new CDPClient(wsUrl);
    const version = await cdp.send("Browser.getVersion");
    const sysInfo = await cdp.send("SystemInfo.getInfo").catch(() => ({ gpu: { devices: [] } }));
    const { targetId } = await cdp.send("Target.createTarget", { url: origin });
    const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
    await cdp.send("Page.enable", {}, sessionId);
    const readyDeadline = Date.now() + 5000;
    let pageReady = false;
    while (Date.now() < readyDeadline) {
      const probe = await cdp
        .send("Runtime.evaluate", { returnByValue: true, expression: "location.origin + '|' + document.readyState" }, sessionId)
        .catch(() => null);
      if (probe?.result?.value === `${origin}|complete`) {
        pageReady = true;
        break;
      }
      await new Promise((r) => setTimeout(r, 100));
    }
    if (!pageReady) {
      throw new Error(`Timed out waiting for ${origin} to finish loading`);
    }

    const evalRes = await cdp.send(
      "Runtime.evaluate",
      {
        awaitPromise: true,
        returnByValue: true,
        expression: `(async () => {
          const hex = async (buf) => Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', buf))).map(b => b.toString(16).padStart(2, '0')).join('');
          const c = document.createElement('canvas');
          c.width = 180; c.height = 48;
          const ctx = c.getContext('2d', { willReadFrequently: true });
          ctx.font = '16px sans-serif';
          const m1 = ctx.measureText('Aperture Coherence 0123');
          const m2 = ctx.measureText('Aperture Coherence 0123');
          ctx.fillStyle = '#112233';
          ctx.fillRect(0, 0, 180, 48);
          ctx.fillStyle = '#eef4ff';
          ctx.fillText('Aperture Coherence 0123', 8, 30);
          const mAfter = ctx.measureText('Aperture Coherence 0123');
          const raw = ctx.getImageData(0, 0, 180, 48).data;
          const mainHash = await hex(raw);
          const dataUrl = c.toDataURL('image/png');
          const blob = await new Promise(r => c.toBlob(r, 'image/png'));
          const blobUrl = await new Promise(r => { const fr = new FileReader(); fr.onload = () => r(fr.result); fr.readAsDataURL(blob); });

          const workerRes = await new Promise((resolve, reject) => {
            const w = new Worker('/worker.js');
            w.onmessage = (e) => { w.terminate(); resolve(e.data); };
            w.onerror = (e) => { w.terminate(); reject(e); };
            w.postMessage('go');
          });

          const bc = document.createElement('canvas');
          bc.width = 16; bc.height = 16;
          const bctx = bc.getContext('2d', { willReadFrequently: true });
          const z = bctx.getImageData(0, 0, 16, 16).data;
          let transparentAllZero = true;
          for (let i = 0; i < z.length; i++) if (z[i] !== 0) { transparentAllZero = false; break; }
          bctx.fillStyle = '#336699';
          bctx.fillRect(0, 0, 16, 16);
          const solid = bctx.getImageData(0, 0, 16, 16).data;
          let solidExactMatch = true;
          for (let i = 0; i < solid.length; i += 4) {
            if (solid[i] !== 0x33 || solid[i+1] !== 0x66 || solid[i+2] !== 0x99 || solid[i+3] !== 0xff) { solidExactMatch = false; break; }
          }
          const sub = bctx.getImageData(4, 4, 4, 4).data;
          let subrectExactMatch = true;
          for (let i = 0; i < sub.length; i += 4) {
            if (sub[i] !== 0x33 || sub[i+1] !== 0x66 || sub[i+2] !== 0x99 || sub[i+3] !== 0xff) { subrectExactMatch = false; break; }
          }

          const el = document.getElementById('probe');
          const elRect = el.getBoundingClientRect();
          const range = document.createRange();
          range.selectNodeContents(el);
          const rRect = range.getBoundingClientRect();

          const glc = document.createElement('canvas');
          const gl = glc.getContext('webgl');
          const dbg = gl && gl.getExtension('WEBGL_debug_renderer_info');
          const webglVendor = dbg ? gl.getParameter(dbg.UNMASKED_VENDOR_WEBGL) : '';
          const webglRenderer = dbg ? gl.getParameter(dbg.UNMASKED_RENDERER_WEBGL) : '';
          let webgpuVendor = '', webgpuDescription = '';
          if (navigator.gpu && navigator.gpu.requestAdapter) {
            try {
              const adapter = await navigator.gpu.requestAdapter();
              if (adapter) {
                const info = adapter.info || (adapter.requestAdapterInfo ? await adapter.requestAdapterInfo() : {});
                webgpuVendor = info.vendor || '';
                webgpuDescription = info.description || '';
              }
            } catch {}
          }

          let chPlatform = '', brands = [];
          if (navigator.userAgentData && navigator.userAgentData.getHighEntropyValues) {
            const he = await navigator.userAgentData.getHighEntropyValues(['platform', 'fullVersionList']);
            chPlatform = he.platform || navigator.userAgentData.platform || '';
            brands = he.fullVersionList || navigator.userAgentData.brands || [];
          }

          window.__moves = [];
          window.addEventListener('mousemove', (e) => window.__moves.push({ x: e.clientX, y: e.clientY }));

          return {
            measureText: { width1: m1.width, width2: m2.width, widthAfterDraw: mAfter.width },
            mainTextMetrics: { width: m1.width, actualBoundingBoxRight: m1.actualBoundingBoxRight },
            workerTextMetrics: workerRes.metrics,
            mainCanvasHash: mainHash,
            workerCanvasHash: workerRes.hash,
            rawBase64: btoa(String.fromCharCode(...raw)),
            dataUrl,
            blobUrl,
            blank: { transparentAllZero, solidExactMatch, subrectExactMatch },
            rects: {
              element: { left: elRect.left, top: elRect.top, width: elRect.width, height: elRect.height },
              range: { left: rRect.left, top: rRect.top, width: rRect.width, height: rRect.height },
            },
            gpu: { webglVendor, webglRenderer, webgpuVendor, webgpuDescription },
            identity: { userAgent: navigator.userAgent, chPlatform, brands },
          };
        })()`,
      },
      sessionId,
    );
    if (evalRes.exceptionDetails) {
      throw new Error(evalRes.exceptionDetails.text || "fixture evaluation failed");
    }
    const pageData = evalRes.result.value;
    const rawBuf = Buffer.from(pageData.rawBase64, "base64");
    const decodedDataUrl = await decodePNG(pageData.dataUrl);
    const decodedBlob = await decodePNG(pageData.blobUrl);

    let inputCoalescing = { supported: false, orderedAndFinalMatched: false, detail: "" };
    try {
      await cdp.send(
        "Input.dispatchMouseMoveBatch",
        {
          samples: [
            { x: 20, y: 20, timestamp: Date.now() / 1000 },
            { x: 60, y: 40, timestamp: Date.now() / 1000 + 0.01 },
            { x: 100, y: 60, timestamp: Date.now() / 1000 + 0.02 },
          ],
        },
        sessionId,
      );
      await new Promise((r) => setTimeout(r, 100));
      const movesRes = await cdp.send("Runtime.evaluate", { returnByValue: true, expression: "window.__moves" }, sessionId);
      const moves = movesRes.result.value || [];
      const last = moves[moves.length - 1];
      const ok = moves.length >= 1 && last && Math.abs(last.x - 100) <= 1 && Math.abs(last.y - 60) <= 1;
      inputCoalescing = { supported: true, orderedAndFinalMatched: ok, detail: `events=${moves.length} last=${JSON.stringify(last)}` };
    } catch (err) {
      inputCoalescing = { supported: false, orderedAndFinalMatched: false, detail: `${err.code || ""} ${err.message}`.trim() };
    }

    const checks = evaluateCoherenceChecks(
      {
        ...pageData,
        png: {
          toDataURLMatches: decodedDataUrl.equals(rawBuf),
          toBlobMatches: decodedBlob.equals(rawBuf),
        },
        gpu: {
          ...pageData.gpu,
          systemDevices: (sysInfo.gpu?.devices || []).map((d) => `${d.vendorString || ""} ${d.deviceString || ""}`.trim()),
        },
        inputCoalescing,
      },
      {
        personaChromium: opts.personaChromium,
        hostGpuExpected: !opts.personaChromium || opts.browserArgs.includes("--disable-gpu-fingerprint"),
      },
    );
    const failed = checks.filter((c) => c.status === "FAIL");
    const report = {
      mode: opts.personaChromium ? "persona-chromium" : opts.baseline ? "baseline" : "executable",
      executable,
      browserVersion: version.product,
      pass: failed.length === 0,
      summary: {
        pass: checks.filter((c) => c.status === "PASS").length,
        knownGap: checks.filter((c) => c.status === "KNOWN_GAP").length,
        fail: failed.length,
      },
      checks,
    };
    console.log(JSON.stringify(report, null, 2));
    if (failed.length > 0) process.exitCode = 1;
  } finally {
    cdp?.close();
    child.kill("SIGTERM");
    decoder.stdin.end();
    fixture.close();
    await rm(profileDir, { recursive: true, force: true }).catch(() => {});
    await rm(harnessDir, { recursive: true, force: true }).catch(() => {});
  }
}

const isMain = process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1];
if (isMain) {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.selftest) {
    runSelftest();
  } else {
    await runLive(opts);
  }
}
