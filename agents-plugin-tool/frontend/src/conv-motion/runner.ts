// Frame-loop driver for the conversation-motion core, shared by the local
// main-thread port and a worker host. The scheduler is injected, so the same
// cadence runs on window frames or on a worker's frame source:
//   - bursts (strokes, butterflies, rings, sparks) step every display frame;
//   - the thinking cloud / tool sway alone rasters at 15 fps and sleeps on a
//     timer between frames;
//   - the loop stops as soon as nothing animates or a gate closes (hidden,
//     reduced motion, disabled, stale, conversation not shown), so a hidden
//     surface runs zero ticks;
//   - the first step after a long wait is clamped (clampWakeDelta), never a
//     catch-up burst.
// Loop transitions are reported as { type: "loop" } outbound messages so the
// adapter can mirror them into its activity lease.
import { clampWakeDelta } from "../lib/activity-lease.ts";
import type { ConvMotionCore } from "./core.ts";
import type { ConvMotionLoopRate, ConvMotionOutbound } from "./protocol.ts";

/** Raster cadence while only the 15 fps runner animates. */
export const SLOW_FRAME_MS = 1000 / 15;
/** Largest simulated step (s): a resumed loop never replays the gap. */
export const MAX_STEP_MS = 80;
const MIN_STEP_S = 0.001;
const FIRST_STEP_S = 1 / 60;

export interface ConvMotionScheduler {
  requestFrame(cb: (ts: number) => void): number;
  cancelFrame(id: number): void;
  setTimeout(cb: () => void, ms: number): unknown;
  clearTimeout(id: unknown): void;
  now(): number;
}

export interface ConvMotionRunnerOptions {
  scheduler: ConvMotionScheduler;
  core: ConvMotionCore;
  emit?: ((msg: ConvMotionOutbound) => void) | null;
  /** Runs at the start of every frame before the step (dirty-only geometry reads in local mode). */
  beforeFrame?: (() => void) | null;
}

export interface ConvMotionRunnerState {
  rafId: number;
  /** A frame is requested (independent of the id the frame source returned). */
  armed: boolean;
  timerPending: boolean;
  active: boolean;
  rate: ConvMotionLoopRate;
  frames: number;
  draws: number;
}

export interface ConvMotionRunner {
  /** Starts or stops the loop for the core's current state; urgent drops a pending slow-rate wait. */
  sync(urgent?: boolean): void;
  /** Synchronous single step (tests and previews); stops the loop when nothing animates. */
  manual(dt: number): void;
  stop(): void;
  state(): ConvMotionRunnerState;
}

export function createConvMotionRunner(opts: ConvMotionRunnerOptions): ConvMotionRunner {
  const scheduler = opts.scheduler;
  const core = opts.core;
  const emit = typeof opts.emit === "function" ? opts.emit : () => {};
  const beforeFrame = typeof opts.beforeFrame === "function" ? opts.beforeFrame : () => {};

  let rafId = 0;
  // A requested frame counts as running even when the frame source returns
  // id 0 (stubbed sources do); rafId is kept only for cancellation.
  let armed = false;
  let frameTimer: unknown = 0;
  let lastTs = 0;
  let lastDrawKey = "";
  let reported: { active: boolean; rate: ConvMotionLoopRate } = { active: false, rate: "idle" };
  let frames = 0, draws = 0;

  function running(): boolean { return armed || !!frameTimer; }

  function requestTick(): void {
    armed = true;
    rafId = scheduler.requestFrame(tick);
  }

  function report(): void {
    const active = running();
    const rate: ConvMotionLoopRate = !active ? "idle" : core.highFps() ? "fast" : "slow";
    if (active === reported.active && rate === reported.rate) return;
    reported = { active, rate };
    emit({ type: "loop", active, rate });
  }

  function stop(): void {
    if (frameTimer) { scheduler.clearTimeout(frameTimer); frameTimer = 0; }
    if (rafId) scheduler.cancelFrame(rafId);
    rafId = 0;
    armed = false;
    lastTs = 0;
    lastDrawKey = "";
    core.clearSurface();
    // A stop always announces the idle loop, so the adapter re-hides the
    // overlay even when no frame was running.
    reported = { active: false, rate: "idle" };
    emit({ type: "loop", active: false, rate: "idle" });
  }

  function live(): boolean { return core.canAnimate() && core.hasActiveWork(); }

  function tick(ts: number): void {
    rafId = 0;
    armed = false;
    if (!live()) {
      stop();
      return;
    }
    frames++;
    const nowT = typeof ts === "number" && ts > 0 ? ts : scheduler.now();
    const dt = lastTs > 0 ? Math.max(MIN_STEP_S, clampWakeDelta(nowT - lastTs, MAX_STEP_MS) / 1000) : FIRST_STEP_S;
    lastTs = nowT;
    beforeFrame();
    core.step(dt);

    const drawKey = core.drawKey(nowT);
    if (drawKey !== lastDrawKey) {
      lastDrawKey = drawKey;
      draws++;
      core.render();
    }

    if (live()) {
      if (core.highFps()) {
        requestTick();
      } else {
        // Sleep between low-rate frames; message syncs must keep this deadline.
        frameTimer = scheduler.setTimeout(() => {
          frameTimer = 0;
          if (live()) requestTick();
          else stop();
          report();
        }, Math.max(0, SLOW_FRAME_MS - (scheduler.now() - nowT)));
      }
      report();
    } else {
      stop();
    }
  }

  function sync(urgent?: boolean): void {
    if (urgent && frameTimer) { scheduler.clearTimeout(frameTimer); frameTimer = 0; }
    if (!live()) {
      stop();
      return;
    }
    if (!armed && !frameTimer) {
      lastTs = 0;
      requestTick();
    }
    report();
  }

  function manual(dt: number): void {
    if (!live()) { stop(); return; }
    beforeFrame();
    core.step(dt);
    draws++;
    core.render();
    if (!core.hasActiveWork()) stop();
  }

  function state(): ConvMotionRunnerState {
    return { rafId, armed, timerPending: !!frameTimer, active: reported.active, rate: reported.rate, frames, draws };
  }

  return { sync, manual, stop, state };
}
