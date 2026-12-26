import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { performance } from "node:perf_hooks";

// These functions also run in a browser. Keep them independent of Node state
// so the external client and the mediated API execute the same JavaScript.
export function readBySelector() {
  const nodes = document.querySelectorAll(".row");
  return {
    count: nodes.length,
    rows: Array.from({ length: 100 }, (_, i) => {
      const node = nodes[i];
      return [node.textContent.trim(), node.querySelector("a").href];
    }),
  };
}
export function readByClass() {
  const nodes = document.getElementsByClassName("row");
  return {
    count: nodes.length,
    rows: Array.from({ length: 100 }, (_, i) => {
      const node = nodes[i];
      return [node.textContent.trim(), node.querySelector("a").href];
    }),
  };
}

export const rowText = (i) =>
  `Useful row ${String(i).padStart(5, "0")}: synthetic research evidence ${i}.`;

export const nextList = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Local catalog</title>
<button id="next" type="button">Next results</button><main></main>
<script>
let page = 0;
function show() {
  const list = document.querySelector("main"), rows = [];
  for (let i = 0; i < 150; i++) {
    const row = document.createElement("div");
    row.className = "row";
    const link = document.createElement("a");
    link.href = "/item/" + page + "/" + i;
    link.textContent = "List " + page + " public record " + i;
    row.append(link);
    rows.push(row);
  }
  list.replaceChildren(...rows);
}
document.querySelector("#next").onclick = () => { page++; show(); };
show();
</script></html>`;

export const controls = `<!doctype html><html lang="en"><meta charset="utf-8">
<title>Aperture controls</title><main></main><output></output><script>
let revision = 0;
function refresh() {
  revision++;
  const list = document.querySelector("main");
  list.replaceChildren();
  for (let i=0; i<400; i++) {
    const button = document.createElement("button");
    button.textContent = "Choice " + revision + " / " + i;
    button.onclick = () => {
      document.querySelector("output").textContent = "Selected " + button.textContent;
      refresh();
    };
    list.append(button);
  }
}
refresh();
</script></html>`;

export async function refreshControls(v, command, origin) {
  // The form and control list can share a page. This leaves one session
  // available under the default cap for the optional external client.
  const sessionId = v.sessions[0];
  const observe = async (revision, previous) => {
    const { observation } = await command(v, {
      type: "session.observe",
      sessionId,
      interactiveOnly: true,
      maxElements: 450,
    });
    assert.equal(observation.title, "Aperture controls");
    if (previous) assert.ok(observation.text.includes(`Selected Choice ${revision - 1} / 0`));
    assert.equal(observation.elements.length, 400);
    const refs = new Set();
    observation.elements.forEach((item, i) => {
      assert.equal(item.name, `Choice ${revision} / ${i}`);
      assert.ok(item.ref && !previous?.refs.has(item.ref));
      refs.add(item.ref);
    });
    assert.equal(refs.size, 400);
    return { first: observation.elements[0].ref, refs };
  };
  await command(v, {
    type: "session.act",
    sessionId,
    action: { type: "navigate", url: origin + "/controls" },
  });
  const initial = await observe(1);
  const start = performance.now();
  await command(v, {
    type: "session.act",
    sessionId,
    action: { type: "click", ref: initial.first },
  });
  const clicked = performance.now();
  await observe(2, initial);
  const end = performance.now();
  return {
    workload: "replaceControls",
    durationMs: end - start,
    phasesMs: { click: clicked - start, observeAndCheck: end - clicked },
    verified: { controls: 400, clicks: 1, replacement: true },
  };
}

// The disposable service issues an admin token. External control invalidates
// the mediated lease, so close this session with the private service itself.
export async function attachReader(v, request, origin) {
  const puppeteer = (await import("puppeteer-core")).default;
  const sessionId = v.sessions.at(-1);
  const response = await request(v, "/api/command", {
    type: "session.attach",
    sessionId,
    requestId: randomUUID(),
    omitState: true,
  });
  const { attachment } = response.data;
  assert.equal(attachment.sessionId, sessionId);
  v.externalSession = v.sessions.pop();
  v.leases.delete(sessionId);
  assert.equal(new URL(attachment.httpUrl).origin, v.endpoint);
  v.connection = await puppeteer.connect({
    browserURL: attachment.httpUrl,
    defaultViewport: null,
    protocolTimeout: 30_000,
  });
  v.page = (await v.connection.pages()).find((page) => page.url() === origin + "/rows");
  assert.ok(v.page);
}

export async function detachReader(v, request) {
  try {
    await request(v, "/api/command", {
      type: "session.detach",
      sessionId: v.externalSession,
      omitState: true,
    });
  } finally {
    await v.connection?.disconnect();
  }
}

export async function readRows(v, method, command, origin) {
  const next = method === "nextResults";
  const sessionId = v.sessions[next ? 0 : 1];
  const url = origin + (next ? "/next" : "/rows");
  const navigate = () =>
    command(v, { type: "session.act", sessionId, action: { type: "navigate", url } });
  const live = async () => {
    const { rows, collection } = await command(v, {
      type: "session.rows",
      sessionId,
      input: { selector: ".row", limit: 100 },
    });
    assert.ok(!collection && rows.pageId && rows.capturedAt);
    assert.equal(rows.generation, v.leases.get(sessionId).generation);
    assert.equal(rows.sourceUrl, url);
    assert.equal(rows.scanned, 100);
    assert.equal(rows.nextOffset, 100);
    assert.equal(rows.omittedByReadLimit, false);
    return {
      count: rows.matched,
      rows: rows.items.map((row) => {
        assert.ok(!row.truncated);
        return [row.text, row.href];
      }),
    };
  };
  const verify = (result, page) => {
    assert.equal(result.count, next ? 150 : 30000);
    assert.equal(result.rows.length, 100);
    for (let i = 0; i < 100; i++) {
      assert.equal(result.rows[i][0], next ? `List ${page} public record ${i}` : rowText(i));
      assert.equal(result.rows[i][1], origin + (next ? `/item/${page}/${i}` : "/detail/" + i));
    }
  };
  if (next) {
    // Share the form session, leaving the large document ready for its own reads.
    await navigate();
    verify(await live(), 0);
  }
  const read = method.endsWith("ByClass") ? readByClass : readBySelector;
  const start = performance.now();
  if (next) {
    await command(v, {
      type: "session.act",
      sessionId,
      action: { type: "click", selector: "#next" },
    });
  } else if (method === "navigateRows") {
    await navigate();
  }
  const actionEnd = performance.now();
  let result;
  if (next || method === "liveRows" || method === "navigateRows") {
    result = await live();
  } else if (method.startsWith("external")) {
    result = await v.page.evaluate(read);
  } else {
    const { evaluation, operationId } = await command(v, {
      type: "session.evaluate",
      sessionId,
      requestId: randomUUID(),
      expression: `(${read.toString()})()`,
    });
    assert.ok(
      operationId && !evaluation.truncated && evaluation.scopeVerification !== "unverified",
    );
    assert.equal(evaluation.type, "json");
    result = evaluation.value;
  }
  verify(result, 1);
  const end = performance.now();
  return {
    workload: method,
    durationMs: end - start,
    phasesMs:
      next || method === "navigateRows" ? { action: actionEnd - start, read: end - actionEnd } : {},
    verified: { rows: 100, sourceRows: result.count, exactTextAndLinks: true },
  };
}
