// Injected clocks let tests prove pacing and the absence of hidden timers.
export interface Clock {
  now(): number;
  request(callback: (time: number) => void): number;
  cancel(id: number): void;
  timeout(callback: () => void, delay: number): number;
  clear(id: number): void;
}
export function createScheduler(clock: Clock, draw: (now: number) => void, idle: () => boolean) {
  let frame = 0, timer = 0, running = false, reduced = false, last = -Infinity;
  function stop() {
    running = false;
    if (frame) clock.cancel(frame);
    if (timer) clock.clear(timer);
    frame = timer = 0;
    last = -Infinity;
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
    if (now - last + 0.01 >= interval) {
      // Keep the cadence phase: rounded rAF timestamps (33.3 vs 33.333ms)
      // otherwise discard a fraction each draw and repeatedly skip a whole frame.
      // Missed slots advance the clock without a catch-up rendering burst.
      last += Math.max(1, Math.floor((now - last + 0.01) / interval)) * interval;
      draw(now);
    }
    schedule();
  }
  return {
    stop,
    refresh(visible: boolean, reducedMotion: boolean, force = false) {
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
    },
    get fps() { return running && !reduced ? (idle() ? 6 : 30) : 0; },
  };
}
