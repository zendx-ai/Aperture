// The worklet only forwards microphone samples. Its output stays silent.
declare class AudioWorkletProcessor {
  readonly port: MessagePort;
}
declare function registerProcessor(name: string, processor: typeof AudioWorkletProcessor): void;
class VoiceMeter extends AudioWorkletProcessor {
  private block = new Float32Array(1024);
  private used = 0;
  process(inputs: Float32Array[][]) {
    const input = inputs[0]?.[0];
    if (!input) return true;
    for (const sample of input) {
      this.block[this.used++] = sample;
      if (this.used === this.block.length) {
        this.port.postMessage(this.block, [this.block.buffer]);
        this.used = 0;
        this.block = new Float32Array(1024);
      }
    }
    return true;
  }
}
registerProcessor("aperture-microphone", VoiceMeter);
