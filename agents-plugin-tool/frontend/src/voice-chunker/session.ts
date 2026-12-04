// One silence-chunked external STT utterance: continuous PCM capture feeds the
// silence segmenter, each sealed chunk is WAV-encoded and queued for strictly
// sequential upload, and settled transcripts compose into a cumulative preview.
// The caller owns the UI: it renders previews, commits finish()/drain results,
// and chooses retry, keepSettled or cancel after a failure.

import { isCaptureCancelledError, startPcmCapture } from "./capture.ts";
import type {
  AudioContextCtorLike,
  AudioWorkletNodeCtorLike,
  PcmCaptureHandle,
  PcmCaptureMode,
  UrlApiLike,
} from "./capture.ts";
import { createUploadQueue } from "./queue.ts";
import type { QueueSnapshot, UploadResult } from "./queue.ts";
import { clampSilenceThresholdMs, createSilenceSegmenter } from "./segmenter.ts";
import type { SealedAudioChunk } from "./segmenter.ts";
import { encodeWavPCM16 } from "./wav.ts";

export interface ChunkedSessionOptions {
  stream: MediaStream;
  silenceThresholdMs?: number;
  minSpeechMs?: number;
  maxChunkMs?: number;
  rmsSpeechThreshold?: number;
  preRollMs?: number;
  maxChunks?: number;
  maxBytes?: number;
  uploadChunk: (blob: Blob, signal: AbortSignal | undefined, onPartial: (chunkPartial: string) => void) => Promise<UploadResult>;
  onPreview?: (combinedText: string) => void;
  // Fires once when the queue cap is reached while the microphone is live.
  // Capture has already stopped; drain resolves with the combined transcript
  // once queued uploads finish, or rejects with the first upload failure.
  onSaturated?: (drain: Promise<UploadResult>, snapshot: QueueSnapshot) => void;
  onError?: (err: unknown, snapshot: QueueSnapshot) => void;
  workletSource: string;
  AudioContext?: AudioContextCtorLike;
  AudioWorkletNode?: AudioWorkletNodeCtorLike;
  URL?: UrlApiLike;
  Blob?: typeof Blob;
  stopStreamTracks?: (stream: MediaStream) => void;
}

export interface ChunkedExternalSession {
  // Resolves once capture runs (or was stopped/cancelled before it could);
  // rejects when the microphone pipeline cannot start.
  ready: Promise<void>;
  stop(): Promise<UploadResult>;
  retry(): Promise<UploadResult>;
  keepSettled(): UploadResult;
  cancel(): void;
  hasPending(): boolean;
  hasSettled(): boolean;
  getSettledText(): string;
  isSaturated(): boolean;
  getCaptureMode(): PcmCaptureMode | null;
  snapshot(): QueueSnapshot;
}

export function createChunkedExternalSession(opts: ChunkedSessionOptions): ChunkedExternalSession {
  let capture: PcmCaptureHandle | null = null;
  let captureStopped = false;
  let cancelled = false;
  let stopped = false;
  let saturationHandled = false;

  const queue = createUploadQueue({
    uploadChunk: (item, signal, onPartial) => opts.uploadChunk(item.blob, signal, onPartial),
    onPreview: (text) => {
      if (!cancelled && opts.onPreview) opts.onPreview(text);
    },
    onError: (err, snapshot) => {
      if (!cancelled && opts.onError) opts.onError(err, snapshot);
    },
    onSaturated: handleSaturated,
    maxChunks: opts.maxChunks,
    maxBytes: opts.maxBytes,
  });

  const segmenter = createSilenceSegmenter({
    silenceThresholdMs: clampSilenceThresholdMs(opts.silenceThresholdMs),
    minSpeechMs: opts.minSpeechMs,
    maxChunkMs: opts.maxChunkMs,
    rmsSpeechThreshold: opts.rmsSpeechThreshold,
    preRollMs: opts.preRollMs,
    onChunk: enqueueChunk,
  });

  function enqueueChunk(chunk: SealedAudioChunk): void {
    if (cancelled) return;
    queue.enqueue({ seq: chunk.seq, blob: encodeWavPCM16(chunk.chunks, chunk.sampleRate) });
  }

  function stopCapture(): void {
    if (captureStopped) return;
    captureStopped = true;
    if (capture) capture.stop();
  }

  function handleSaturated(snapshot: QueueSnapshot): void {
    // Saturation from the release tail is answered by stop()'s own finish().
    if (cancelled || stopped || captureStopped || saturationHandled) return;
    saturationHandled = true;
    stopCapture();
    const drain = queue.finish();
    if (opts.onSaturated) {
      opts.onSaturated(drain, snapshot);
    } else {
      drain.catch(() => {});
    }
  }

  const ready = startPcmCapture(opts.stream, {
    workletSource: opts.workletSource,
    onFrame: (samples, sampleRate) => {
      if (cancelled || captureStopped) return;
      segmenter.pushFrame(samples, sampleRate);
    },
    isCancelled: () => cancelled || captureStopped,
    AudioContext: opts.AudioContext,
    AudioWorkletNode: opts.AudioWorkletNode,
    URL: opts.URL,
    Blob: opts.Blob,
    stopStreamTracks: opts.stopStreamTracks,
  }).then(
    (handle) => {
      capture = handle;
      // Released or cancelled while the worklet was loading.
      if (cancelled || captureStopped) handle.stop();
    },
    (err: unknown) => {
      if ((cancelled || captureStopped) && isCaptureCancelledError(err)) return;
      throw err;
    },
  );
  ready.catch(() => {});

  return {
    ready,
    stop(): Promise<UploadResult> {
      if (!stopped) {
        stopped = true;
        const saturated = queue.isSaturated();
        stopCapture();
        if (!cancelled && !saturated) {
          const tail = segmenter.flushTail();
          if (tail) enqueueChunk(tail);
        }
      }
      return queue.finish();
    },
    retry: () => queue.retry(),
    keepSettled(): UploadResult {
      stopped = true;
      stopCapture();
      segmenter.reset();
      return queue.keepSettled();
    },
    cancel(): void {
      cancelled = true;
      stopped = true;
      stopCapture();
      segmenter.reset();
      queue.cancel();
    },
    hasPending: () => queue.hasPending(),
    hasSettled: () => queue.hasSettled(),
    getSettledText: () => queue.getSettledText(),
    isSaturated: () => queue.isSaturated(),
    getCaptureMode: () => (capture ? capture.mode : null),
    snapshot: () => queue.snapshot(),
  };
}
