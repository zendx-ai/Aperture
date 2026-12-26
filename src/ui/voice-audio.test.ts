import test from "node:test";
import assert from "node:assert/strict";
import { voiceWav } from "./voice-audio.ts";
test("local speech emits bounded mono PCM16, including overshoot and device resampling", () => {
  const data = new DataView(
    voiceWav([new Float32Array([-2, -1, -1, 0]), new Float32Array([0, 0, 1, 1, 2])], 48000),
  );
  assert.equal(data.byteLength, 50);
  assert.equal(data.getUint32(4, true), 42);
  assert.equal(data.getUint16(22, true), 1);
  assert.equal(data.getUint32(24, true), 16000);
  assert.equal(data.getUint32(40, true), 6);
  assert.deepEqual(
    [44, 46, 48].map((i) => data.getInt16(i, true)),
    [-32768, 0, 32767],
  );
  assert.throws(() => voiceWav([], 16000));
  assert.throws(() => voiceWav([new Float32Array(320001)], 16000));
});
