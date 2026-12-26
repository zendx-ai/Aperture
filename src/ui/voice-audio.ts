// Convert device-rate microphone samples to the single format accepted by
// the local service. Average each source interval before reducing the rate.
export function voiceWav(chunks: Float32Array[], rate: number) {
  const size = chunks.reduce((n, c) => n + c.length, 0);
  if (!size || !Number.isFinite(rate) || rate < 16000 || size > rate * 20)
    throw new Error("Record one command of up to 20 seconds.");
  const samples = new Float32Array(size);
  let start = 0;
  for (const chunk of chunks) {
    samples.set(chunk, start);
    start += chunk.length;
  }
  const n = Math.floor((size * 16000) / rate);
  if (!n) throw new Error("No audio captured. Try speaking closer to the microphone.");
  const wav = new ArrayBuffer(44 + n * 2);
  const fields = new DataView(wav);
  function label(i: number, s: string) {
    for (const c of s) fields.setUint8(i++, c.charCodeAt(0));
  }
  label(0, "RIFF");
  fields.setUint32(4, wav.byteLength - 8, true);
  label(8, "WAVEfmt ");
  fields.setUint32(16, 16, true);
  fields.setUint16(20, 1, true);
  fields.setUint16(22, 1, true);
  fields.setUint32(24, 16000, true);
  fields.setUint32(28, 32000, true);
  fields.setUint16(32, 2, true);
  fields.setUint16(34, 16, true);
  label(36, "data");
  fields.setUint32(40, n * 2, true);
  let offset = 0;
  for (let i = 0; i < n; i++) {
    const end = Math.floor(((i + 1) * rate) / 16000);
    let sum = 0;
    const count = end - offset;
    while (offset < end) sum += samples[offset++];
    const v = Math.max(-1, Math.min(1, sum / count));
    fields.setInt16(44 + i * 2, Math.round(v * (v < 0 ? 32768 : 32767)), true);
  }
  return wav;
}
