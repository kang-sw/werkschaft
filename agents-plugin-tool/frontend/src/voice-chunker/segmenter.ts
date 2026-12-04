// RMS/energy silence segmenter: turns a continuous stream of mono PCM frames
// into independently uploadable chunks sealed on silence boundaries. All
// buffers are in memory and bounded (pre-roll, active chunk, first-chunk raw
// fallback), so a stalled consumer never grows them without limit.
//
// Detection runs a sidechain 2nd-order speech-band IIR filter (300-3400 Hz)
// and an adaptive ambient noise floor with onset/hold hysteresis so hum,
// hiss, and steady fan noise do not fragment or stall segmentation, while
// raw PCM frames are preserved untouched for WAV encoding.

export const DEFAULT_SILENCE_THRESHOLD_MS = 500;
export const MIN_SILENCE_THRESHOLD_MS = 200;
export const MAX_SILENCE_THRESHOLD_MS = 3000;
export const DEFAULT_MIN_SPEECH_MS = 250;
export const DEFAULT_MAX_CHUNK_MS = 25000;
export const DEFAULT_RMS_SPEECH_THRESHOLD = 0.015;
export const DEFAULT_PRE_ROLL_MS = 120;

export const DEFAULT_BANDPASS_LOW_HZ = 300;
export const DEFAULT_BANDPASS_HIGH_HZ = 3400;
export const DEFAULT_NOISE_FLOOR_MAX = 0.03;
export const DEFAULT_NOISE_FLOOR_TAU_UP_MS = 600;
export const DEFAULT_NOISE_FLOOR_TAU_DOWN_MS = 250;
export const DEFAULT_ONSET_MULTIPLIER = 2.5;
export const DEFAULT_HOLD_MULTIPLIER = 1.5;
export const DEFAULT_HOLD_RATIO = 0.6;
export const DEFAULT_FLOOR_MARGIN = 0.003;
export const DEFAULT_MAX_HOLD_MS = 600;
export const DEFAULT_STATIONARY_NOISE_HOLD_MS = 800;
export const DEFAULT_STATIONARY_STEP_RATIO = 0.08;
export const DEFAULT_STATIONARY_SPREAD_RATIO = 0.12;
export const DEFAULT_STATIONARY_MIN_STEP = 0.0005;
export const DEFAULT_STATIONARY_MIN_SPREAD = 0.001;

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

function validSampleRate(value: number | undefined, fallback: number = DEFAULT_SAMPLE_RATE): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : fallback;
}

interface Biquad {
  b0: number;
  b1: number;
  b2: number;
  a1: number;
  a2: number;
  z1: number;
  z2: number;
}

function makeIdentityBiquad(): Biquad {
  return { b0: 1, b1: 0, b2: 0, a1: 0, a2: 0, z1: 0, z2: 0 };
}

function configureButterworthBiquad(target: Biquad, kind: "highpass" | "lowpass", cutoffHz: number, sampleRate: number): void {
  const rate = validSampleRate(sampleRate);
  // If the lowpass cutoff sits near or above Nyquist (e.g. 8 kHz stream),
  // bypass it rather than warping the speech band downward.
  if (kind === "lowpass" && cutoffHz >= rate * 0.45) {
    target.b0 = 1;
    target.b1 = 0;
    target.b2 = 0;
    target.a1 = 0;
    target.a2 = 0;
    target.z1 = 0;
    target.z2 = 0;
    return;
  }
  const clampedHz = Math.min(cutoffHz, rate * 0.4);
  const w0 = (2 * Math.PI * clampedHz) / rate;
  const cosW0 = Math.cos(w0);
  const alpha = Math.sin(w0) / (2 * Math.SQRT1_2); // Q = 1/sqrt(2): 2nd-order Butterworth
  const invA0 = 1 / (1 + alpha);
  if (kind === "highpass") {
    const halfOnePlusCos = (1 + cosW0) * 0.5;
    target.b0 = halfOnePlusCos * invA0;
    target.b1 = -(1 + cosW0) * invA0;
    target.b2 = halfOnePlusCos * invA0;
  } else {
    const halfOneMinusCos = (1 - cosW0) * 0.5;
    target.b0 = halfOneMinusCos * invA0;
    target.b1 = (1 - cosW0) * invA0;
    target.b2 = halfOneMinusCos * invA0;
  }
  target.a1 = -2 * cosW0 * invA0;
  target.a2 = (1 - alpha) * invA0;
  target.z1 = 0;
  target.z2 = 0;
}

export interface SpeechBandFilter {
  computeRms(samples: Float32Array, sampleRate?: number): number;
  computeDetectionRms(samples: Float32Array, sampleRate?: number): number;
  reset(): void;
  getSampleRate(): number;
}

// createSpeechBandFilter builds a detection-only cascaded 2nd-order Butterworth
// bandpass (300-3400 Hz) using Direct Form II Transposed biquads. All state
// lives in two preallocated biquad records for zero-allocation hot-path use.
export function createSpeechBandFilter(initialSampleRate = DEFAULT_SAMPLE_RATE): SpeechBandFilter {
  let configuredRate = 0;
  const hp = makeIdentityBiquad();
  const lp = makeIdentityBiquad();

  function configure(rate: number): void {
    const normalized = validSampleRate(rate);
    if (normalized === configuredRate) return;
    configuredRate = normalized;
    configureButterworthBiquad(hp, "highpass", DEFAULT_BANDPASS_LOW_HZ, normalized);
    configureButterworthBiquad(lp, "lowpass", DEFAULT_BANDPASS_HIGH_HZ, normalized);
  }

  configure(initialSampleRate);

  function reset(): void {
    hp.z1 = 0;
    hp.z2 = 0;
    lp.z1 = 0;
    lp.z2 = 0;
  }

  function run(samples: Float32Array, rate: number | undefined, boundByRaw: boolean): number {
    if (typeof rate === "number" && Number.isFinite(rate) && rate > 0) configure(rate);
    if (samples.length === 0) return 0;
    const hb0 = hp.b0, hb1 = hp.b1, hb2 = hp.b2, ha1 = hp.a1, ha2 = hp.a2;
    const lb0 = lp.b0, lb1 = lp.b1, lb2 = lp.b2, la1 = lp.a1, la2 = lp.a2;
    let hz1 = hp.z1, hz2 = hp.z2;
    let lz1 = lp.z1, lz2 = lp.z2;
    let bandSum = 0;
    let rawSum = 0;
    for (let i = 0; i < samples.length; i++) {
      const raw = samples[i] ?? 0;
      const x = Number.isFinite(raw) ? raw : 0;
      if (boundByRaw) rawSum += x * x;
      const hpOut = hb0 * x + hz1;
      hz1 = hb1 * x - ha1 * hpOut + hz2;
      hz2 = hb2 * x - ha2 * hpOut;
      const lpOut = lb0 * hpOut + lz1;
      lz1 = lb1 * hpOut - la1 * lpOut + lz2;
      lz2 = lb2 * hpOut - la2 * lpOut;
      bandSum += lpOut * lpOut;
    }
    hp.z1 = hz1;
    hp.z2 = hz2;
    lp.z1 = lz1;
    lp.z2 = lz2;
    // Bounding by raw frame energy prevents filter ring-down from a loud
    // previous frame from making a silent frame look active.
    const effectiveSum = boundByRaw ? Math.min(rawSum, bandSum) : bandSum;
    return Math.sqrt(effectiveSum / samples.length);
  }

  return {
    computeRms: (samples, rate) => run(samples, rate, false),
    computeDetectionRms: (samples, rate) => run(samples, rate, true),
    reset,
    getSampleRate: () => configuredRate,
  };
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
  const baseThreshold = positive(opts.rmsSpeechThreshold, DEFAULT_RMS_SPEECH_THRESHOLD);
  const preRollMs = positive(opts.preRollMs, DEFAULT_PRE_ROLL_MS);
  const floorMargin = Math.min(DEFAULT_FLOOR_MARGIN, baseThreshold * 0.2);
  const maxNoiseFloor = Math.max(DEFAULT_NOISE_FLOOR_MAX, baseThreshold * 2);

  let sampleRate = validSampleRate(opts.sampleRate);
  const bandFilter = createSpeechBandFilter(sampleRate);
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
  let subOnsetHoldMs = 0;
  let flushed = false;
  // Conservative 0 init keeps PTT start lenient so immediate first syllables are
  // never dropped while non-speech EMA adapts upward to steady background noise.
  let noiseFloor = 0;
  let stationaryMean = 0;
  let stationaryMin = 0;
  let stationaryMax = 0;
  let stationaryMs = 0;

  const msToSamples = (ms: number): number => Math.ceil((ms * sampleRate) / 1000);

  function updateNoiseFloor(bandRms: number, frameMs: number): void {
    const target = Math.min(bandRms, maxNoiseFloor);
    const tauMs = target > noiseFloor ? DEFAULT_NOISE_FLOOR_TAU_UP_MS : DEFAULT_NOISE_FLOOR_TAU_DOWN_MS;
    const alpha = 1 - Math.exp(-frameMs / tauMs);
    noiseFloor = Math.min(maxNoiseFloor, Math.max(0, noiseFloor + alpha * (target - noiseFloor)));
  }

  function resetStationaryNoise(bandRms: number, ms: number): void {
    stationaryMean = bandRms;
    stationaryMin = bandRms;
    stationaryMax = bandRms;
    stationaryMs = ms;
  }

  function updateStationaryNoise(bandRms: number, frameMs: number): void {
    if (bandRms > maxNoiseFloor) {
      resetStationaryNoise(0, 0);
      return;
    }
    if (stationaryMs === 0) {
      resetStationaryNoise(bandRms, frameMs);
      return;
    }
    const nextMin = Math.min(stationaryMin, bandRms);
    const nextMax = Math.max(stationaryMax, bandRms);
    const maxSpread = Math.max(DEFAULT_STATIONARY_MIN_SPREAD, stationaryMean * DEFAULT_STATIONARY_SPREAD_RATIO);
    const maxStep = Math.max(DEFAULT_STATIONARY_MIN_STEP, stationaryMean * DEFAULT_STATIONARY_STEP_RATIO);
    if (nextMax - nextMin > maxSpread || Math.abs(bandRms - stationaryMean) > maxStep) {
      // Dynamic soft speech varies across syllables; reset the stationary window.
      resetStationaryNoise(bandRms, frameMs);
      return;
    }
    stationaryMin = nextMin;
    stationaryMax = nextMax;
    stationaryMs += frameMs;
    const alpha = 1 - Math.exp(-frameMs / 300);
    stationaryMean += alpha * (bandRms - stationaryMean);
  }

  function clearActive(): void {
    active = [];
    activeSamples = 0;
    hasSpeech = false;
    speechMs = 0;
    trailingSilenceMs = 0;
    subOnsetHoldMs = 0;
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
    // Sidechain-only speech-band RMS: raw `samples` stays untouched for WAV output.
    const bandRms = bandFilter.computeDetectionRms(samples, sampleRate);
    updateStationaryNoise(bandRms, frameMs);
    const onsetThreshold = Math.max(baseThreshold, noiseFloor * DEFAULT_ONSET_MULTIPLIER + floorMargin);
    const holdThreshold = Math.max(baseThreshold * DEFAULT_HOLD_RATIO, noiseFloor * DEFAULT_HOLD_MULTIPLIER + floorMargin);
    // Bound sub-onset hysteresis so steady post-speech background in [hold, onset)
    // cannot latch speech until max_duration, while brief soft endings stay held.
    const canHold = hasSpeech && subOnsetHoldMs < DEFAULT_MAX_HOLD_MS;
    const speech = bandRms >= (canHold ? holdThreshold : onsetThreshold);
    if (bandRms >= onsetThreshold) {
      subOnsetHoldMs = 0;
    } else if (speech) {
      subOnsetHoldMs += frameMs;
    }
    if (!speech) {
      updateNoiseFloor(bandRms, frameMs);
    } else if (stationaryMs > DEFAULT_STATIONARY_NOISE_HOLD_MS) {
      // Sustained low-variance energy <= maxNoiseFloor is steady ambient noise
      // (e.g. cold-start 0.020 fan noise), not dynamic speech: learn the floor.
      updateNoiseFloor(stationaryMean, frameMs);
    }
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
    noiseFloor = 0;
    resetStationaryNoise(0, 0);
    bandFilter.reset();
    clearActive();
    preRoll = { frames: [], samples: 0 };
    raw = { frames: [], samples: 0 };
    flushed = false;
  }

  return { pushFrame, flushTail, reset, getSeq: () => seq };
}
