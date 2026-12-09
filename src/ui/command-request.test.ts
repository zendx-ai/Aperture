import assert from "node:assert/strict";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { once } from "node:events";
import { test } from "node:test";
import { createCommandSender } from "./command-request.ts";
import { requestJson } from "./request.ts";

async function service(
  respond: (request: IncomingMessage, response: ServerResponse) => Promise<void>,
) {
  const server = createServer((request, response) => void respond(request, response));
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Missing test server address.");
  return {
    url: `http://127.0.0.1:${address.port}/api/command`,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

async function requestId(request: IncomingMessage) {
  let body = "";
  for await (const chunk of request) body += chunk;
  const command = JSON.parse(body);
  assert.equal(typeof command.requestId, "string");
  return String(command.requestId);
}

test("a definite invalid_action response lets an identical action dispatch again", async () => {
  const ids: string[] = [];
  const api = await service(async (request, response) => {
    ids.push(await requestId(request));
    response.writeHead(400, { "Content-Type": "application/json" });
    response.end(
      JSON.stringify({ error: { code: "invalid_action", message: "Choose a target." } }),
    );
  });
  try {
    const send = createCommandSender(api.url);
    const action = {
      type: "proposal.create",
      sessionId: "session",
      title: "Click target",
      action: { type: "click", selector: "#missing" },
      verification: {},
    } as const;
    await assert.rejects(send(action), /Choose a target/);
    await assert.rejects(send(action), /Choose a target/);
    assert.notEqual(ids[0], ids[1]);
  } finally {
    await api.close();
  }
});

test("a lost response and an in-progress replay preserve the original intent", async () => {
  const ids: string[] = [];
  const api = await service(async (request, response) => {
    ids.push(await requestId(request));
    if (ids.length === 1) {
      response.destroy();
    } else if (ids.length === 2) {
      response.writeHead(409, { "Content-Type": "application/json" });
      response.end(JSON.stringify({ error: { code: "request_in_progress", message: "Running" } }));
    } else {
      response.writeHead(200, { "Content-Type": "application/json" });
      response.end("{}");
    }
  });
  try {
    const send = createCommandSender(api.url);
    const command = { type: "run.start", taskId: "task" } as const;
    await assert.rejects(send(command));
    await assert.rejects(send(command), /Still working/);
    await send(command);
    await send(command);
    assert.equal(ids[0], ids[1]);
    assert.equal(ids[1], ids[2]);
    assert.notEqual(ids[2], ids[3]);
  } finally {
    await api.close();
  }
});

test("a stalled HTTP request times out with actionable unknown-outcome guidance", async () => {
  const api = await service(async (request) => {
    for await (const _chunk of request) {
      /* Drain the request without sending a response. */
    }
  });
  try {
    await assert.rejects(
      requestJson(
        api.url.replace("/api/command", "/api/state"),
        { signal: AbortSignal.timeout(250) },
        { timeoutMs: 20 },
      ),
      /timed out.*outcome is unknown.*Check Activity/i,
    );
  } finally {
    await api.close();
  }
});

test("a slow command stays connected and reports Still working until it settles", async () => {
  const ids: string[] = [];
  let slow = 0;
  let disconnected = false;
  const api = await service(async (request, response) => {
    ids.push(await requestId(request));
    response.on("close", () => {
      if (!response.writableEnded) disconnected = true;
    });
    await new Promise((resolve) => setTimeout(resolve, 100));
    response.writeHead(200, { "Content-Type": "application/json" });
    response.end(JSON.stringify({ outcome: "finished" }));
  });
  try {
    const send = createCommandSender(api.url, {
      stillWorkingMs: 20,
      onStillWorking: () => {
        slow++;
      },
    });
    const command = {
      type: "session.act",
      sessionId: "session",
      action: { type: "click", selector: "#target" },
    } as const;
    assert.deepEqual(await send(command), { outcome: "finished" });
    assert.equal(slow, 1);
    assert.equal(disconnected, false);
    await send(command);
    assert.notEqual(ids[0], ids[1]);
  } finally {
    await api.close();
  }
});

test("a command ignores a client cancellation signal", async () => {
  const api = await service(async (_request, response) => {
    await new Promise((resolve) => setTimeout(resolve, 50));
    response.writeHead(200, { "Content-Type": "application/json" });
    response.end("{}");
  });
  try {
    assert.deepEqual(
      await requestJson(
        api.url,
        { method: "POST", body: "{}", signal: AbortSignal.timeout(10) },
        { timeoutMs: 10 },
      ),
      {},
    );
  } finally {
    await api.close();
  }
});
