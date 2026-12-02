import { dueSlot } from "../companion-stage/cadence.ts";

// Injected clocks let tests prove pacing and the absence of hidden timers.
export interface Clock {
  now(): number;
  request(callback: (time: number) => void): number;
  cancel(id: number): void;
  timeout(callback: () => void, delay: number): number;
  clear(id: number): void;
}
export function createScheduler(clock: Clock, draw: (now: number) => void, idle: () => boolean) {
  let frame = 0, timer = 0, running = false, reduced = false, last = -Infinity, pending = 0;
  // Scroll-driven draws never exceed ~70/s, even on a 120Hz display.
  const MIN_POKE_MS = 14;
  function stop() {
    running = false;
    if (frame) clock.cancel(frame);
    if (timer) clock.clear(timer);
    if (pending) clock.cancel(pending);
    frame = timer = pending = 0;
    last = -Infinity;
  }
  function pokeFrame() {
    pending = 0;
    if (!running) return;
    const time = clock.now();
    if (Number.isFinite(last) && time - last < MIN_POKE_MS) { pending = clock.request(pokeFrame); return; }
    // Ramp back to the active cadence: drop any idle-length wait before the draw.
    if (timer) { clock.clear(timer); timer = 0; }
    if (frame) { clock.cancel(frame); frame = 0; }
    last = time; draw(time);
    schedule();
  }
  function schedule() {
    if (!running || reduced || frame || timer) return;
    const remaining = 1000 / (idle() ? 6 : 30) - (clock.now() - last);
    if (remaining <= 10) frame = clock.request(tick);
    else timer = clock.timeout(() => { timer = 0; if (running) frame = clock.request(tick); }, remaining - 8);
  }
  function tick(now: number) {
    frame = 0;
    if (!running) return;
    const interval = 1000 / (idle() ? 6 : 30);
    const due = dueSlot(last, now, interval);
    if (due !== null) { last = due; draw(now); }
    schedule();
  }
  function refresh(visible: boolean, reducedMotion: boolean, force = false) {
    if (!visible) { stop(); return; }
    const changed = !running || reduced !== reducedMotion;
    running = true; reduced = reducedMotion;
    if (reduced && (frame || timer)) {
      if (frame) clock.cancel(frame);
      if (timer) clock.clear(timer);
      frame = timer = 0;
    }
    if (force || changed || !Number.isFinite(last)) { last = clock.now(); draw(last); }
    schedule();
  }
  return {
    stop, refresh,
    // Coalesces a burst of scroll/pointer events into one draw per animation
    // frame through the shared scheduler. Falls back to a full refresh when idle.
    poke(reducedMotion: boolean) {
      if (!running) { refresh(true, reducedMotion, true); return; }
      if (pending) return;
      pending = clock.request(pokeFrame);
    },
    // Re-evaluates the cadence after the idle state flipped, without drawing.
    wake() {
      if (!running || reduced || (!frame && !timer)) return;
      if (frame) clock.cancel(frame);
      if (timer) clock.clear(timer);
      frame = timer = 0;
      schedule();
    },
    get fps() { return running && !reduced ? (idle() ? 6 : 30) : 0; },
  };
}
