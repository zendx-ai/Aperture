import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer } from "node:http";
import { test } from "node:test";
import { readLoadedPages, type ResourcePage } from "./paged-command.ts";
import { requestJson } from "./request.ts";

test("loaded resources refresh every page with requests bounded to 500 rows", async () => {
  const rows = Array.from({ length: 1200 }, (_, index) => ({
    id: `row-${index}`,
    status: index === 150 ? "uncertain" : "succeeded",
  }));
  const limits: number[] = [];
  const server = createServer(async (request, response) => {
    let body = "";
    for await (const chunk of request) body += chunk;
    const command = JSON.parse(body);
    const offset = Number(command.input.cursor ?? 0);
    const limit = command.input.limit;
    limits.push(limit);
    response.setHeader("Content-Type", "application/json");
    response.end(
      JSON.stringify({
        items: rows.slice(offset, offset + limit),
        nextCursor: offset + limit < rows.length ? String(offset + limit) : "",
      }),
    );
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Missing server address.");
  const url = `http://127.0.0.1:${address.port}/api/command`;
  const read = (input: { cursor?: string; limit: number }, signal: AbortSignal) =>
    requestJson<ResourcePage<(typeof rows)[number]>>(
      url,
      { method: "POST", body: JSON.stringify({ type: "operation.list", input }), signal },
      { kind: "read" },
    );
  try {
    const signal = new AbortController().signal;
    const initial = await readLoadedPages(read, 1100, signal);
    assert.equal(initial.items.length, 1100);
    assert.equal(initial.items[150].status, "uncertain");
    rows[150].status = "succeeded";
    const refreshed = await readLoadedPages(read, initial.items.length, signal);
    assert.equal(refreshed.items[150].status, "succeeded");
    assert.equal(new Set(refreshed.items.map((item) => item.id)).size, 1100);
    assert.equal(refreshed.nextCursor, "1100");
    assert.deepEqual(limits, [500, 500, 100, 500, 500, 100]);
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
