// RMS/energy silence segmenter: turns a continuous stream of mono PCM frames
// into independently uploadable chunks sealed on silence boundaries. All
// buffers are in memory and bounded (pre-roll, active chunk, first-chunk raw
// fallback), so a stalled consumer never grows them without limit.

export const DEFAULT_SILENCE_THRESHOLD_MS = 500;
export const MIN_SILENCE_THRESHOLD_MS = 200;
export const MAX_SILENCE_THRESHOLD_MS = 3000;
export const DEFAULT_MIN_SPEECH_MS = 250;
export const DEFAULT_MAX_CHUNK_MS = 25000;
export const DEFAULT_RMS_SPEECH_THRESHOLD = 0.015;
export const DEFAULT_PRE_ROLL_MS = 120;

const DEFAULT_SAMPLE_RATE = 16000;

export type SealReason = "silence" | "max_duration" | "flush";

export interface SealedAudioChunk {
  seq: number;
  chunks: Float32Array[];
  sampleRate: number;
  sampleCount: number;
  durationMs: number;
  reason: SealReason;
}

export interface SilenceSegmenterOptions {
  silenceThresholdMs?: number;
  minSpeechMs?: number;
  maxChunkMs?: number;
  rmsSpeechThreshold?: number;
  preRollMs?: number;
  sampleRate?: number;
  // Receives chunks sealed by pushFrame (silence or max_duration). flushTail
  // returns its chunk to the caller instead, so the tail is handled once.
  onChunk?: (chunk: SealedAudioChunk) => void;
}

export interface SilenceSegmenter {
  pushFrame(samples: Float32Array, sampleRate?: number): void;
  flushTail(): SealedAudioChunk | null;
  reset(): void;
  getSeq(): number;
}

// clampSilenceThresholdMs normalizes a configured threshold: integers within
// [MIN, MAX]; anything non-numeric falls back to the default.
export function clampSilenceThresholdMs(value: unknown): number {
  let n: number;
  if (typeof value === "number") {
    n = value;
  } else if (typeof value === "string" && value.trim() !== "") {
    n = Number(value);
  } else {
    return DEFAULT_SILENCE_THRESHOLD_MS;
  }
  if (!Number.isFinite(n)) return DEFAULT_SILENCE_THRESHOLD_MS;
  return Math.min(MAX_SILENCE_THRESHOLD_MS, Math.max(MIN_SILENCE_THRESHOLD_MS, Math.round(n)));
}

export function computeRms(samples: Float32Array): number {
  if (samples.length === 0) return 0;
  let sum = 0;
  for (let i = 0; i < samples.length; i++) {
    const s = samples[i] ?? 0;
    sum += s * s;
  }
  return Math.sqrt(sum / samples.length);
}

function positive(value: number | undefined, fallback: number): number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : fallback;
}

// FrameWindow is a FIFO of frames trimmed from the front so it keeps at least
// the most recent limit samples and at most one frame beyond that.
interface FrameWindow {
  frames: Float32Array[];
  samples: number;
}

function pushBounded(win: FrameWindow, frame: Float32Array, limitSamples: number): void {
  win.frames.push(frame);
  win.samples += frame.length;
  while (win.frames.length > 0 && win.samples - (win.frames[0]?.length ?? 0) >= limitSamples) {
    const dropped = win.frames.shift();
    win.samples -= dropped ? dropped.length : 0;
  }
}

function hasNonZero(frames: readonly Float32Array[]): boolean {
  for (const frame of frames) {
    for (let i = 0; i < frame.length; i++) if (frame[i] !== 0) return true;
  }
  return false;
}

// createSilenceSegmenter keeps frame references as given; callers hand it
// frames they no longer mutate (capture copies ScriptProcessor buffers).
export function createSilenceSegmenter(opts: SilenceSegmenterOptions = {}): SilenceSegmenter {
  const silenceThresholdMs = clampSilenceThresholdMs(opts.silenceThresholdMs ?? DEFAULT_SILENCE_THRESHOLD_MS);
  const minSpeechMs = positive(opts.minSpeechMs, DEFAULT_MIN_SPEECH_MS);
  const maxChunkMs = Math.max(1, positive(opts.maxChunkMs, DEFAULT_MAX_CHUNK_MS));
  const rmsSpeechThreshold = positive(opts.rmsSpeechThreshold, DEFAULT_RMS_SPEECH_THRESHOLD);
  const preRollMs = positive(opts.preRollMs, DEFAULT_PRE_ROLL_MS);

  let sampleRate = positive(opts.sampleRate, DEFAULT_SAMPLE_RATE) || DEFAULT_SAMPLE_RATE;
  let seq = 0;
  let preRoll: FrameWindow = { frames: [], samples: 0 };
  // Until the first chunk seals, every frame is also kept (bounded by
  // maxChunkMs) so a quiet microphone that never crosses the RMS threshold
  // still uploads once on release, as the single-shot path would.
  let raw: FrameWindow = { frames: [], samples: 0 };
  let active: Float32Array[] = [];
  let activeSamples = 0;
  let hasSpeech = false;
  let speechMs = 0;
  let trailingSilenceMs = 0;
  let flushed = false;

  const msToSamples = (ms: number): number => Math.ceil((ms * sampleRate) / 1000);

  function clearActive(): void {
    active = [];
    activeSamples = 0;
    hasSpeech = false;
    speechMs = 0;
    trailingSilenceMs = 0;
  }

  function seal(frames: Float32Array[], sampleCount: number, reason: SealReason): SealedAudioChunk {
    const chunk: SealedAudioChunk = {
      seq,
      chunks: frames,
      sampleRate,
      sampleCount,
      durationMs: (sampleCount / sampleRate) * 1000,
      reason,
    };
    seq++;
    clearActive();
    preRoll = { frames: [], samples: 0 };
    raw = { frames: [], samples: 0 };
    return chunk;
  }

  function emit(chunk: SealedAudioChunk): void {
    if (opts.onChunk) opts.onChunk(chunk);
  }

  function pushFrame(samples: Float32Array, rate?: number): void {
    if (typeof rate === "number" && Number.isFinite(rate) && rate > 0) sampleRate = rate;
    if (samples.length === 0) return;
    flushed = false;
    const frameMs = (samples.length / sampleRate) * 1000;
    const speech = computeRms(samples) >= rmsSpeechThreshold;
    if (seq === 0) pushBounded(raw, samples, msToSamples(maxChunkMs));

    if (!hasSpeech) {
      if (!speech) {
        pushBounded(preRoll, samples, msToSamples(preRollMs));
        return;
      }
      hasSpeech = true;
      speechMs = frameMs;
      trailingSilenceMs = 0;
      active = [...preRoll.frames, samples];
      activeSamples = preRoll.samples + samples.length;
      preRoll = { frames: [], samples: 0 };
    } else {
      active.push(samples);
      activeSamples += samples.length;
      if (speech) {
        speechMs += frameMs;
        trailingSilenceMs = 0;
      } else {
        trailingSilenceMs += frameMs;
      }
    }

    if (trailingSilenceMs >= silenceThresholdMs) {
      if (speechMs >= minSpeechMs) {
        emit(seal(active, activeSamples, "silence"));
      } else {
        // A click or breath shorter than minSpeechMs: drop it, emit nothing.
        clearActive();
      }
      return;
    }
    if ((activeSamples / sampleRate) * 1000 >= maxChunkMs) {
      if (speechMs >= minSpeechMs) {
        emit(seal(active, activeSamples, "max_duration"));
      } else {
        clearActive();
      }
    }
  }

  function flushTail(): SealedAudioChunk | null {
    if (flushed) return null;
    flushed = true;
    if (hasSpeech && activeSamples > 0) {
      return seal(active, activeSamples, "flush");
    }
    if (seq === 0 && raw.samples > 0 && hasNonZero(raw.frames)) {
      return seal(raw.frames, raw.samples, "flush");
    }
    // Nothing captured, or only trailing silence after a sealed chunk (the
    // silence boundary and the release landed together): no duplicate tail.
    return null;
  }

  function reset(): void {
    seq = 0;
    clearActive();
    preRoll = { frames: [], samples: 0 };
    raw = { frames: [], samples: 0 };
    flushed = false;
  }

  return { pushFrame, flushTail, reset, getSeq: () => seq };
}
