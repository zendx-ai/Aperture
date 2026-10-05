import { spawn, execFile as rawExec } from "node:child_process";
import { promisify } from "node:util";
import { createServer } from "node:http";
import {
  readFile,
  writeFile,
  mkdtemp,
  chmod,
  rm,
  mkdir,
} from "node:fs/promises";
import { join, dirname, resolve } from "node:path";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";
import { createInterface } from "node:readline";
import { createHash } from "node:crypto";
const exec = promisify(rawExec);
const root = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const options = { repeat: 1, browserArgs: [] };
for (let i = 0; i < args.length; i++) {
  const key = args[i];
  const value = args[++i];
  if (!key.startsWith("--") || value === undefined)
    throw new Error("Every option requires a value: " + key);
  if (key === "--browser-arg") options.browserArgs.push(value);
  else options[key.slice(2)] = value;
}
const label = options.label || "rendering-contract";
if (!options.endpoint && !options.executable)
  throw new Error("Use --endpoint http://127.0.0.1:PORT or --executable PATH");
if (options.endpoint && Number(options.repeat) !== 1)
  throw new Error("--repeat requires --executable, so the driver owns restart");
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const sha = (buffer) => createHash("sha256").update(buffer).digest("hex");
const harnessDir = await mkdtemp(join(tmpdir(), "aperture-render-harness-"));
await chmod(harnessDir, 0o700);
const outputDir = resolve(
  options["output-dir"] || join(tmpdir(), "aperture-rendering-results"),
);
await mkdir(outputDir, { recursive: true, mode: 0o700 });
function reportPath() {
  return resolve(
    options.output || join(outputDir, (options.label || "latest") + ".json"),
  );
}
async function readPrior(path) {
  const previous = JSON.parse(await readFile(path, "utf8"));
  return previous.runs ? previous.runs[0] : previous;
}
const fixtureSource = await readFile(join(root, "fixture.js"), "utf8");
const fixture = createServer((req, res) => {
  if (req.url === "/fixture.js") {
    res.setHeader("Content-Type", "application/javascript");
    res.end(fixtureSource);
    return;
  }
  if (req.url === "/worker.js") {
    res.setHeader("Content-Type", "application/javascript");
    res.end(
      "importScripts('/fixture.js');onmessage=async()=>{try{postMessage({result:await runRenderingContract({offscreen:true})})}catch(error){postMessage({error:String(error.stack||error)})}};",
    );
    return;
  }
  res.setHeader("Content-Type", "text/html");
  res.end(
    '<!doctype html><meta charset="utf-8"><title>Owned rendering contract fixture</title><script src="/fixture.js"></script><body>Controlled rendering contracts</body>',
  );
});
await new Promise((resolve, reject) => {
  fixture.once("error", reject);
  fixture.listen(
    Number(options["fixture-port"] || 0),
    options["fixture-bind"] || "127.0.0.1",
    resolve,
  );
});
const origin = `http://${options["fixture-host"] || "127.0.0.1"}:${fixture.address().port}`;
await exec("go", [
  "build",
  "-o",
  join(harnessDir, "decode-png"),
  join(root, "decode-png.go"),
]);
const decoder = spawn(join(harnessDir, "decode-png"), [], {
  stdio: ["pipe", "pipe", "inherit"],
});
const decodeReplies = [];
createInterface({ input: decoder.stdout }).on("line", (line) =>
  decodeReplies.shift()?.(JSON.parse(line)),
);
const decodePNG = async (url) => {
  const encoded = url.split(",")[1];
  const reply = new Promise((resolve) => decodeReplies.push(resolve));
  decoder.stdin.write(encoded + "\n");
  const value = await reply;
  if (value.error) throw new Error(value.error);
  return { ...value, pixels: Buffer.from(value.pixels, "base64") };
};

async function comparePNGs(
  drawing,
  pixels,
  prefix,
  readAPI,
  includeDifferences = true,
) {
  const checks = [];
  for (const [api, data] of Object.entries(drawing.png)) {
    const decoded = await decodePNG(data);
    const check = {
      name: `${prefix}.external-png-${api}-matches-${readAPI}`,
      ok:
        decoded.width === drawing.width &&
        decoded.height === drawing.height &&
        decoded.pixels.equals(pixels),
    };
    if (includeDifferences)
      check.differentBytes = decoded.pixels.reduce(
        (n, v, i) => n + (v !== pixels[i]),
        0,
      );
    checks.push(check);
  }
  return checks;
}

const events = [];
async function connect(raw, endpoint, observe) {
  const url = new URL(raw);
  url.host = new URL(endpoint).host;
  const ws = new WebSocket(url);
  const pending = new Map();
  let next = 0;
  ws.addEventListener("message", (event) => {
    const message = JSON.parse(String(event.data));
    if (message.method) observe?.(message);
    if (message.method === "Inspector.targetCrashed") {
      for (const item of pending.values()) {
        clearTimeout(item.timer);
        item.reject(new Error("Browser renderer crashed"));
      }
      pending.clear();
    }
    const item = pending.get(message.id);
    if (!item) return;
    pending.delete(message.id);
    clearTimeout(item.timer);
    message.error
      ? item.reject(new Error(JSON.stringify(message.error)))
      : item.resolve(message.result);
  });
  await new Promise((resolve, reject) => {
    ws.addEventListener("open", resolve, { once: true });
    ws.addEventListener("error", reject, { once: true });
  });
  return {
    send(method, params = {}) {
      return new Promise((resolve, reject) => {
        const id = ++next;
        const timer = setTimeout(() => {
          pending.delete(id);
          reject(new Error("CDP timeout: " + method));
        }, 60000);
        pending.set(id, { resolve, reject, timer });
        ws.send(JSON.stringify({ id, method, params }));
      });
    },
    close() {
      ws.close();
    },
  };
}
const privateDir = options.profile
  ? resolve(options.profile)
  : await mkdtemp(join(tmpdir(), "aperture-render-contract-"));
await mkdir(privateDir, { recursive: true });
await chmod(privateDir, 0o700);
async function launch() {
  if (options.endpoint) return { endpoint: options.endpoint };
  const process = spawn(
    options.executable,
    [
      ...(options.headed === "true" ? [] : ["--headless=new"]),
      "--remote-debugging-port=0",
      "--user-data-dir=" + privateDir,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-background-networking",
      ...options.browserArgs,
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "pipe"] },
  );
  let errors = "";
  process.stderr.on("data", (data) => {
    errors = (errors + data.toString()).slice(-8000);
  });
  const activePort = join(privateDir, "DevToolsActivePort");
  let port;
  for (let attempt = 0; attempt < 160; attempt++) {
    if (process.exitCode !== null) throw new Error("Browser exited: " + errors);
    try {
      port = Number((await readFile(activePort, "utf8")).split("\n")[0]);
      if (
        port &&
        (
          await fetch(`http://127.0.0.1:${port}/json/version`, {
            signal: AbortSignal.timeout(500),
          })
        ).ok
      )
        return { endpoint: `http://127.0.0.1:${port}`, process };
    } catch {}
    await delay(100);
  }
  process.kill("SIGTERM");
  throw new Error("Browser did not start: " + errors);
}
async function stop(launch, browser) {
  if (!launch.process) return;
  await browser?.send("Browser.close").catch(() => {});
  for (
    let attempt = 0;
    attempt < 40 && launch.process.exitCode === null;
    attempt++
  )
    await delay(100);
  if (launch.process.exitCode === null) launch.process.kill("SIGKILL");
  await rm(join(privateDir, "DevToolsActivePort"), { force: true });
}
async function runOne(index) {
  const launched = await launch();
  let browser, page, target;
  try {
    const version = await (
      await fetch(launched.endpoint + "/json/version")
    ).json();
    browser = await connect(version.webSocketDebuggerUrl, launched.endpoint);
    target = await browser.send("Target.createTarget", { url: "about:blank" });
    const targetList = await (
      await fetch(launched.endpoint + "/json/list")
    ).json();
    page = await connect(
      targetList.find((x) => x.id === target.targetId).webSocketDebuggerUrl,
      launched.endpoint,
      (message) => {
        if (
          message.method === "Runtime.consoleAPICalled" &&
          message.params.args?.[0]?.value === "[aperture-render-contract]"
        )
          events.push({
            index,
            stage: message.params.args.map((arg) => arg.value),
          });
        if (message.method === "Inspector.targetCrashed")
          events.push({ index, crashed: true });
      },
    );
    await page.send("Runtime.enable");
    await page.send("Inspector.enable");
    await page.send("Page.navigate", { url: origin + "/fixture" });
    for (let attempt = 0; attempt < 100; attempt++) {
      const value = await page.send("Runtime.evaluate", {
        expression: "typeof runRenderingContract",
        returnByValue: true,
      });
      if (value.result?.value === "function") break;
      await delay(50);
    }
    const evaluated = await page
      .send("Runtime.evaluate", {
        expression: `(async()=>{
      globalThis.contractRealm='main';const main=await runRenderingContract();
      globalThis.contractRealm='offscreen';const offscreen=await runRenderingContract({offscreen:true});
      globalThis.contractRealm='iframe-load';const iframe=document.createElement('iframe'); iframe.src='/iframe'; await new Promise((resolve,reject)=>{iframe.onload=resolve;iframe.onerror=reject;document.body.append(iframe)});
      globalThis.contractRealm='iframe-run';const child=await iframe.contentWindow.runRenderingContract(); iframe.remove();
      globalThis.contractRealm='worker';const workerResult=await new Promise((resolve,reject)=>{const worker=new Worker('/worker.js');const timeout=setTimeout(()=>{worker.terminate();reject(new Error('worker timeout'))},20000);worker.onerror=reject;worker.onmessage=event=>{clearTimeout(timeout);worker.terminate();event.data.error?reject(new Error(event.data.error)):resolve(event.data.result)};worker.postMessage({})});
      return {main,offscreen,iframe:child,worker:workerResult};
    })()`,
        returnByValue: true,
        awaitPromise: true,
      })
      .catch(async (error) => {
        if (events.some((event) => event.index === index && event.crashed))
          throw error;
        const stage = await page
          .send("Runtime.evaluate", {
            expression:
              'JSON.stringify({realm:globalThis.contractRealm,stage:globalThis.contractStage,frame:document.querySelector(\"iframe\")?.contentWindow?.contractStage})',
            returnByValue: true,
          })
          .catch(() => ({ unavailable: true }));
        throw new Error(String(error) + " Stage: " + JSON.stringify(stage));
      });
    if (evaluated.exceptionDetails)
      throw new Error(JSON.stringify(evaluated.exceptionDetails));
    const observations = evaluated.result.value;
    const checks = [];
    const contexts = {};
    for (const [realm, value] of Object.entries(observations)) {
      checks.push(
        ...value.checks.map((check) => ({
          ...check,
          name: realm + "." + check.name,
        })),
      );
      const pixels = Buffer.from(value.canvas.pixels, "base64");
      const canvas = {
        ...value.canvas,
        pixels: undefined,
        png: undefined,
        sha256: sha(pixels),
      };
      checks.push(
        ...await comparePNGs(value.canvas, pixels, `${realm}.canvas`, "getImageData"),
      );
      const webgl = {};
      for (const [kind, gl] of Object.entries(value.webgl)) {
        if (!gl) {
          webgl[kind] = null;
          continue;
        }
        const bottomUp = Buffer.from(gl.pixels, "base64");
        const topDown = Buffer.alloc(bottomUp.length);
        for (let y = 0; y < gl.height; y++)
          bottomUp.copy(
            topDown,
            y * gl.width * 4,
            (gl.height - y - 1) * gl.width * 4,
            (gl.height - y) * gl.width * 4,
          );
        checks.push(
          ...await comparePNGs(gl, topDown, `${realm}.${kind}`, "readPixels"),
        );
        webgl[kind] = {
          ...gl,
          pixels: undefined,
          png: undefined,
          sha256: sha(bottomUp),
        };
      }
      const transformedText = {};
      for (const [name, drawing] of Object.entries(value.transformedText)) {
        const pixels = Buffer.from(drawing.pixels, "base64");
        checks.push(
          ...await comparePNGs(
            drawing,
            pixels,
            `${realm}.transformed.${name}`,
            "getImageData",
            false,
          ),
        );
        transformedText[name] = {
          ...drawing,
          pixels: undefined,
          png: undefined,
        };
      }
      contexts[realm] = { canvas, webgl, transformedText };
    }
    for (const realm of ["offscreen", "iframe", "worker"]) {
      checks.push({
        name: `parity.canvas.main-${realm}`,
        ok: contexts.main.canvas.sha256 === contexts[realm].canvas.sha256,
      });
      checks.push({
        name: `parity.metrics.main-${realm}`,
        ok:
          JSON.stringify(contexts.main.canvas.metrics) ===
          JSON.stringify(contexts[realm].canvas.metrics),
      });
      for (const kind of ["webgl", "webgl2"]) {
        checks.push({
          name: `parity.${kind}.pixels.main-${realm}`,
          ok:
            contexts.main.webgl[kind]?.sha256 ===
            contexts[realm].webgl[kind]?.sha256,
        });
        checks.push({
          name: `parity.${kind}.identity.main-${realm}`,
          ok:
            JSON.stringify(contexts.main.webgl[kind]?.identity) ===
            JSON.stringify(contexts[realm].webgl[kind]?.identity),
        });
      }
    }
    let gpu;
    try {
      gpu = (await browser.send("SystemInfo.getInfo")).gpu;
    } catch (error) {
      gpu = { unavailable: String(error) };
    }
    if (options["require-hardware"] === "true") {
      for (const kind of ["webgl", "webgl2"]) {
        const renderer =
          contexts.main.webgl[kind]?.identity.unmaskedRenderer || "";
        const actualDevices =
          gpu.devices?.map(
            (device) =>
              `${device.vendorString || ""} ${device.deviceString || ""}`,
          ) || [];
        const software = /swiftshader|llvmpipe|softpipe|software|subzero/i;
        checks.push({
          name: kind + ".hardware-renderer",
          ok:
            Boolean(renderer) &&
            !software.test(renderer) &&
            actualDevices.some(
              (device) => device.trim() && !software.test(device),
            ),
          renderer,
          actualDevices,
        });
      }
    }
    return {
      index,
      label,
      browserVersion: version.Browser,
      headed: options.headed === "true",
      origin,
      checks,
      contexts,
      gpu,
    };
  } finally {
    page?.close();
    if (target)
      await browser
        ?.send("Target.closeTarget", { targetId: target.targetId })
        .catch(() => {});
    await stop(launched, browser);
    browser?.close();
  }
}
const runs = [];
try {
  for (let i = 0; i < Number(options.repeat); i++) runs.push(await runOne(i));
  const checks = [];
  for (let i = 1; i < runs.length; i++) {
    for (const realm of Object.keys(runs[0].contexts))
      checks.push({
        name: `restart-${i}.${realm}.canvas-stable`,
        ok:
          runs[0].contexts[realm].canvas.sha256 ===
          runs[i].contexts[realm].canvas.sha256,
      });
  }
  if (options["compare-rendering"]) {
    const prior = await readPrior(options["compare-rendering"]);
    const current = runs[0];
    checks.push({
      name: "rendering-reference.same-browser-build",
      ok: prior.browserVersion === current.browserVersion,
    });
    for (const [realm, context] of Object.entries(current.contexts)) {
      for (const [name, drawing] of Object.entries(context.transformedText)) {
        const reference = prior.contexts[realm].transformedText[name];
        checks.push({
          name: `rendering-reference.${realm}.${name}.native-metrics`,
          ok:
            JSON.stringify(drawing.metrics) ===
            JSON.stringify(reference.metrics),
        });
        if (drawing.centroid && reference.centroid) {
          const centroidShift = drawing.centroid.map(
            (value, i) => value - reference.centroid[i],
          );
          const boundShift = drawing.bounds.map(
            (value, i) => value - reference.bounds[i],
          );
          // Native raster quantization may move an edge by one pixel even when
          // the intended geometric shift is below one quarter bitmap pixel.
          checks.push({
            name: `rendering-reference.${realm}.${name}.bounded-raster-displacement`,
            ok:
              boundShift.every((value) => Math.abs(value) <= 1) &&
              centroidShift.every((value) => Math.abs(value) <= 0.6),
            centroidShift,
            boundShift,
          });
        } else {
          checks.push({
            name: `rendering-reference.${realm}.${name}.empty-transform-stays-empty`,
            ok:
              drawing.mass === 0 &&
              reference.mass === 0 &&
              drawing.hash === reference.hash,
          });
        }
      }
    }
  }
  if (options["different-from"]) {
    const prior = await readPrior(options["different-from"]);
    checks.push({
      name: "different-seed.same-fixture-origin",
      ok: prior.origin === runs[0].origin,
    });
    checks.push({
      name: "different-seed.metrics-stay-exact",
      ok:
        JSON.stringify(prior.contexts.main.canvas.metrics) ===
        JSON.stringify(runs[0].contexts.main.canvas.metrics),
    });
    checks.push({
      name: "different-seed.text-canvas-changes",
      ok:
        prior.contexts.main.canvas.sha256 !==
        runs[0].contexts.main.canvas.sha256,
    });
    for (const kind of ["webgl", "webgl2"])
      checks.push({
        name: "different-seed." + kind + ".stays-native",
        ok:
          JSON.stringify(prior.contexts.main.webgl[kind]) ===
          JSON.stringify(runs[0].contexts.main.webgl[kind]),
      });
  }
  const failures = [
    ...checks,
    ...runs.flatMap((run) =>
      run.checks.map((check) => ({ ...check, run: run.index })),
    ),
  ].filter((check) => !check.ok);
  const report = {
    label,
    pass: failures.length === 0,
    checks,
    failures,
    runs,
    events,
  };
  const output = reportPath();
  await writeFile(output, JSON.stringify(report, null, 2));
  console.log(
    JSON.stringify({
      output,
      pass: report.pass,
      runCount: runs.length,
      checkCount:
        checks.length + runs.reduce((n, run) => n + run.checks.length, 0),
      failures,
      main: runs.map((run) => ({
        canvas: run.contexts.main.canvas.sha256,
        webgl: Object.fromEntries(
          Object.entries(run.contexts.main.webgl).map(([key, gl]) => [
            key,
            {
              renderer: gl?.identity.unmaskedRenderer,
              hash: gl?.sha256,
              floatRead: gl?.floatRead,
            },
          ]),
        ),
      })),
    }),
  );
  if (failures.length) process.exitCode = 1;
} catch (error) {
  const report = {
    label,
    pass: false,
    error: String(error.stack || error),
    runs,
    events,
  };
  const output = reportPath();
  await writeFile(output, JSON.stringify(report, null, 2));
  console.error(JSON.stringify({ output, ...report }));
  process.exitCode = 1;
} finally {
  decoder.stdin.end();
  fixture.close();
  if (!options.profile) await rm(privateDir, { recursive: true, force: true });
  await rm(harnessDir, { recursive: true, force: true });
}
