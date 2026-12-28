import assert from "node:assert/strict";
import test from "node:test";
import { parseTaskJSON } from "./task-json.ts";

const duplicateKeyError = {
  name: "SyntaxError",
  message: "Configuration JSON contains a duplicate object key. Remove the repeated key.",
};

test("advanced Task JSON rejects ambiguous archive consent", () => {
  for (const json of [
    '{"capture":null,"capture":{"enabled":true}}',
    '{"capture":{"enabled":false,"enabled":true}}',
    String.raw`{"capture":{"enabled":false,"\u0065nabled":true}}`,
    String.raw`{"capture":null,"captur\u0065":{"enabled":true}}`,
  ]) {
    assert.throws(() => parseTaskJSON(json), duplicateKeyError);
  }
});

test("advanced Task JSON detects duplicate decoded names within nested objects", () => {
  for (const json of [
    '{"parameters":[[{"private-name":"private-value","private-name":null}]]}',
    String.raw`[{"😃":1,"\uD83D\uDE03":2}]`,
    String.raw`{"a\"\\/":1,"a\u0022\u005c\/":2}`,
    String.raw`{"__proto__":1,"\u005f_proto__":2}`,
  ]) {
    assert.throws(() => parseTaskJSON(json), duplicateKeyError);
  }
});

test("advanced Task JSON accepts the same name in separate objects and ignores string contents", () => {
  const json = String.raw`{
    "capture": { "enabled": true },
    "parameters": [{ "enabled": 1e-2 }, [{ "\u0065nabled": null }]],
    "note": "\\\" {\"enabled\":true,\"enabled\":false} ]",
    "Enabled": false
  }`;
  assert.deepEqual(parseTaskJSON(json), JSON.parse(json));
});

test("malformed advanced Task JSON gets a generic syntax error without input text", () => {
  for (const json of [
    '{"capture":null,"capture":true,}',
    '{"private-name":private-value}',
    String.raw`{"private\q":"private-value"}`,
    '{"name":"unterminated private-value',
  ]) {
    assert.throws(() => parseTaskJSON(json), {
      name: "SyntaxError",
      message: "Invalid configuration JSON.",
    });
  }
});
