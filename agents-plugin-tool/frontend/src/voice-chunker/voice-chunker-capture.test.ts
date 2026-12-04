import assert from "node:assert/strict";
import { test } from "node:test";

import { PCM_PROCESSOR_NAME, isCaptureCancelledError, startPcmCapture } from "./capture.ts";
import type {
  AudioContextCtorLike,
  AudioContextLike,
  AudioProcessEventLike,
  AudioWorkletNodeCtorLike,
  UrlApiLike,
  WorkletPortLike,
} from "./capture.ts";
import { isQueueCancelledError } from "./queue.ts";
import type { QueueSnapshot, UploadResult } from "./queue.ts";
import { createChunkedExternalSession } from "./session.ts";
import type { ChunkedSessionOptions } from "./session.ts";

const RATE = 16000;
const FRAME = 1600; // 100ms at 16kHz
const speech = (amp = 0.1): Float32Array => {
  const out = new Float32Array(FRAME);
  const peak = amp * Math.SQRT2;
  for (let i = 0; i < FRAME; i++) out[i] = peak * Math.sin((2 * Math.PI * 1000 * i) / RATE);
  return out;
};
const silence = (): Float32Array => new Float32Array(FRAME);
const repeat = (n: number, make: () => Float32Array): Float32Array[] => Array.from({ length: n }, make);

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (err: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

// Drains pending promise continuations without a wall-clock wait.
const settle = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

// ---------------------------------------------------------------- worklet processor

interface FakeProcessorPort {
  onmessage: ((event: { data: unknown }) => void) | null;
  posted: { message: unknown; transfer: unknown[] }[];
  postMessage(message: unknown, transfer?: unknown[]): void;
}

interface ProcessorInstance {
  port: FakeProcessorPort;
  process(inputs: Float32Array[][]): boolean;
}

test("the worklet processor batches 1024-sample transferable frames and flushes on stop", async () => {
  const registered: { name: string; ctor: new () => ProcessorInstance }[] = [];
  class FakeAudioWorkletProcessor {
    port: FakeProcessorPort = {
      onmessage: null,
      posted: [],
      postMessage(message: unknown, transfer: unknown[] = []) {
        this.posted.push({ message, transfer });
      },
    };
  }
  const scope = globalThis as unknown as Record<string, unknown>;
  scope.AudioWorkletProcessor = FakeAudioWorkletProcessor;
  scope.registerProcessor = (name: string, ctor: new () => ProcessorInstance) => registered.push({ name, ctor });
  try {
    await import("./worklet-processor.ts");
  } finally {
    delete scope.AudioWorkletProcessor;
    delete scope.registerProcessor;
  }
  assert.equal(registered.length, 1);
  assert.equal(registered[0]!.name, PCM_PROCESSOR_NAME);
  const proc = new registered[0]!.ctor();
  const quantum = (v: number) => [[new Float32Array(128).fill(v)]];
  for (let i = 0; i < 7; i++) assert.equal(proc.process(quantum(0.25)), true);
  assert.equal(proc.port.posted.length, 0);
  assert.equal(proc.process(quantum(0.25)), true);
  assert.equal(proc.port.posted.length, 1);
  const first = proc.port.posted[0]!;
  assert.ok(first.message instanceof Float32Array);
  assert.equal(first.message.length, 1024);
  assert.equal(first.transfer[0], first.message.buffer, "the batch buffer is transferred");
  assert.equal(proc.process([[]]), true, "a missing channel is tolerated");
  proc.process(quantum(0.5));
  proc.process(quantum(0.5));
  proc.port.onmessage?.({ data: { type: "stop" } });
  assert.equal(proc.port.posted.length, 2);
  const tail = proc.port.posted[1]!.message as Float32Array;
  assert.equal(tail.length, 256);
  assert.equal(tail[0], 0.5);
  assert.equal(proc.process(quantum(0.5)), false, "process ends after stop");
});

// ---------------------------------------------------------------- audio fakes

class FakeNode {
  connections: unknown[] = [];
  disconnects = 0;
  connect(destination: unknown): unknown {
    this.connections.push(destination);
    return destination;
  }
  disconnect(): void {
    this.disconnects++;
  }
}

class FakeGain extends FakeNode {
  gain = { value: 1 };
}

class FakeScript extends FakeNode {
  onaudioprocess: ((event: AudioProcessEventLike) => void) | null = null;
}

class FakeWorkletNode extends FakeNode {
  name = "";
  posted: unknown[] = [];
  port: WorkletPortLike;
  constructor() {
    super();
    const posted = this.posted;
    this.port = { onmessage: null, postMessage: (m: unknown) => posted.push(m) };
  }
}

type WorkletMode = "ok" | "throws" | "missing" | "node-throws" | "connect-throws" | Deferred<void>;

function audioEnv(mode: WorkletMode, opts: { scriptProcessor?: boolean } = {}) {
  const contexts: FakeContext[] = [];
  const worklets: FakeWorkletNode[] = [];
  const urls = { created: [] as string[], revoked: [] as string[], blobs: [] as Blob[] };
  const tracks = [{ stops: 0 }, { stops: 0 }];
  const stream = {
    getTracks: () => tracks.map((t) => ({ stop: () => t.stops++ })),
  } as unknown as MediaStream;

  class FakeContext implements AudioContextLike {
    sampleRate = RATE;
    destination = { kind: "destination" };
    source = new FakeNode();
    gains: FakeGain[] = [];
    scripts: FakeScript[] = [];
    closes = 0;
    resumes = 0;
    audioWorklet?: { addModule(url: string): Promise<void> };
    createScriptProcessor?: (size: number, i: number, o: number) => FakeScript;
    constructor() {
      contexts.push(this);
      if (mode !== "missing") {
        this.audioWorklet = {
          addModule: (url: string) => {
            assert.equal(urls.revoked.includes(url), false, "the URL lives until addModule settles");
            if (mode === "throws") return Promise.reject(new Error("addModule failed"));
            if (typeof mode === "object") return mode.promise;
            return Promise.resolve();
          },
        };
      }
      if (opts.scriptProcessor !== false) {
        this.createScriptProcessor = (size: number) => {
          assert.equal(size, 4096);
          const node = new FakeScript();
          this.scripts.push(node);
          return node;
        };
      }
    }
    createMediaStreamSource(): FakeNode {
      return this.source;
    }
    createGain(): FakeGain {
      const g = new FakeGain();
      this.gains.push(g);
      return g;
    }
    resume(): Promise<void> {
      this.resumes++;
      return Promise.resolve();
    }
    close(): Promise<void> {
      this.closes++;
      return Promise.resolve();
    }
  }

  class FakeWorkletCtor extends FakeWorkletNode {
    constructor(_ctx: AudioContextLike, name: string) {
      super();
      if (mode === "node-throws") throw new Error("AudioWorkletNode failed");
      this.name = name;
      worklets.push(this);
    }
    override connect(destination: unknown): unknown {
      if (mode === "connect-throws") throw new Error("worklet connect failed");
      return super.connect(destination);
    }
  }

  const url: UrlApiLike = {
    createObjectURL: (blob: Blob) => {
      urls.blobs.push(blob);
      const u = `blob:fake/${urls.created.length}`;
      urls.created.push(u);
      return u;
    },
    revokeObjectURL: (u: string) => {
      urls.revoked.push(u);
    },
  };

  return {
    contexts,
    worklets,
    urls,
    tracks,
    stream,
    Ctx: FakeContext as unknown as AudioContextCtorLike,
    WorkletNode: FakeWorkletCtor as unknown as AudioWorkletNodeCtorLike,
    URL: url,
    ctx: (): FakeContext => contexts[0]!,
    feedScript(frames: Float32Array[]) {
      const node = contexts[0]!.scripts[0]!;
      for (const f of frames) node.onaudioprocess?.({ inputBuffer: { getChannelData: () => f } });
    },
  };
}

// ---------------------------------------------------------------- capture

test("startPcmCapture runs the AudioWorklet through a silent gain and revokes the blob URL", async () => {
  const env = audioEnv("ok");
  const frames: [number, number][] = [];
  const handle = await startPcmCapture(env.stream, {
    workletSource: "registerProcessor('x', class {});",
    onFrame: (s, rate) => frames.push([s.length, rate]),
    AudioContext: env.Ctx,
    AudioWorkletNode: env.WorkletNode,
    URL: env.URL,
  });
  assert.equal(handle.mode, "worklet");
  assert.equal(handle.sampleRate, RATE);
  assert.deepEqual(env.urls.revoked, env.urls.created);
  assert.equal(env.urls.created.length, 1);
  assert.equal(await env.urls.blobs[0]!.text(), "registerProcessor('x', class {});");
  const ctx = env.ctx();
  const node = env.worklets[0]!;
  assert.equal(node.name, "ws-voice-pcm-processor");
  assert.equal(ctx.gains[0]!.gain.value, 0);
  assert.deepEqual(ctx.source.connections, [node]);
  assert.deepEqual(node.connections, [ctx.gains[0]]);
  assert.deepEqual(ctx.gains[0]!.connections, [ctx.destination]);
  assert.equal(ctx.resumes, 1);

  node.port.onmessage?.({ data: new Float32Array(1024) });
  node.port.onmessage?.({ data: "noise" });
  assert.deepEqual(frames, [[1024, RATE]]);

  handle.stop();
  handle.stop();
  assert.deepEqual(node.posted, [{ type: "stop" }]);
  assert.equal(node.port.onmessage, null);
  assert.equal(ctx.source.disconnects, 1);
  assert.equal(node.disconnects, 1);
  assert.equal(ctx.gains[0]!.disconnects, 1);
  assert.equal(ctx.closes, 1);
  assert.deepEqual(env.tracks.map((t) => t.stops), [1, 1], "stop is idempotent");
});

test("startPcmCapture falls back to ScriptProcessor when addModule throws", async () => {
  const env = audioEnv("throws");
  const frames: Float32Array[] = [];
  const handle = await startPcmCapture(env.stream, {
    workletSource: "x",
    onFrame: (s) => frames.push(s),
    AudioContext: env.Ctx,
    AudioWorkletNode: env.WorkletNode,
    URL: env.URL,
  });
  assert.equal(handle.mode, "script-processor");
  assert.deepEqual(env.urls.revoked, env.urls.created, "the URL is revoked even when loading fails");
  assert.equal(env.worklets.length, 0);
  const ctx = env.ctx();
  const script = ctx.scripts[0]!;
  assert.deepEqual(ctx.source.connections, [script]);
  assert.deepEqual(script.connections, [ctx.gains[0]]);
  const buffer = new Float32Array([0.25, 0.5]);
  script.onaudioprocess?.({ inputBuffer: { getChannelData: () => buffer } });
  buffer[0] = 9;
  assert.deepEqual(Array.from(frames[0]!), [0.25, 0.5], "the reused engine buffer is copied");
  handle.stop();
  assert.equal(script.onaudioprocess, null);
  assert.equal(script.disconnects, 1);
  assert.equal(ctx.closes, 1);
  assert.deepEqual(env.tracks.map((t) => t.stops), [1, 1]);
});

test("startPcmCapture uses ScriptProcessor when the worklet API is missing", async () => {
  for (const variant of ["no-audioWorklet", "no-node-ctor", "node-throws"] as const) {
    const env = audioEnv(variant === "no-audioWorklet" ? "missing" : variant === "node-throws" ? "node-throws" : "ok");
    const handle = await startPcmCapture(env.stream, {
      workletSource: "x",
      onFrame: () => {},
      AudioContext: env.Ctx,
      AudioWorkletNode: variant === "no-node-ctor" ? undefined : env.WorkletNode,
      URL: env.URL,
    });
    assert.equal(handle.mode, "script-processor", variant);
    assert.deepEqual(env.urls.revoked, env.urls.created, variant);
    handle.stop();
  }
  assert.equal(typeof (globalThis as Record<string, unknown>).AudioWorkletNode, "undefined", "node has no global fallback");
});

test("startPcmCapture cleans up a partially connected WorkletNode before ScriptProcessor fallback", async () => {
  const env = audioEnv("connect-throws");
  const frames: Float32Array[] = [];
  const handle = await startPcmCapture(env.stream, {
    workletSource: "x",
    onFrame: (s) => frames.push(s),
    AudioContext: env.Ctx,
    AudioWorkletNode: env.WorkletNode,
    URL: env.URL,
  });
  assert.equal(handle.mode, "script-processor");
  assert.equal(env.worklets.length, 1);
  const failed = env.worklets[0]!;
  assert.equal(failed.port.onmessage, null, "failed worklet message handler cleared");
  assert.deepEqual(failed.posted, [{ type: "stop" }], "failed worklet receives stop");
  assert.equal(failed.disconnects, 1, "failed worklet disconnected");
  const ctx = env.ctx();
  assert.equal(ctx.source.disconnects, 1, "source disconnected from failed worklet before fallback");
  const script = ctx.scripts[0]!;
  assert.ok(script, "fell back to ScriptProcessor");
  script.onaudioprocess?.({ inputBuffer: { getChannelData: () => new Float32Array([0.4]) } });
  assert.equal(frames.length, 1);
  handle.stop();
});

test("cancellation during addModule tears the pipeline down", async () => {
  const gate = deferred<void>();
  const env = audioEnv(gate);
  let cancelled = false;
  const started = startPcmCapture(env.stream, {
    workletSource: "x",
    onFrame: () => {},
    isCancelled: () => cancelled,
    AudioContext: env.Ctx,
    AudioWorkletNode: env.WorkletNode,
    URL: env.URL,
  });
  await settle();
  assert.equal(env.urls.revoked.length, 0);
  cancelled = true;
  gate.resolve();
  await assert.rejects(started, (err) => isCaptureCancelledError(err));
  assert.deepEqual(env.urls.revoked, env.urls.created);
  assert.equal(env.worklets.length, 0);
  assert.equal(env.ctx().scripts.length, 0);
  assert.equal(env.ctx().closes, 1);
  assert.deepEqual(env.tracks.map((t) => t.stops), [1, 1]);
});

test("startPcmCapture rejects and releases the microphone when no capture path exists", async () => {
  const none = audioEnv("missing");
  await assert.rejects(startPcmCapture(none.stream, { workletSource: "x", onFrame: () => {} }), /AudioContext/);
  assert.deepEqual(none.tracks.map((t) => t.stops), [1, 1]);

  const bare = audioEnv("missing", { scriptProcessor: false });
  await assert.rejects(startPcmCapture(bare.stream, { workletSource: "x", onFrame: () => {}, AudioContext: bare.Ctx }), /ScriptProcessor/);
  assert.equal(bare.ctx().closes, 1);
  assert.deepEqual(bare.tracks.map((t) => t.stops), [1, 1]);
});

// ---------------------------------------------------------------- session

interface SessionCall {
  blob: Blob;
  signal: AbortSignal | undefined;
  onPartial: (text: string) => void;
  d: Deferred<UploadResult>;
}

async function sessionHarness(extra: Partial<ChunkedSessionOptions> = {}, mode: WorkletMode = "missing") {
  const env = audioEnv(mode);
  const calls: SessionCall[] = [];
  const previews: string[] = [];
  const saturations: { drain: Promise<UploadResult>; snapshot: QueueSnapshot }[] = [];
  const session = createChunkedExternalSession({
    stream: env.stream,
    silenceThresholdMs: 500,
    preRollMs: 0,
    workletSource: "x",
    AudioContext: env.Ctx,
    AudioWorkletNode: env.WorkletNode,
    URL: env.URL,
    uploadChunk: (blob, signal, onPartial) => {
      const d = deferred<UploadResult>();
      calls.push({ blob, signal, onPartial, d });
      return d.promise;
    },
    onPreview: (text) => previews.push(text),
    onSaturated: (drain, snapshot) => saturations.push({ drain, snapshot }),
    ...extra,
  });
  if (typeof mode !== "object") await session.ready;
  // One utterance: 400ms speech then the 500ms silence boundary.
  const utterance = () => env.feedScript([...repeat(4, () => speech()), ...repeat(5, silence)]);
  return { env, calls, previews, saturations, session, utterance };
}

test("a chunked session streams silence-sealed chunks and flushes the tail on stop", async () => {
  const h = await sessionHarness();
  assert.equal(h.session.getCaptureMode(), "script-processor");
  h.utterance();
  assert.equal(h.calls.length, 1);
  const head = new DataView(await h.calls[0]!.blob.arrayBuffer());
  assert.equal(head.getUint32(0, false), 0x52494646, "RIFF");
  assert.equal(h.calls[0]!.blob.size, 44 + 9 * FRAME * 2);
  h.calls[0]!.onPartial("hel");
  h.calls[0]!.d.resolve({ text: "hello" });
  await settle();
  h.env.feedScript([...repeat(3, () => speech()), ...repeat(2, silence)]);
  assert.equal(h.calls.length, 1, "no boundary yet");
  const done = h.session.stop();
  assert.equal(h.calls.length, 2, "release flushes the tail");
  assert.equal(h.env.ctx().closes, 1);
  assert.deepEqual(h.env.tracks.map((t) => t.stops), [1, 1]);
  h.calls[1]!.onPartial("wor");
  h.calls[1]!.d.resolve({ text: "world" });
  assert.deepEqual(await done, { text: "hello world" });
  assert.deepEqual(h.previews, ["hel", "hello", "hello wor", "hello world"]);
  assert.deepEqual(await h.session.stop(), { text: "hello world" }, "a second stop extracts nothing new");
  assert.equal(h.calls.length, 2);
});

test("a short utterance uploads once on release", async () => {
  const h = await sessionHarness();
  h.env.feedScript(repeat(6, () => speech()));
  assert.equal(h.calls.length, 0);
  const done = h.session.stop();
  assert.equal(h.calls.length, 1);
  h.calls[0]!.d.resolve({ text: "short" });
  assert.deepEqual(await done, { text: "short" });
});

test("a failed chunk pauses the session; retry resumes from it without duplicates", async () => {
  const h = await sessionHarness();
  h.utterance();
  h.calls[0]!.d.reject(new Error("first failed"));
  await settle();
  h.utterance();
  assert.equal(h.calls.length, 1, "the next chunk waits behind the failure");
  await assert.rejects(h.session.stop(), /first failed/);
  assert.equal(h.session.hasPending(), true);
  const retried = h.session.retry();
  h.calls[1]!.d.resolve({ text: "a" });
  await settle();
  h.calls[2]!.d.resolve({ text: "b" });
  assert.deepEqual(await retried, { text: "a b" });
  assert.equal(h.calls.length, 3);
});

test("keepSettled commits settled chunks and drops the failed tail", async () => {
  const h = await sessionHarness();
  h.utterance();
  h.calls[0]!.d.resolve({ text: "kept" });
  await settle();
  h.utterance();
  h.calls[1]!.d.reject(new Error("tail failed"));
  await assert.rejects(h.session.stop(), /tail failed/);
  assert.equal(h.session.hasSettled(), true);
  assert.deepEqual(h.session.keepSettled(), { text: "kept" });
  assert.equal(h.session.hasPending(), false);
  assert.equal(h.session.getSettledText(), "");
});

test("saturation stops capture and drains to the combined transcript", async () => {
  const h = await sessionHarness({ maxChunks: 2 });
  h.utterance();
  h.utterance();
  assert.equal(h.saturations.length, 1);
  assert.equal(h.saturations[0]!.snapshot.pendingCount, 2);
  assert.equal(h.session.isSaturated(), true);
  assert.equal(h.env.ctx().scripts[0]!.onaudioprocess, null, "capture stopped");
  assert.deepEqual(h.env.tracks.map((t) => t.stops), [1, 1]);
  h.calls[0]!.d.resolve({ text: "x" });
  await settle();
  h.calls[1]!.d.resolve({ text: "y" });
  assert.deepEqual(await h.saturations[0]!.drain, { text: "x y" });
  assert.deepEqual(await h.session.stop(), { text: "x y" });
  assert.equal(h.calls.length, 2, "stop after saturation uploads no tail");
});

test("saturation falls back to the failure path when a queued chunk fails", async () => {
  const h = await sessionHarness({ maxChunks: 2 });
  h.utterance();
  h.utterance();
  h.calls[0]!.d.resolve({ text: "x" });
  await settle();
  h.calls[1]!.d.reject(new Error("queued failed"));
  await assert.rejects(h.saturations[0]!.drain, /queued failed/);
  assert.equal(h.session.hasSettled(), true);
  const retried = h.session.retry();
  h.calls[2]!.d.resolve({ text: "y" });
  assert.deepEqual(await retried, { text: "x y" });
});

test("cancel aborts the in-flight upload, stops capture and discards everything", async () => {
  const h = await sessionHarness();
  h.utterance();
  const signal = h.calls[0]!.signal;
  h.session.cancel();
  assert.equal(signal?.aborted, true);
  assert.equal(h.env.ctx().closes, 1);
  assert.deepEqual(h.env.tracks.map((t) => t.stops), [1, 1]);
  h.calls[0]!.d.resolve({ text: "late" });
  await settle();
  assert.deepEqual(h.previews, []);
  assert.equal(h.session.getSettledText(), "");
  await assert.rejects(h.session.stop(), (err) => isQueueCancelledError(err));
});

test("a release during the worklet load closes the late pipeline and uploads nothing", async () => {
  const gate = deferred<void>();
  const h = await sessionHarness({}, gate);
  const done = h.session.stop();
  gate.resolve();
  await h.session.ready;
  assert.deepEqual(await done, { text: "" });
  assert.equal(h.env.ctx().closes, 1);
  assert.deepEqual(h.env.tracks.map((t) => t.stops), [1, 1]);
  assert.equal(h.env.worklets.length, 0);
  assert.equal(h.calls.length, 0);
});

test("the worklet path feeds the segmenter end to end", async () => {
  const h = await sessionHarness({}, "ok");
  assert.equal(h.session.getCaptureMode(), "worklet");
  const port = h.env.worklets[0]!.port;
  for (const f of [...repeat(4, () => speech()), ...repeat(5, silence)]) port.onmessage?.({ data: f });
  assert.equal(h.calls.length, 1);
  h.calls[0]!.d.resolve({ text: "via worklet" });
  assert.deepEqual(await h.session.stop(), { text: "via worklet" });
  assert.deepEqual(h.env.worklets[0]!.posted, [{ type: "stop" }]);
});
