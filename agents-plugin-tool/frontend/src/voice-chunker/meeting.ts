// Independent meeting capture. The caller renders snapshots and wires pagehide()
// to the page's pagehide event; visibility changes only suspend display ticks.
import { defaultStopStreamTracks, startPcmCapture } from "./capture.ts";
import type { PcmCaptureHandle, PcmCaptureOptions } from "./capture.ts";
import { createUploadQueue } from "./queue.ts";
import type { UploadItem, UploadQueue } from "./queue.ts";
import { createSilenceSegmenter, DEFAULT_MAX_CHUNK_MS } from "./segmenter.ts";
import type { SealedAudioChunk } from "./segmenter.ts";
import { encodeWavPCM16 } from "./wav.ts";

export const MEETING_KEEPALIVE_MS = 5 * 60 * 1000;
export const MEETING_OVERLAP_MS = 4000;
const HEARTBEAT_MS = 10000;

export type MeetingState = "idle" | "starting" | "active" | "paused" | "saturated" | "ended" | "error";
export interface MeetingSnapshot {
  elapsedMs: number;
  utterances: number;
  speakers: number | null;
  diarized: boolean;
  latestText: string;
  state: MeetingState;
  error: string | null;
}
export interface MeetingVisibility {
  readonly hidden: boolean;
  subscribe(listener: () => void): () => void;
}
export interface MeetingSessionOptions {
  conversation: string;
  workletSource: string;
  onChange?: (snapshot: MeetingSnapshot) => void;
  onHeartbeat?: () => void;
  // The UI supplies its capability/pinned-origin admission check. The default
  // admits secure loopback pages only, matching the daemon's voice route gate.
  canCapture?: () => boolean;
  fetch?: typeof fetch;
  mediaDevices?: Pick<MediaDevices, "getUserMedia">;
  capture?: typeof startPcmCapture;
  captureOptions?: Omit<PcmCaptureOptions, "workletSource" | "onFrame" | "isCancelled">;
  now?: () => number;
  every?: (ms: number, callback: () => void) => () => void;
  visibility?: MeetingVisibility;
  maxChunks?: number;
  maxBytes?: number;
}
export interface MeetingSession {
  start(): Promise<void>;
  pause(): void;
  resume(): Promise<void>;
  stop(reason?: "stop" | "unload"): Promise<void>;
  pagehide(): void;
  snapshot(): MeetingSnapshot;
}

interface Timing { overlapMs: number; startMs: number; endMs: number }
interface MeetingResponse {
  text?: string;
  diarized?: boolean;
  segments?: { text: string }[];
  meeting?: { utterances: number; speakers: number };
}
class MeetingError extends Error {
  code: string;
  constructor(code: string) { super(code); this.code = code; }
}
function errorCode(error: unknown): string {
  return error instanceof MeetingError ? error.code : "capture_failed";
}
function secureLoopback(): boolean {
  return globalThis.isSecureContext === true && typeof location !== "undefined" &&
    /^(localhost|127\.[\d.]+|\[::1\])$/.test(location.hostname);
}
function pageVisibility(): MeetingVisibility {
  return {
    get hidden() { return typeof document !== "undefined" && document.hidden; },
    subscribe(listener) {
      if (typeof document === "undefined") return () => {};
      document.addEventListener("visibilitychange", listener);
      return () => document.removeEventListener("visibilitychange", listener);
    },
  };
}

export function createMeetingSession(opts: MeetingSessionOptions): MeetingSession {
  const fetcher = opts.fetch ?? globalThis.fetch.bind(globalThis);
  const now = opts.now ?? (() => performance.now());
  const every = opts.every ?? ((ms, callback) => {
    const timer = globalThis.setInterval(callback, ms);
    return () => globalThis.clearInterval(timer);
  });
  const visibility = opts.visibility ?? pageVisibility();
  const stopTracks = opts.captureOptions?.stopStreamTracks ?? defaultStopStreamTracks;
  let view: MeetingSnapshot = {
    elapsedMs: 0, utterances: 0, speakers: null, diarized: false,
    latestText: "", state: "idle", error: null,
  };
  let meetingID = "";
  let capture: PcmCaptureHandle | null = null;
  let stream: MediaStream | null = null;
  let generation = 0;
  let recording = false;
  let elapsed = 0;
  let startedAt = 0;
  let captureMs = 0;
  let lastHeartbeat = -Infinity;
  let tail = new Float32Array(0);
  let tailRate = 0;
  let seq = 0;
  const timing = new Map<number, Timing>();
  let overflow: UploadItem[] = [];
  let tickOff: (() => void) | null = null;
  let keepaliveOff: (() => void) | null = null;
  let visibilityOff: (() => void) | null = null;
  let keepaliveRequest: AbortController | null = null;
  let stopping: Promise<void> | null = null;
  let resuming = false;

  const live = (): boolean => !!meetingID && view.state !== "ended";
  const elapsedNow = (): number => elapsed + (recording ? Math.max(0, now() - startedAt) : 0);
  function publish(): void { opts.onChange?.({ ...view }); }
  function state(next: MeetingState, error: string | null = null): void {
    view.state = next;
    view.error = error;
    publish();
  }
  function wipeTail(): void { tail.fill(0); tail = new Float32Array(0); tailRate = 0; }
  function stopTicks(): void { tickOff?.(); tickOff = null; }
  function syncTicks(): void {
    stopTicks();
    if (!live() || !recording || visibility.hidden) return;
    view.elapsedMs = elapsedNow();
    publish();
    tickOff = every(1000, () => { view.elapsedMs = elapsedNow(); publish(); });
  }
  function releaseCapture(): void {
    generation++;
    if (recording) elapsed = elapsedNow();
    recording = false;
    view.elapsedMs = elapsed;
    stopTicks();
    if (capture) capture.stop();
    else if (stream) stopTracks(stream);
    capture = null;
    stream = null;
  }
  function cancelKeepalive(): void {
    keepaliveRequest?.abort(); keepaliveRequest = null;
  }
  function cleanTimers(): void {
    stopTicks();
    keepaliveOff?.(); keepaliveOff = null;
    cancelKeepalive();
    visibilityOff?.(); visibilityOff = null;
  }
  function endElsewhere(): void {
    releaseCapture();
    cleanTimers();
    segmenter.reset();
    wipeTail();
    overflow = [];
    timing.clear();
    queue.cancel();
    meetingID = "";
    state("ended", "ended-elsewhere");
  }
  async function readResponse(response: Response, starting = false): Promise<Record<string, unknown>> {
    if (response.status === 410) {
      if (live() || starting) endElsewhere();
      throw new MeetingError("ended-elsewhere");
    }
    const body = await response.json().catch(() => ({})) as Record<string, unknown>;
    if (!response.ok) throw new MeetingError(starting && response.status === 404 ? "unavailable" :
      typeof body.error === "string" ? body.error : "upstream_error");
    return body;
  }
  function post(action: string, body: object, keepalive = false, signal?: AbortSignal): Promise<Response> {
    return fetcher("/api/voice/meeting/" + action, {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), keepalive, signal,
    });
  }
  function pauseAs(next: MeetingState, error: string | null): void {
    releaseCapture();
    const chunk = segmenter.flushTail();
    if (chunk) enqueue(chunk);
    segmenter.reset();
    wipeTail();
    if (live()) state(next, error);
  }
  function makeQueue(): UploadQueue {
    return createUploadQueue({
      maxChunks: opts.maxChunks, maxBytes: opts.maxBytes,
      async uploadChunk(item, signal) {
        const meta = timing.get(item.seq)!;
        const form = new FormData();
        form.append("audio", item.blob, "meeting.wav");
        form.append("diarize", "true");
        form.append("meeting_id", meetingID);
        form.append("overlap_ms", String(meta.overlapMs));
        form.append("chunk_start_ms", String(meta.startMs));
        form.append("chunk_end_ms", String(meta.endMs));
        const body = await readResponse(await fetcher("/api/voice/transcribe", {
          method: "POST", credentials: "same-origin", cache: "no-store", body: form, signal,
        })) as MeetingResponse;
        if (live()) {
          const segments = body.segments;
          view.diarized = body.diarized === true && Array.isArray(segments);
          view.speakers = view.diarized ? body.meeting?.speakers ?? null : null;
          view.utterances = body.meeting?.utterances ?? view.utterances;
          view.latestText = segments?.at(-1)?.text ?? body.text ?? "";
          publish();
        }
        timing.delete(item.seq);
        // The overlay uses daemon counters/preview. Do not grow the queue's
        // cumulative single-utterance text over an arbitrarily long meeting.
        return { text: "" };
      },
      onError(error) {
        if (live()) pauseAs("error", errorCode(error));
      },
    });
  }
  let queue = makeQueue();
  function makeSegmenter(sampleRate = 16000) {
    const step = Math.max(1, Math.floor(sampleRate / 100));
    // The segmenter seals after consuming a frame. Reserve at most one frame
    // minus one sample so even partial worklet frames stay within the 25 s cap.
    return createSilenceSegmenter({
      sampleRate, silenceThresholdMs: 1000, onChunk: enqueue,
      maxChunkMs: (Math.floor(sampleRate * DEFAULT_MAX_CHUNK_MS / 1000) - step + 1) * 1000 / sampleRate,
    });
  }
  let segmenter = makeSegmenter();
  function enqueue(chunk: SealedAudioChunk): void {
    if (!live()) return;
    opts.onHeartbeat?.();
    const pcm = new Float32Array(chunk.sampleCount);
    let offset = 0;
    for (const frame of chunk.chunks) { pcm.set(frame, offset); offset += frame.length; }
    const prefix = tailRate === chunk.sampleRate ? tail : new Float32Array(0);
    const item = { seq: seq++, blob: encodeWavPCM16([prefix, pcm], chunk.sampleRate) };
    timing.set(item.seq, {
      overlapMs: prefix.length * 1000 / chunk.sampleRate,
      startMs: Math.max(0, captureMs - chunk.durationMs), endMs: captureMs,
    });
    // Copy, rather than retain a view into the whole sealed chunk's buffer.
    tail = pcm.slice(-Math.min(pcm.length, Math.floor(chunk.sampleRate * MEETING_OVERLAP_MS / 1000)));
    tailRate = chunk.sampleRate;
    const result = queue.enqueue(item);
    // Retain a byte-rejected chunk and any remainder of this delivered capture
    // frame. Capture pauses before another frame can arrive; neither is lost.
    if (!result.accepted) overflow.push(item);
    if (!recording) wipeTail();
  }
  async function acquire(gen: number): Promise<MediaStream | null> {
    if (!(opts.canCapture ?? secureLoopback)()) throw new MeetingError("mic_unavailable");
    const devices = opts.mediaDevices ?? globalThis.navigator?.mediaDevices;
    if (!devices) throw new MeetingError("mic_unavailable");
    let acquired: MediaStream;
    try {
      acquired = await devices.getUserMedia({
        audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
      });
    } catch (error) {
      if (gen !== generation) return null;
      if (!(error instanceof Error) || !/^(OverconstrainedError|NotFoundError)$/.test(error.name)) {
        throw new MeetingError("mic_denied");
      }
      acquired = await devices.getUserMedia({ audio: true });
    }
    if (gen !== generation) { stopTracks(acquired); return null; }
    stream = acquired;
    return acquired;
  }
  async function beginCapture(acquired: MediaStream, gen: number): Promise<void> {
    captureMs = elapsed;
    const captureBase = elapsed;
    let capturedSamples = 0;
    startedAt = now();
    recording = true;
    const handle = await (opts.capture ?? startPcmCapture)(acquired, {
      ...opts.captureOptions, workletSource: opts.workletSource,
      isCancelled: () => gen !== generation,
      onFrame(samples, sampleRate) {
        if (!recording || gen !== generation) return;
        if (capturedSamples === 0) segmenter = makeSegmenter(sampleRate);
        // Heartbeats follow delivered PCM even during silence and hidden-page
        // timer throttling. No page timer drives the recording indicator.
        if (captureMs - lastHeartbeat >= HEARTBEAT_MS) {
          lastHeartbeat = captureMs;
          opts.onHeartbeat?.();
        }
        // Bound frame size so a worklet/script frame cannot push a chunk past
        // the 25 s cap. Segment boundaries remain on the PCM capture clock.
        const step = Math.max(1, Math.floor(sampleRate / 100));
        for (let at = 0; at < samples.length && recording; at += step) {
          const frame = samples.slice(at, at + step);
          capturedSamples += frame.length;
          captureMs = captureBase + capturedSamples * 1000 / sampleRate;
          segmenter.pushFrame(frame, sampleRate);
        }
        // Finish this already-delivered worklet frame before pausing. Its final
        // samples may follow a seal boundary and must join the retained tail.
        if (recording && queue.isSaturated()) pauseAs("saturated", "queue_saturated");
      },
    });
    if (gen !== generation) { handle.stop(); return; }
    capture = handle;
    state("active");
    syncTicks();
  }
  async function drain(): Promise<void> {
    if (queue.isPaused()) await queue.retry();
    else await queue.finish();
    if (!live()) return;
    while (live() && overflow.length > 0) {
      const item = overflow.shift()!;
      queue = makeQueue();
      queue.enqueue(item);
      await queue.finish();
    }
  }
  async function keepalive(): Promise<void> {
    if (!live() || stopping || keepaliveRequest) return;
    const id = meetingID;
    const request = new AbortController();
    keepaliveRequest = request;
    const current = (): boolean => keepaliveRequest === request && !request.signal.aborted && meetingID === id && live();
    try {
      const response = await post("keepalive", { meeting_id: id }, false, request.signal);
      if (current()) await readResponse(response);
    } catch (error) { if (current()) pauseAs("error", errorCode(error)); }
    finally { if (keepaliveRequest === request) keepaliveRequest = null; }
  }
  async function start(): Promise<void> {
    if (view.state !== "idle") return;
    state("starting");
    const gen = ++generation;
    try {
      // Invoke getUserMedia before the first HTTP await to preserve the
      // synchronous user gesture required by embedded WebViews.
      const acquired = await acquire(gen);
      if (!acquired) return;
      const body = await readResponse(await post("start", { conversation: opts.conversation }), true);
      const id = body.meeting_id;
      if (typeof id !== "string" || !id) throw new MeetingError("invalid_response");
      if (gen !== generation) {
        await readResponse(await post("stop", { meeting_id: id }));
        return;
      }
      meetingID = id;
      visibilityOff = visibility.subscribe(syncTicks);
      keepaliveOff = every(MEETING_KEEPALIVE_MS, () => { void keepalive(); });
      await beginCapture(acquired, gen);
    } catch (error) {
      if (gen !== generation) return;
      releaseCapture();
      cleanTimers();
      if (meetingID) {
        const id = meetingID;
        meetingID = "";
        void post("stop", { meeting_id: id }).catch(() => {});
      }
      state("error", errorCode(error));
      throw error;
    }
  }
  async function resume(): Promise<void> {
    if (!live() || recording || resuming || stopping) return;
    resuming = true;
    const gen = generation;
    try {
      await drain();
      if (!live() || gen !== generation) return;
      queue = makeQueue();
      wipeTail();
      segmenter.reset();
      const acquired = await acquire(gen);
      if (acquired) await beginCapture(acquired, gen);
    } catch (error) {
      if (gen !== generation) return;
      if (live()) { releaseCapture(); state("error", errorCode(error)); }
      throw error;
    } finally { resuming = false; }
  }
  function stop(reason: "stop" | "unload" = "stop"): Promise<void> {
    if (reason === "unload") {
      const id = meetingID;
      releaseCapture();
      cleanTimers();
      segmenter.reset();
      wipeTail();
      queue.cancel();
      overflow = [];
      timing.clear();
      meetingID = "";
      state("ended");
      // Unload must never wait for uploads or for a stalled upstream. The small
      // keepalive request wipes daemon audio even when the page is disappearing.
      if (id) void post("stop", { meeting_id: id, reason }, true).then((r) => readResponse(r)).catch(() => {});
      return Promise.resolve();
    }
    if (stopping) return stopping;
    if (!live()) {
      releaseCapture();
      cleanTimers();
      state("ended", view.error);
      return Promise.resolve();
    }
    cancelKeepalive();
    pauseAs("paused", null);
    const id = meetingID;
    stopping = (async () => {
      try {
        await drain();
        if (!live()) return;
        await readResponse(await post("stop", { meeting_id: id }));
        releaseCapture();
        cleanTimers();
        wipeTail();
        queue.cancel();
        timing.clear();
        meetingID = "";
        state("ended");
      } catch (error) {
        if (live()) state("error", errorCode(error));
        throw error;
      } finally { stopping = null; }
    })();
    return stopping;
  }
  return {
    start, pause() { if (live() && recording) pauseAs("paused", null); },
    resume, stop, pagehide() { void stop("unload"); }, snapshot: () => ({ ...view }),
  };
}
