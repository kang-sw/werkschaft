import assert from "node:assert/strict";
import { test } from "node:test";

import { MAX_PENDING_BYTES, MAX_PENDING_CHUNKS, composeTranscript, createUploadQueue, isQueueCancelledError } from "./queue.ts";
import type { QueueSnapshot, UploadChunkFn, UploadItem, UploadResult } from "./queue.ts";
import {
  DEFAULT_RMS_SPEECH_THRESHOLD,
  DEFAULT_SILENCE_THRESHOLD_MS,
  MAX_SILENCE_THRESHOLD_MS,
  MIN_SILENCE_THRESHOLD_MS,
  clampSilenceThresholdMs,
  computeRms,
  createSilenceSegmenter,
  createSpeechBandFilter,
} from "./segmenter.ts";
import type { SealedAudioChunk, SilenceSegmenterOptions } from "./segmenter.ts";
import { encodeWavPCM16 } from "./wav.ts";

// 16kHz, 1600-sample frames: every frame is exactly 100ms.
const RATE = 16000;
const FRAME = 1600;
const tone = (freqHz: number, rms: number, sampleRate = RATE, len = Math.round(sampleRate * 0.1), phaseOffset = 0): Float32Array => {
  const out = new Float32Array(len);
  const peak = rms * Math.SQRT2;
  for (let i = 0; i < len; i++) out[i] = peak * Math.sin((2 * Math.PI * freqHz * (phaseOffset + i)) / sampleRate);
  return out;
};
const speech = (amp = 0.1): Float32Array => tone(1000, amp);
const silence = (): Float32Array => new Float32Array(FRAME);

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

// Drains every pending microtask and promise continuation (no wall clock).
const settle = (): Promise<void> => new Promise((resolve) => setImmediate(resolve));

function segmenter(opts: SilenceSegmenterOptions = {}) {
  const sealed: SealedAudioChunk[] = [];
  const seg = createSilenceSegmenter({ sampleRate: RATE, preRollMs: 0, ...opts, onChunk: (c) => sealed.push(c) });
  const push = (frames: Float32Array[]): void => {
    for (const f of frames) seg.pushFrame(f, RATE);
  };
  return { seg, sealed, push };
}

const repeat = (n: number, make: () => Float32Array): Float32Array[] => Array.from({ length: n }, make);

// ---------------------------------------------------------------- WAV

test("encodeWavPCM16 writes a mono 16-bit RIFF header and clamped samples", async () => {
  const blob = encodeWavPCM16([new Float32Array([0.5, -0.5]), new Float32Array([2, -2, 0])], 22050);
  assert.equal(blob.type, "audio/wav");
  assert.equal(blob.size, 44 + 5 * 2);
  const view = new DataView(await blob.arrayBuffer());
  const ascii = (off: number) => String.fromCharCode(...[0, 1, 2, 3].map((i) => view.getUint8(off + i)));
  assert.equal(ascii(0), "RIFF");
  assert.equal(view.getUint32(4, true), 36 + 10);
  assert.equal(ascii(8), "WAVE");
  assert.equal(ascii(12), "fmt ");
  assert.equal(view.getUint32(16, true), 16);
  assert.equal(view.getUint16(20, true), 1);
  assert.equal(view.getUint16(22, true), 1);
  assert.equal(view.getUint32(24, true), 22050);
  assert.equal(view.getUint32(28, true), 44100);
  assert.equal(view.getUint16(32, true), 2);
  assert.equal(view.getUint16(34, true), 16);
  assert.equal(ascii(36), "data");
  assert.equal(view.getUint32(40, true), 10);
  const samples = [0, 1, 2, 3, 4].map((i) => view.getInt16(44 + i * 2, true));
  assert.deepEqual(samples, [16383, -16384, 32767, -32768, 0]);
});

test("encodeWavPCM16 defaults the sample rate and encodes an empty chunk list", async () => {
  const view = new DataView(await encodeWavPCM16([], 0).arrayBuffer());
  assert.equal(view.byteLength, 44);
  assert.equal(view.getUint32(24, true), 16000);
  assert.equal(view.getUint32(40, true), 0);
});

// ---------------------------------------------------------------- segmenter

test("clampSilenceThresholdMs clamps to 200..3000 and defaults invalid input", () => {
  assert.equal(DEFAULT_SILENCE_THRESHOLD_MS, 500);
  assert.equal(MIN_SILENCE_THRESHOLD_MS, 200);
  assert.equal(MAX_SILENCE_THRESHOLD_MS, 3000);
  for (const bad of [undefined, null, "", "abc", Number.NaN, Number.POSITIVE_INFINITY, {}, true]) {
    assert.equal(clampSilenceThresholdMs(bad), 500, String(bad));
  }
  assert.equal(clampSilenceThresholdMs(50), 200);
  assert.equal(clampSilenceThresholdMs(-10), 200);
  assert.equal(clampSilenceThresholdMs(99999), 3000);
  assert.equal(clampSilenceThresholdMs(750.6), 751);
  assert.equal(clampSilenceThresholdMs("1200"), 1200);
});

test("computeRms measures frame energy", () => {
  assert.equal(computeRms(new Float32Array()), 0);
  assert.equal(computeRms(silence()), 0);
  assert.ok(Math.abs(computeRms(new Float32Array(FRAME).fill(0.1)) - 0.1) < 1e-6);
  assert.ok(Math.abs(computeRms(speech(0.1)) - 0.1) < 1e-6);
  assert.ok(Math.abs(computeRms(new Float32Array([1, -1, 1, -1])) - 1) < 1e-9);
});

test("speech followed by the silence threshold seals one chunk with pre-roll", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500, preRollMs: 120 });
  push(repeat(3, silence));
  push(repeat(4, () => speech()));
  push(repeat(4, silence));
  assert.equal(sealed.length, 0, "400ms of silence is under the 500ms threshold");
  push([silence()]);
  assert.equal(sealed.length, 1);
  const chunk = sealed[0]!;
  assert.equal(chunk.reason, "silence");
  assert.equal(chunk.seq, 0);
  assert.equal(chunk.sampleRate, RATE);
  // Two 100ms pre-roll frames cover the 120ms window, then 4 speech + 5 silence.
  assert.equal(chunk.chunks.length, 2 + 4 + 5);
  assert.equal(chunk.sampleCount, 11 * FRAME);
  assert.equal(chunk.durationMs, 1100);
  assert.equal(seg.getSeq(), 1);
});

test("a speech frame inside the pause restarts the silence count", () => {
  const { sealed, push } = segmenter({ silenceThresholdMs: 500 });
  push(repeat(3, () => speech()));
  push(repeat(4, silence));
  push([speech()]);
  push(repeat(4, silence));
  assert.equal(sealed.length, 0);
  push([silence()]);
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.chunks.length, 3 + 4 + 1 + 5);
});

test("the segmenter clamps its silence threshold", () => {
  const low = segmenter({ silenceThresholdMs: 50 });
  low.push(repeat(3, () => speech()));
  low.push([silence()]);
  assert.equal(low.sealed.length, 0, "50ms clamps up to 200ms");
  low.push([silence()]);
  assert.equal(low.sealed.length, 1);

  const high = segmenter({ silenceThresholdMs: 10000 });
  high.push(repeat(3, () => speech()));
  high.push(repeat(29, silence));
  assert.equal(high.sealed.length, 0, "10s clamps down to 3s");
  high.push([silence()]);
  assert.equal(high.sealed.length, 1);
});

test("a click shorter than minSpeechMs is discarded without an empty chunk", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500, minSpeechMs: 250 });
  push([speech(0.5)]);
  push(repeat(5, silence));
  assert.equal(sealed.length, 0);
  assert.equal(seg.getSeq(), 0);
  push(repeat(3, () => speech()));
  push(repeat(5, silence));
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.seq, 0);
  assert.equal(sealed[0]!.chunks.length, 3 + 5);
});

test("continuous speech seals at maxChunkMs", () => {
  const { sealed, push } = segmenter({ maxChunkMs: 1000 });
  push(repeat(25, () => speech()));
  assert.deepEqual(
    sealed.map((c) => [c.seq, c.reason, c.chunks.length]),
    [
      [0, "max_duration", 10],
      [1, "max_duration", 10],
    ],
  );
});

test("the default ~25s ceiling flushes pause-free speech", () => {
  const { sealed, push } = segmenter();
  push(repeat(249, () => speech()));
  assert.equal(sealed.length, 0);
  push([speech()]);
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.reason, "max_duration");
  assert.equal(sealed[0]!.durationMs, 25000);
});

test("release on the silence boundary does not extract a duplicate tail", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  push(repeat(4, () => speech()));
  push(repeat(5, silence));
  assert.equal(sealed.length, 1);
  assert.equal(seg.flushTail(), null);
  assert.equal(seg.getSeq(), 1);
});

test("release before the boundary flushes the tail once", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  push(repeat(4, () => speech()));
  push(repeat(5, silence));
  push(repeat(3, () => speech()));
  push(repeat(4, silence));
  const tail = seg.flushTail();
  assert.ok(tail);
  assert.equal(tail.reason, "flush");
  assert.equal(tail.seq, 1);
  assert.equal(tail.chunks.length, 7);
  assert.equal(sealed.length, 1, "flushTail returns the tail instead of calling onChunk");
  assert.equal(seg.flushTail(), null, "a second flush extracts nothing");
  assert.equal(seg.getSeq(), 2);
});

test("a short pause-free utterance flushes once on release", () => {
  const { seg, sealed, push } = segmenter();
  push(repeat(6, () => speech()));
  const tail = seg.flushTail();
  assert.ok(tail);
  assert.equal(tail.seq, 0);
  assert.equal(tail.reason, "flush");
  assert.equal(tail.sampleCount, 6 * FRAME);
  assert.equal(sealed.length, 0);
  assert.equal(seg.flushTail(), null);
});

test("a quiet microphone below the RMS threshold still yields one chunk on release", () => {
  const { seg, sealed, push } = segmenter();
  push(repeat(10, () => speech(0.005)));
  assert.equal(sealed.length, 0);
  const tail = seg.flushTail();
  assert.ok(tail);
  assert.equal(tail.reason, "flush");
  assert.equal(tail.seq, 0);
  assert.equal(tail.sampleCount, 10 * FRAME);
  assert.equal(seg.flushTail(), null);
});

test("the quiet fallback skips pure silence, empty sessions and later chunks", () => {
  const empty = segmenter();
  assert.equal(empty.seg.flushTail(), null);
  const zeros = segmenter();
  zeros.push(repeat(5, silence));
  assert.equal(zeros.seg.flushTail(), null);
  const after = segmenter({ silenceThresholdMs: 500 });
  after.push(repeat(4, () => speech()));
  after.push(repeat(5, silence));
  after.push(repeat(5, () => speech(0.005)));
  assert.equal(after.seg.flushTail(), null, "quiet frames after a sealed chunk are trailing noise");
});

test("the quiet fallback window stays bounded by maxChunkMs", () => {
  const { seg, push } = segmenter({ maxChunkMs: 1000 });
  push(repeat(30, () => speech(0.005)));
  const tail = seg.flushTail();
  assert.ok(tail);
  assert.ok(tail.sampleCount <= 11 * FRAME, `kept ${tail.sampleCount} samples`);
  assert.ok(tail.sampleCount >= 10 * FRAME);
});

test("reset clears sequence and buffers", () => {
  const { seg, sealed, push } = segmenter();
  push(repeat(4, () => speech()));
  push(repeat(5, silence));
  push(repeat(2, () => speech()));
  seg.reset();
  assert.equal(seg.getSeq(), 0);
  assert.equal(seg.flushTail(), null);
  assert.equal(sealed.length, 1);
});

test("speech-band filter rejects 60Hz/100Hz hum and high-frequency hiss at 16kHz and 48kHz while passing speech", () => {
  for (const sampleRate of [16000, 48000]) {
    const filter = createSpeechBandFilter(sampleRate);
    // Warm up one frame so step transient settles, then measure steady-state attenuation.
    const hum60 = tone(60, 0.2, sampleRate);
    filter.computeRms(hum60, sampleRate);
    assert.ok(filter.computeRms(hum60, sampleRate) < 0.012, `60Hz hum rejected at ${sampleRate}Hz`);

    filter.reset();
    const hum100 = tone(100, 0.1, sampleRate);
    filter.computeRms(hum100, sampleRate);
    assert.ok(filter.computeRms(hum100, sampleRate) < 0.013, `100Hz hum rejected at ${sampleRate}Hz`);

    filter.reset();
    const hissHz = sampleRate === 16000 ? 7000 : 12000;
    const hiss = tone(hissHz, 0.12, sampleRate);
    filter.computeRms(hiss, sampleRate);
    assert.ok(filter.computeRms(hiss, sampleRate) < 0.013, `${hissHz}Hz hiss rejected at ${sampleRate}Hz`);

    filter.reset();
    const voice = tone(1000, 0.1, sampleRate);
    const voiceBandRms = filter.computeRms(voice, sampleRate);
    assert.ok(voiceBandRms > 0.09, `1kHz speech passes nearly unattenuated at ${sampleRate}Hz (got ${voiceBandRms})`);
  }
});

test("low-frequency hum and high-frequency hiss do not trigger speech and raw PCM stays untouched", async () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500, preRollMs: 120 });

  // Strong 60Hz hum + 100Hz rumble + 7kHz hiss without speech-band energy stay non-speech.
  push(repeat(6, () => tone(60, 0.2)));
  push(repeat(6, () => tone(100, 0.1)));
  push(repeat(6, () => tone(7000, 0.12)));
  assert.equal(sealed.length, 0);

  // Mix 60Hz hum (0.15 RMS) with 1kHz speech (0.08 RMS) and snapshot exact raw PCM.
  const mixedFrames: Float32Array[] = [];
  const snapshots: Float32Array[] = [];
  for (let n = 0; n < 4; n++) {
    const hum = tone(60, 0.15);
    const voice = tone(1000, 0.08);
    const frame = new Float32Array(FRAME);
    for (let i = 0; i < FRAME; i++) frame[i] = hum[i]! + voice[i]!;
    mixedFrames.push(frame);
    snapshots.push(new Float32Array(frame));
  }
  push(mixedFrames);
  push(repeat(5, () => tone(60, 0.15)));
  assert.equal(sealed.length, 1);

  // Pre-roll kept 2 frames of 7kHz hiss, followed by 4 mixed frames and 5 hum frames.
  const chunk = sealed[0]!;
  assert.equal(chunk.chunks.length, 2 + 4 + 5);
  for (let idx = 0; idx < 4; idx++) {
    const emitted = chunk.chunks[2 + idx]!;
    assert.equal(emitted, mixedFrames[idx], "frame reference is preserved without copying");
    assert.deepEqual(Array.from(emitted), Array.from(snapshots[idx]!), "raw PCM samples are never mutated by sidechain DSP");
  }
  const wav = encodeWavPCM16(chunk.chunks, chunk.sampleRate);
  assert.equal(wav.size, 44 + chunk.sampleCount * 2);
  assert.equal(seg.flushTail(), null);
});

test("adaptive ambient noise floor rejects fan noise fluctuations while segmenting speech and recovers downward", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });

  // Steady 0.011 speech-band fan noise for 1.5s adapts the EMA noise floor upward.
  push(repeat(15, () => tone(1000, 0.011)));
  // Noise spikes to 0.020 (above fixed 0.015 baseline!) are rejected by the adapted onset threshold.
  push(repeat(4, () => tone(1000, 0.020)));
  assert.equal(sealed.length, 0);

  // Real speech at 0.08 segments cleanly and seals back into 0.011 fan noise without stalling.
  push(repeat(4, () => tone(1000, 0.08)));
  push(repeat(5, () => tone(1000, 0.011)));
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.reason, "silence");

  // Long quiet period decays the noise floor back down so softer speech triggers again.
  push(repeat(20, silence));
  push(repeat(4, () => tone(1000, 0.018)));
  push(repeat(5, silence));
  assert.equal(sealed.length, 2);
  assert.equal(seg.getSeq(), 2);
});

test("continuous loud speech never drags the noise floor up to swallow soft speech", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  // 4 seconds of continuous loud speech, then a dip into softer speech (0.022), then silence.
  push(repeat(40, () => tone(1000, 0.25)));
  push(repeat(6, () => tone(1000, 0.022)));
  push(repeat(5, silence));
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.chunks.length, 40 + 6 + 5);
  assert.equal(seg.flushTail(), null);
});

test("hysteresis holds soft speech endings and mid-sentence dips without premature splits", () => {
  const { sealed, push } = segmenter({ silenceThresholdMs: 500 });
  // Speech onset at 0.08, then 600ms soft ending at 0.011 (below 0.015 onset, above 0.009 hold).
  push(repeat(4, () => tone(1000, 0.08)));
  push(repeat(6, () => tone(1000, 0.011)));
  assert.equal(sealed.length, 0, "soft ending stays in speech past 500ms without splitting");

  // True silence for 500ms seals the entire utterance as one chunk.
  push(repeat(5, silence));
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.reason, "silence");
  assert.equal(sealed[0]!.chunks.length, 4 + 6 + 5);
});

test("lenient PTT start captures immediate first-syllable speech on frame 0", () => {
  const { sealed, push } = segmenter({ silenceThresholdMs: 500, minSpeechMs: 250 });
  // Immediate moderately soft first syllable right after PTT press (no warmup silence).
  push(repeat(3, () => tone(1000, DEFAULT_RMS_SPEECH_THRESHOLD + 0.003)));
  push(repeat(5, silence));
  assert.equal(sealed.length, 1);
  assert.equal(sealed[0]!.chunks.length, 8, "all 3 immediate speech frames plus 5 silence frames are captured");
});

test("explicit rmsSpeechThreshold scales baseline onset/hold thresholds and reset clears filter/floor state", () => {
  const high = segmenter({ rmsSpeechThreshold: 0.05, silenceThresholdMs: 500 });
  high.push(repeat(4, () => tone(1000, 0.04)));
  high.push(repeat(5, silence));
  assert.equal(high.sealed.length, 0, "0.04 stays below explicit 0.05 baseline");

  high.push(repeat(4, () => tone(1000, 0.07)));
  high.push(repeat(4, () => tone(1000, 0.035))); // 0.035 >= 0.05 * 0.6 = 0.03 hold
  assert.equal(high.sealed.length, 0, "hold threshold scales with rmsSpeechThreshold");
  high.push(repeat(5, silence));
  assert.equal(high.sealed.length, 1);

  // Switching sampleRate mid-stream reconfigures the bandpass cleanly; reset restores clean state.
  const dyn = createSilenceSegmenter({ sampleRate: 16000, preRollMs: 0, silenceThresholdMs: 500 });
  dyn.pushFrame(tone(1000, 0.1, 48000), 48000);
  dyn.pushFrame(tone(1000, 0.1, 48000), 48000);
  dyn.pushFrame(tone(1000, 0.1, 48000), 48000);
  dyn.reset();
  assert.equal(dyn.getSeq(), 0);
  assert.equal(dyn.flushTail(), null);
});

test("post-speech steady sub-onset background (0.011 RMS) does not lock hold threshold and seals cleanly", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  // Immediate PTT speech with zero prior calibration, followed by steady 0.011 RMS background.
  push(repeat(4, () => tone(1000, 0.08)));
  push(repeat(15, () => tone(1000, 0.011)));
  assert.equal(sealed.length, 1, "seals cleanly on silence instead of stalling until max_duration");
  assert.equal(sealed[0]!.reason, "silence");
  // Continuing 0.011 background after sealing remains silent, and a second utterance seals in 500ms.
  push(repeat(10, () => tone(1000, 0.011)));
  assert.equal(sealed.length, 1);
  push(repeat(4, () => tone(1000, 0.08)));
  push(repeat(5, () => tone(1000, 0.011)));
  assert.equal(sealed.length, 2);
  assert.equal(sealed[1]!.reason, "silence");
  assert.equal(seg.flushTail(), null);
});

test("cold-start steady elevated ambient noise (0.020 RMS) adapts floor while louder speech segments cleanly", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  // Cold-start steady 0.020 RMS fan noise with zero prior calibration.
  push(repeat(25, () => tone(1000, 0.020)));
  const countAfterWarmup = sealed.length;
  // Continued 0.020 RMS ambient noise must not stay latched in continuous speech or emit further chunks.
  push(repeat(30, () => tone(1000, 0.020)));
  assert.equal(sealed.length, countAfterWarmup, "no phantom chunks once cold-start 0.020 floor adapts");

  // Louder speech (0.08 RMS) on top of steady 0.020 RMS background still segments cleanly.
  push(repeat(4, () => tone(1000, 0.08)));
  push(repeat(5, () => tone(1000, 0.020)));
  assert.equal(sealed.length, countAfterWarmup + 1);
  assert.equal(sealed.at(-1)!.reason, "silence");
  assert.equal(sealed.at(-1)!.chunks.length, 9);
  assert.equal(seg.flushTail(), null);
});

test("cold-start steady ambient noise with +/-3% jitter (0.0194..0.0206 RMS) still adapts floor", () => {
  const { seg, sealed, push } = segmenter({ silenceThresholdMs: 500 });
  const jitter = [0.0194, 0.0203, 0.0198, 0.0206, 0.0196, 0.0204];
  for (let i = 0; i < 25; i++) seg.pushFrame(tone(1000, jitter[i % jitter.length]!), RATE);
  const countAfterWarmup = sealed.length;
  for (let i = 0; i < 30; i++) seg.pushFrame(tone(1000, jitter[i % jitter.length]!), RATE);
  assert.equal(sealed.length, countAfterWarmup, "jittered 0.020 ambient floor stays silent once adapted");

  push(repeat(4, () => tone(1000, 0.08)));
  for (let i = 0; i < 5; i++) seg.pushFrame(tone(1000, jitter[i % jitter.length]!), RATE);
  assert.equal(sealed.length, countAfterWarmup + 1);
  assert.equal(sealed.at(-1)!.reason, "silence");
  assert.equal(sealed.at(-1)!.chunks.length, 9);
  assert.equal(seg.flushTail(), null);
});

test("dynamic alternating soft speech (0.018/0.024 RMS) is never swallowed as stationary noise", () => {
  // Variant 1: immediate PTT start (no warmup).
  const v1Sealed: SealedAudioChunk[] = [];
  const v1 = createSilenceSegmenter({ minSpeechMs: 250, silenceThresholdMs: 500, onChunk: (c) => v1Sealed.push(c) });
  for (let i = 0; i < 40; i++) v1.pushFrame(tone(1000, i % 2 === 0 ? 0.018 : 0.024), RATE);
  for (let i = 0; i < 5; i++) v1.pushFrame(silence(), RATE);
  assert.equal(v1Sealed.length, 1, "all 40 alternating frames stay in one chunk");
  assert.equal(v1Sealed[0]!.reason, "silence");
  assert.equal(v1Sealed[0]!.durationMs, 4500);
  assert.equal(v1Sealed[0]!.sampleCount, 45 * FRAME);
  assert.equal(v1.flushTail(), null);

  // Variant 2: 1s silence warmup before alternating soft speech.
  const v2Sealed: SealedAudioChunk[] = [];
  const v2 = createSilenceSegmenter({ minSpeechMs: 250, silenceThresholdMs: 500, onChunk: (c) => v2Sealed.push(c) });
  for (let i = 0; i < 10; i++) v2.pushFrame(silence(), RATE);
  for (let i = 0; i < 40; i++) v2.pushFrame(tone(1000, i % 2 === 0 ? 0.018 : 0.024), RATE);
  for (let i = 0; i < 5; i++) v2.pushFrame(silence(), RATE);
  assert.equal(v2Sealed.length, 1, "all 40 alternating frames survive after silence warmup");
  assert.equal(v2Sealed[0]!.reason, "silence");
  // Default 120ms pre-roll keeps 200ms (2 frames) of warmup zeros + 40 speech + 5 trailing zeros.
  assert.equal(v2Sealed[0]!.durationMs, 4700);
  assert.equal(v2Sealed[0]!.sampleCount, 47 * FRAME);
  assert.equal(v2.flushTail(), null);
});

// ---------------------------------------------------------------- queue

interface UploadCall {
  item: UploadItem;
  signal: AbortSignal | undefined;
  onPartial: (chunkPartial: string) => void;
  d: Deferred<UploadResult>;
}

function uploader() {
  const calls: UploadCall[] = [];
  let inFlight = 0;
  let maxInFlight = 0;
  const upload: UploadChunkFn = (item, signal, onPartial) => {
    const d = deferred<UploadResult>();
    inFlight++;
    maxInFlight = Math.max(maxInFlight, inFlight);
    calls.push({ item, signal, onPartial, d });
    return d.promise.finally(() => {
      inFlight--;
    });
  };
  return {
    calls,
    upload,
    maxInFlight: () => maxInFlight,
    seqs: () => calls.map((c) => c.item.seq),
  };
}

const blobOf = (bytes: number): Blob => new Blob([new Uint8Array(bytes)]);

function queueHarness(extra: { maxChunks?: number; maxBytes?: number } = {}) {
  const up = uploader();
  const previews: string[] = [];
  const errors: unknown[] = [];
  const saturations: QueueSnapshot[] = [];
  const queue = createUploadQueue({
    uploadChunk: up.upload,
    onPreview: (t) => previews.push(t),
    onError: (err) => errors.push(err),
    onSaturated: (snap) => saturations.push(snap),
    ...extra,
  });
  let seq = 0;
  const add = (bytes = 10) => queue.enqueue({ seq: seq++, blob: blobOf(bytes) });
  return { up, previews, errors, saturations, queue, add };
}

test("composeTranscript joins settled parts and the active delta with single spaces", () => {
  const parts = ["  hello ", "", " world"];
  assert.equal(composeTranscript(parts), "hello world");
  assert.equal(composeTranscript(parts, "  more  "), "hello world more");
  assert.equal(composeTranscript(parts, "   "), "hello world");
  assert.equal(composeTranscript([], " solo "), "solo");
  assert.equal(composeTranscript([]), "");
  assert.deepEqual(parts, ["  hello ", "", " world"], "inputs are never mutated");
});

test("uploads run strictly head-of-line in sequence order", async () => {
  const { up, queue, add, previews } = queueHarness();
  add();
  add();
  add();
  assert.equal(up.calls.length, 1, "one request in flight");
  for (const [i, word] of ["one", "two", "three"].entries()) {
    up.calls[i]!.d.resolve({ text: ` ${word} ` });
    await settle();
  }
  assert.deepEqual(up.seqs(), [0, 1, 2]);
  assert.equal(up.maxInFlight(), 1);
  assert.deepEqual(previews, ["one", "one two", "one two three"]);
  assert.equal(queue.hasPending(), false);
  assert.equal(queue.hasSettled(), true);
  assert.deepEqual(await queue.finish(), { text: "one two three" });
});

test("streamed deltas compose onto the settled prefix without rewriting it", async () => {
  const { up, queue, add, previews } = queueHarness();
  add();
  add();
  up.calls[0]!.onPartial("hel");
  up.calls[0]!.onPartial("hello wor");
  up.calls[0]!.d.resolve({ text: "hello world" });
  await settle();
  up.calls[1]!.onPartial("foo");
  up.calls[1]!.onPartial("foo bar");
  assert.equal(queue.getSettledText(), "hello world");
  up.calls[1]!.d.resolve({ text: "foo bar." });
  await settle();
  assert.deepEqual(previews, ["hel", "hello wor", "hello world", "hello world foo", "hello world foo bar", "hello world foo bar."]);
  // A late delta from a finished chunk must not reach the preview.
  up.calls[0]!.onPartial("stale");
  assert.equal(previews.length, 6);
});

test("a mid-recording failure pauses and retains later chunks in order; retry resumes there", async () => {
  const { up, queue, add, errors } = queueHarness();
  add();
  up.calls[0]!.d.resolve({ text: "one" });
  await settle();
  add();
  const boom = new Error("upload failed");
  up.calls[1]!.d.reject(boom);
  await settle();
  assert.equal(queue.isPaused(), true);
  assert.equal(queue.getLastError(), boom);
  assert.deepEqual(errors, [boom]);
  assert.deepEqual(add(), { accepted: true, saturated: false });
  assert.deepEqual(add(), { accepted: true, saturated: false });
  assert.equal(up.calls.length, 2, "nothing advances past the failed chunk");
  assert.equal(queue.snapshot().pendingCount, 3);
  await assert.rejects(queue.finish(), (err) => err === boom);
  assert.equal(queue.snapshot().pendingCount, 3, "finish keeps the failed tail for retry");

  const retried = queue.retry();
  assert.equal(queue.isPaused(), false);
  for (const word of ["two", "three", "four"]) {
    up.calls.at(-1)!.d.resolve({ text: word });
    await settle();
  }
  assert.deepEqual(await retried, { text: "one two three four" });
  assert.deepEqual(up.seqs(), [0, 1, 1, 2, 3], "seq 0 settled once; retry starts at seq 1");
});

test("a failure while finish waits rejects it and keeps every chunk", async () => {
  const { up, queue, add } = queueHarness();
  add();
  add();
  const finished = queue.finish();
  const boom = new Error("network");
  up.calls[0]!.d.reject(boom);
  await assert.rejects(finished, (err) => err === boom);
  assert.equal(queue.snapshot().pendingCount, 2);
  const retried = queue.retry();
  up.calls[1]!.d.resolve({ text: "a" });
  await settle();
  up.calls[2]!.d.resolve({ text: "b" });
  assert.deepEqual(await retried, { text: "a b" });
  assert.deepEqual(up.seqs(), [0, 0, 1]);
});

test("keepSettled returns the settled text and drops the failed tail", async () => {
  const { up, queue, add } = queueHarness();
  add();
  up.calls[0]!.d.resolve({ text: "kept" });
  await settle();
  add();
  add();
  up.calls[1]!.d.reject(new Error("fail"));
  await settle();
  assert.deepEqual(queue.keepSettled(), { text: "kept" });
  assert.equal(queue.hasPending(), false);
  assert.equal(queue.getSettledText(), "");
  assert.equal(queue.hasSettled(), false);
  assert.equal(queue.isPaused(), false);
  assert.equal(queue.getLastError(), null);
});

test("keepSettled aborts an in-flight upload and ignores its late result", async () => {
  const { up, queue, add, previews } = queueHarness();
  add();
  up.calls[0]!.d.resolve({ text: "first" });
  await settle();
  add();
  const waiting = queue.finish();
  const signal = up.calls[1]!.signal;
  assert.ok(signal);
  assert.deepEqual(queue.keepSettled(), { text: "first" });
  assert.equal(signal.aborted, true);
  await assert.rejects(waiting, (err) => isQueueCancelledError(err));
  up.calls[1]!.d.resolve({ text: "late" });
  await settle();
  assert.deepEqual(previews, ["first"]);
});

test("cancel aborts the in-flight signal and clears every buffer", async () => {
  const { up, queue, add, previews, errors } = queueHarness();
  add();
  up.calls[0]!.d.resolve({ text: "gone" });
  await settle();
  add();
  add();
  const finished = queue.finish();
  const signal = up.calls[1]!.signal;
  queue.cancel();
  assert.equal(signal?.aborted, true);
  await assert.rejects(finished, (err) => isQueueCancelledError(err));
  assert.deepEqual(queue.snapshot(), { settledText: "", settledCount: 0, pendingCount: 0, pendingBytes: 0, saturated: false, paused: false });
  up.calls[1]!.d.reject(new Error("aborted"));
  await settle();
  assert.deepEqual(errors, [], "an aborted upload after cancel is not an error");
  assert.deepEqual(previews, ["gone"]);
  assert.equal(up.calls.length, 2);
  assert.deepEqual(add(), { accepted: false, saturated: false });
  await assert.rejects(queue.finish(), (err) => isQueueCancelledError(err));
  await assert.rejects(queue.retry(), (err) => isQueueCancelledError(err));
});

test("cancel without a waiter raises no unhandled rejection", async () => {
  const { up, queue, add } = queueHarness();
  add();
  queue.cancel();
  up.calls[0]!.d.resolve({ text: "x" });
  await settle();
  assert.equal(queue.getSettledText(), "");
});

test("the 16-chunk cap saturates once, never breaches, and drains cleanly", async () => {
  assert.equal(MAX_PENDING_CHUNKS, 16);
  const { up, queue, add, saturations } = queueHarness();
  let maxPending = 0;
  for (let i = 0; i < 15; i++) {
    assert.deepEqual(add(), { accepted: true, saturated: false });
    maxPending = Math.max(maxPending, queue.snapshot().pendingCount);
  }
  assert.deepEqual(add(), { accepted: true, saturated: true });
  assert.equal(saturations.length, 1);
  assert.equal(saturations[0]!.pendingCount, 16);
  assert.deepEqual(add(), { accepted: false, saturated: true });
  assert.equal(saturations.length, 1, "onSaturated fires once");
  maxPending = Math.max(maxPending, queue.snapshot().pendingCount);
  assert.equal(maxPending, 16);
  const drained = queue.finish();
  for (let i = 0; i < 16; i++) {
    up.calls[i]!.d.resolve({ text: `w${i}` });
    await settle();
  }
  const { text } = await drained;
  assert.equal(text.split(" ").length, 16);
  assert.deepEqual(up.seqs(), Array.from({ length: 16 }, (_, i) => i));
});

test("the 16-MiB cap refuses a chunk that would breach it, then falls back to failure", async () => {
  assert.equal(MAX_PENDING_BYTES, 16 * 1024 * 1024);
  const MiB = 1024 * 1024;
  const { up, queue, add, saturations } = queueHarness();
  assert.deepEqual(add(6 * MiB), { accepted: true, saturated: false });
  assert.deepEqual(add(6 * MiB), { accepted: true, saturated: false });
  assert.deepEqual(add(6 * MiB), { accepted: false, saturated: true });
  assert.equal(saturations.length, 1);
  assert.equal(queue.snapshot().pendingBytes, 12 * MiB);
  const drained = queue.finish();
  up.calls[0]!.d.resolve({ text: "first" });
  await settle();
  const boom = new Error("late failure");
  up.calls[1]!.d.reject(boom);
  await assert.rejects(drained, (err) => err === boom);
  assert.equal(queue.snapshot().pendingBytes, 6 * MiB);
  const retried = queue.retry();
  up.calls[2]!.d.resolve({ text: "second" });
  assert.deepEqual(await retried, { text: "first second" });
});

test("reaching the byte cap exactly saturates after accepting", () => {
  const { queue, add, saturations } = queueHarness({ maxBytes: 100 });
  assert.deepEqual(add(50), { accepted: true, saturated: false });
  assert.deepEqual(add(50), { accepted: true, saturated: true });
  assert.equal(saturations.length, 1);
  assert.equal(queue.isSaturated(), true);
});

test("finish on an empty queue resolves immediately with the settled text", async () => {
  const { queue } = queueHarness();
  assert.deepEqual(await queue.finish(), { text: "" });
  assert.equal(queue.hasSettled(), false);
});
