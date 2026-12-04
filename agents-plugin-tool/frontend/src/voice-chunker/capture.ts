// Continuous mono PCM capture from a MediaStream. Prefers an AudioWorklet
// (loaded from an inline blob: URL) and falls back to ScriptProcessor when the
// worklet API is missing or fails to load. Nodes feed a zero-gain sink into the
// destination so WebKit and Chromium keep pulling audio with no speaker output.

export const PCM_PROCESSOR_NAME = "ws-voice-pcm-processor";
const SCRIPT_PROCESSOR_BUFFER = 4096;

// Minimal structural views of the Web Audio surface this module touches, so
// tests can inject fakes without a browser.
export interface AudioNodeLike {
  connect(destination: unknown): unknown;
  disconnect(): void;
}

export interface GainNodeLike extends AudioNodeLike {
  gain: { value: number };
}

export interface AudioProcessEventLike {
  inputBuffer: { getChannelData(channel: number): Float32Array };
}

export interface ScriptProcessorLike extends AudioNodeLike {
  onaudioprocess: ((event: AudioProcessEventLike) => void) | null;
}

export interface WorkletPortLike {
  onmessage: ((event: { data: unknown }) => void) | null;
  postMessage(message: unknown): void;
}

export interface WorkletNodeLike extends AudioNodeLike {
  port: WorkletPortLike;
}

export interface AudioContextLike {
  readonly sampleRate: number;
  readonly destination: unknown;
  audioWorklet?: { addModule(url: string): Promise<void> };
  createMediaStreamSource(stream: MediaStream): AudioNodeLike;
  createGain?(): GainNodeLike;
  createScriptProcessor?(bufferSize: number, inputChannels: number, outputChannels: number): ScriptProcessorLike;
  resume?(): unknown;
  close?(): unknown;
}

export type AudioContextCtorLike = new () => AudioContextLike;
export type AudioWorkletNodeCtorLike = new (context: AudioContextLike, name: string, options?: unknown) => WorkletNodeLike;

export interface UrlApiLike {
  createObjectURL(blob: Blob): string;
  revokeObjectURL(url: string): void;
}

export interface PcmCaptureOptions {
  workletSource: string;
  onFrame: (samples: Float32Array, sampleRate: number) => void;
  isCancelled?: () => boolean;
  AudioContext?: AudioContextCtorLike;
  AudioWorkletNode?: AudioWorkletNodeCtorLike;
  URL?: UrlApiLike;
  Blob?: typeof Blob;
  stopStreamTracks?: (stream: MediaStream) => void;
}

export type PcmCaptureMode = "worklet" | "script-processor";

export interface PcmCaptureHandle {
  mode: PcmCaptureMode;
  sampleRate: number;
  stop(): void;
}

interface AudioGlobals {
  AudioContext?: AudioContextCtorLike;
  webkitAudioContext?: AudioContextCtorLike;
  AudioWorkletNode?: AudioWorkletNodeCtorLike;
  URL?: UrlApiLike;
  Blob?: typeof Blob;
}

export function defaultStopStreamTracks(stream: MediaStream): void {
  if (!stream || typeof stream.getTracks !== "function") return;
  for (const track of stream.getTracks()) {
    try {
      track.stop();
    } catch {
      // A track that refuses to stop is already ended.
    }
  }
}

// isCaptureCancelledError marks the rejection startPcmCapture raises when
// isCancelled() turned true while the worklet module was loading.
export function isCaptureCancelledError(err: unknown): boolean {
  return err instanceof Error && (err as Error & { captureCancelled?: boolean }).captureCancelled === true;
}

function captureCancelledError(): Error {
  const err = new Error("voice capture cancelled") as Error & { captureCancelled: boolean };
  err.name = "AbortError";
  err.captureCancelled = true;
  return err;
}

function quietly(fn: () => unknown): void {
  try {
    const result = fn();
    if (result && typeof (result as Promise<unknown>).then === "function") {
      (result as Promise<unknown>).then(undefined, () => {});
    }
  } catch {
    // Teardown is best effort: a node already disconnected throws here.
  }
}

export async function startPcmCapture(stream: MediaStream, opts: PcmCaptureOptions): Promise<PcmCaptureHandle> {
  const g = globalThis as unknown as AudioGlobals;
  const stopTracks = opts.stopStreamTracks ?? defaultStopStreamTracks;
  const Ctx = opts.AudioContext ?? g.AudioContext ?? g.webkitAudioContext;
  if (!Ctx) {
    stopTracks(stream);
    throw new Error("AudioContext is unavailable");
  }
  const ctx = new Ctx();
  let source: AudioNodeLike | null = null;
  let gain: GainNodeLike | null = null;
  let worklet: WorkletNodeLike | null = null;
  let script: ScriptProcessorLike | null = null;
  let stopped = false;

  function stop(): void {
    if (stopped) return;
    stopped = true;
    if (worklet) {
      const port = worklet.port;
      quietly(() => port.postMessage({ type: "stop" }));
      port.onmessage = null;
    }
    if (script) script.onaudioprocess = null;
    for (const node of [source, worklet, script, gain]) {
      if (node) quietly(() => node.disconnect());
    }
    if (typeof ctx.close === "function") quietly(() => ctx.close?.());
    stopTracks(stream);
  }

  const cancelled = (): boolean => (opts.isCancelled ? opts.isCancelled() : false);

  try {
    source = ctx.createMediaStreamSource(stream);
    if (typeof ctx.createGain === "function") {
      gain = ctx.createGain();
      gain.gain.value = 0;
      gain.connect(ctx.destination);
    }
    const sink: unknown = gain ?? ctx.destination;

    const WorkletNode = opts.AudioWorkletNode ?? g.AudioWorkletNode;
    const urlApi = opts.URL ?? g.URL;
    const BlobCtor = opts.Blob ?? g.Blob;
    const loader = ctx.audioWorklet;
    if (
      loader &&
      typeof loader.addModule === "function" &&
      WorkletNode &&
      urlApi &&
      typeof urlApi.createObjectURL === "function" &&
      BlobCtor &&
      opts.workletSource
    ) {
      let loaded = false;
      try {
        const url = urlApi.createObjectURL(new BlobCtor([opts.workletSource], { type: "text/javascript" }));
        try {
          await loader.addModule(url);
        } finally {
          urlApi.revokeObjectURL(url);
        }
        loaded = true;
      } catch {
        // Fall through to ScriptProcessor below.
      }
      if (cancelled()) throw captureCancelledError();
      if (loaded) {
        let node: WorkletNodeLike | null = null;
        try {
          node = new WorkletNode(ctx, PCM_PROCESSOR_NAME, {
            numberOfInputs: 1,
            numberOfOutputs: 1,
            channelCount: 1,
          });
          node.port.onmessage = (event) => {
            if (stopped) return;
            const data = event.data;
            if (data instanceof Float32Array && data.length > 0) opts.onFrame(data, ctx.sampleRate);
          };
          source.connect(node);
          node.connect(sink);
          worklet = node;
        } catch {
          if (node) {
            const failed = node;
            failed.port.onmessage = null;
            quietly(() => failed.port.postMessage({ type: "stop" }));
            quietly(() => failed.disconnect());
            quietly(() => source?.disconnect());
          }
          worklet = null;
        }
      }
    }

    if (!worklet) {
      if (cancelled()) throw captureCancelledError();
      if (typeof ctx.createScriptProcessor !== "function") {
        throw new Error("neither AudioWorklet nor ScriptProcessor is available");
      }
      const node = ctx.createScriptProcessor(SCRIPT_PROCESSOR_BUFFER, 1, 1);
      node.onaudioprocess = (event) => {
        if (stopped) return;
        // The engine reuses this buffer for the next callback: copy it.
        opts.onFrame(new Float32Array(event.inputBuffer.getChannelData(0)), ctx.sampleRate);
      };
      source.connect(node);
      node.connect(sink);
      script = node;
    }
    if (typeof ctx.resume === "function") quietly(() => ctx.resume?.());
  } catch (err) {
    stop();
    throw err;
  }

  return {
    mode: worklet ? "worklet" : "script-processor",
    sampleRate: ctx.sampleRate,
    stop,
  };
}
