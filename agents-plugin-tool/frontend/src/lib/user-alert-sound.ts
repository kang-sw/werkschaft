export interface AudioParamLike {
  setValueAtTime(value: number, startTime: number): unknown;
  linearRampToValueAtTime(value: number, endTime: number): unknown;
}

export interface AudioGainNodeLike {
  gain: AudioParamLike;
  connect(destination: unknown): unknown;
  disconnect?(): void;
}

export interface AudioOscillatorNodeLike {
  type: string;
  frequency: AudioParamLike;
  connect(destination: unknown): unknown;
  start(when?: number): void;
  stop(when?: number): void;
  disconnect?(): void;
}

export interface AudioContextLike {
  readonly state: string;
  readonly currentTime: number;
  readonly destination: unknown;
  createOscillator(): AudioOscillatorNodeLike;
  createGain(): AudioGainNodeLike;
  resume(): Promise<void> | void;
  close?(): Promise<void> | void;
}

export interface TimerHost {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
  setInterval(fn: () => void, ms: number): unknown;
  clearInterval(handle: unknown): void;
}


export const ALARM_CADENCE_INTERVAL_MS = 4500;
export const ALARM_AUTO_STOP_MS = 120000;
export const ALARM_MAX_BURSTS = 3;

interface ToneSpec {
  freq: number;
  startOffsetSec: number;
  durationSec: number;
  peakGain: number;
  wave: string;
}

// Soft 2-tone chime (~400ms total duration) for urgency: "normal".
const NORMAL_CHIME_TONES: readonly ToneSpec[] = [
  { freq: 587.33, startOffsetSec: 0.0, durationSec: 0.18, peakGain: 0.14, wave: "sine" },
  { freq: 880.0, startOffsetSec: 0.16, durationSec: 0.24, peakGain: 0.16, wave: "sine" },
];

// Distinct 3-tone cadence (~540ms per burst) repeated every 4.5s for urgency: "alarm".
const ALARM_CADENCE_TONES: readonly ToneSpec[] = [
  { freq: 880.0, startOffsetSec: 0.0, durationSec: 0.15, peakGain: 0.2, wave: "triangle" },
  { freq: 1174.66, startOffsetSec: 0.17, durationSec: 0.15, peakGain: 0.22, wave: "triangle" },
  { freq: 880.0, startOffsetSec: 0.34, durationSec: 0.2, peakGain: 0.22, wave: "triangle" },
];

export function defaultTimers(): TimerHost {
  return {
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
    setInterval: (fn, ms) => globalThis.setInterval(fn, ms),
    clearInterval: (handle) => globalThis.clearInterval(handle as ReturnType<typeof setInterval>),
  };
}

function defaultCreateAudioContext(): AudioContextLike | null {
  const win = globalThis as unknown as {
    AudioContext?: new () => AudioContextLike;
    webkitAudioContext?: new () => AudioContextLike;
  };
  const Ctor = win.AudioContext ?? win.webkitAudioContext;
  if (typeof Ctor !== "function") return null;
  try {
    return new Ctor();
  } catch {
    return null;
  }
}

function defaultRegisterGestureUnlock(onGesture: () => void): () => void {
  const doc = typeof document !== "undefined" ? document : null;
  if (!doc) return () => {};
  const events = ["pointerdown", "keydown", "click"] as const;
  let active = true;
  const cleanup = () => {
    if (!active) return;
    active = false;
    for (const ev of events) {
      doc.removeEventListener(ev, handler, true);
    }
  };
  const handler = () => {
    cleanup();
    onGesture();
  };
  for (const ev of events) {
    doc.addEventListener(ev, handler, true);
  }
  return cleanup;
}

export interface AlertSynthesizerOptions {
  createAudioContext?: () => AudioContextLike | null;
  timers?: TimerHost;
  registerGestureUnlock?: (onGesture: () => void) => () => void;
  alarmIntervalMs?: number;
  alarmMaxDurationMs?: number;
  alarmMaxBursts?: number;
}

export interface AlertSynthesizer {
  playNormal(): boolean;
  playAlarm(alertId: string): boolean;
  stop(alertId: string): void;
  stopAll(): void;
  isAlarmPlaying(alertId: string): boolean;
  dispose(): void;
}

export function createAlertSynthesizer(options: AlertSynthesizerOptions = {}): AlertSynthesizer {
  const createCtx = options.createAudioContext ?? defaultCreateAudioContext;
  const timers = options.timers ?? defaultTimers();
  const registerGestureUnlock = options.registerGestureUnlock ?? defaultRegisterGestureUnlock;
  const alarmIntervalMs = options.alarmIntervalMs ?? ALARM_CADENCE_INTERVAL_MS;
  const alarmMaxDurationMs = options.alarmMaxDurationMs ?? ALARM_AUTO_STOP_MS;
  const alarmMaxBursts = Math.max(1, Math.floor(options.alarmMaxBursts ?? ALARM_MAX_BURSTS));

  let ctx: AudioContextLike | null = null;
  let ctxFailed = false;
  let unlockCleanup: (() => void) | null = null;
  let disposed = false;

  interface AlarmRun {
    interval: unknown;
    autoStop: unknown;
    bursts: number;
  }
  const activeAlarms = new Map<string, AlarmRun>();

  function ensureContext(): AudioContextLike | null {
    if (disposed || ctxFailed) return null;
    if (ctx) return ctx;
    try {
      const created = createCtx();
      if (!created) {
        ctxFailed = true;
        return null;
      }
      ctx = created;
      return ctx;
    } catch {
      ctxFailed = true;
      return null;
    }
  }

  function armGestureUnlock(): void {
    if (disposed || unlockCleanup) return;
    unlockCleanup = registerGestureUnlock(() => {
      unlockCleanup = null;
      if (disposed || !ctx) return;
      try {
        const res = ctx.resume();
        void Promise.resolve(res)
          .then(() => {
            if (!disposed && ctx && ctx.state === "running" && activeAlarms.size > 0) {
              scheduleTones(ctx, ALARM_CADENCE_TONES);
            }
          })
          .catch(() => {});
      } catch {
        // Silent visual-only fallback.
      }
    });
  }

  function scheduleTones(audioCtx: AudioContextLike, tones: readonly ToneSpec[]): boolean {
    try {
      const baseTime = audioCtx.currentTime;
      for (const tone of tones) {
        const osc = audioCtx.createOscillator();
        const gain = audioCtx.createGain();
        const start = baseTime + tone.startOffsetSec;
        const attack = Math.min(0.015, tone.durationSec * 0.25);
        const end = start + tone.durationSec;

        osc.type = tone.wave;
        osc.frequency.setValueAtTime(tone.freq, start);

        gain.gain.setValueAtTime(0.0001, start);
        gain.gain.linearRampToValueAtTime(tone.peakGain, start + attack);
        gain.gain.linearRampToValueAtTime(0.0001, end);

        osc.connect(gain);
        gain.connect(audioCtx.destination);
        osc.start(start);
        osc.stop(end + 0.01);
      }
      return true;
    } catch {
      return false;
    }
  }

  function playBurst(tones: readonly ToneSpec[], shouldPlay?: () => boolean): boolean {
    const audioCtx = ensureContext();
    if (!audioCtx) return false;
    if (shouldPlay && !shouldPlay()) return false;
    if (audioCtx.state === "running") {
      return scheduleTones(audioCtx, tones);
    }
    if (audioCtx.state === "suspended") {
      armGestureUnlock();
      try {
        const resumed = audioCtx.resume();
        if (resumed && typeof (resumed as Promise<void>).then === "function") {
          void (resumed as Promise<void>)
            .then(() => {
              if (!disposed && audioCtx.state === "running" && (!shouldPlay || shouldPlay())) {
                scheduleTones(audioCtx, tones);
              }
            })
            .catch(() => {});
          return false;
        }
        if ((audioCtx.state as string) === "running" && (!shouldPlay || shouldPlay())) {
          return scheduleTones(audioCtx, tones);
        }
      } catch {
        // Silent visual-only fallback.
      }
    }
    return false;
  }

  function playNormal(): boolean {
    if (disposed) return false;
    return playBurst(NORMAL_CHIME_TONES);
  }

  function stop(alertId: string): void {
    const run = activeAlarms.get(alertId);
    if (!run) return;
    activeAlarms.delete(alertId);
    timers.clearInterval(run.interval);
    timers.clearTimeout(run.autoStop);
  }

  function stopAll(): void {
    for (const id of Array.from(activeAlarms.keys())) {
      stop(id);
    }
  }

  function playAlarm(alertId: string): boolean {
    if (disposed || !alertId) return false;
    if (activeAlarms.has(alertId)) return true;

    const shouldPlay = () => activeAlarms.has(alertId);
    const interval = timers.setInterval(() => {
      const run = activeAlarms.get(alertId);
      if (disposed || !run) {
        stop(alertId);
        return;
      }
      run.bursts += 1;
      playBurst(ALARM_CADENCE_TONES, shouldPlay);
      if (run.bursts >= alarmMaxBursts) stop(alertId);
    }, alarmIntervalMs);

    const autoStop = timers.setTimeout(() => {
      stop(alertId);
    }, alarmMaxDurationMs);

    activeAlarms.set(alertId, { interval, autoStop, bursts: 1 });
    const playedImmediately = playBurst(ALARM_CADENCE_TONES, shouldPlay);
    if (ctxFailed) {
      stop(alertId);
      return false;
    }
    if (alarmMaxBursts <= 1) stop(alertId);
    return playedImmediately;
  }

  function isAlarmPlaying(alertId: string): boolean {
    return activeAlarms.has(alertId);
  }

  function dispose(): void {
    disposed = true;
    stopAll();
    if (unlockCleanup) {
      unlockCleanup();
      unlockCleanup = null;
    }
    if (ctx && typeof ctx.close === "function") {
      try {
        void Promise.resolve(ctx.close()).catch(() => {});
      } catch {
        // ignore close failure
      }
    }
    ctx = null;
  }

  return {
    playNormal,
    playAlarm,
    stop,
    stopAll,
    isAlarmPlaying,
    dispose,
  };
}
