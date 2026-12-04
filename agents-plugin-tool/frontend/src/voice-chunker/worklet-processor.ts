// AudioWorklet processor bundled as a classic script string (worker-source:)
// and loaded through a blob: URL. It batches mono channel 0 into fixed-size
// Float32Array frames and transfers each buffer to the main thread, so the
// main thread sees ~21ms frames at 48kHz instead of one message per 128-sample
// render quantum.

// AudioWorkletGlobalScope names; the DOM lib does not declare them.
declare class AudioWorkletProcessor {
  readonly port: MessagePort;
  constructor();
}
declare function registerProcessor(name: string, processorCtor: new () => AudioWorkletProcessor): void;

const PCM_PROCESSOR_NAME = "ws-voice-pcm-processor";
const PCM_BATCH_SAMPLES = 1024;

class WsVoicePcmProcessor extends AudioWorkletProcessor {
  private batch = new Float32Array(PCM_BATCH_SAMPLES);
  private fill = 0;
  private stopped = false;

  constructor() {
    super();
    this.port.onmessage = (event: MessageEvent) => {
      const data: unknown = event.data;
      if (data && typeof data === "object" && (data as { type?: unknown }).type === "stop") {
        this.post(this.fill);
        this.stopped = true;
      }
    };
  }

  // post transfers the first count samples of the current batch and starts a
  // fresh one; the transferred buffer is detached on this side.
  private post(count: number): void {
    if (count <= 0) return;
    const out = count === this.batch.length ? this.batch : this.batch.slice(0, count);
    this.port.postMessage(out, [out.buffer]);
    this.batch = new Float32Array(PCM_BATCH_SAMPLES);
    this.fill = 0;
  }

  process(inputs: Float32Array[][]): boolean {
    if (this.stopped) return false;
    const channel = inputs[0]?.[0];
    if (!channel) return true;
    let offset = 0;
    while (offset < channel.length) {
      const take = Math.min(channel.length - offset, this.batch.length - this.fill);
      this.batch.set(channel.subarray(offset, offset + take), this.fill);
      this.fill += take;
      offset += take;
      if (this.fill === this.batch.length) this.post(this.fill);
    }
    return true;
  }
}

registerProcessor(PCM_PROCESSOR_NAME, WsVoicePcmProcessor);

export {};
