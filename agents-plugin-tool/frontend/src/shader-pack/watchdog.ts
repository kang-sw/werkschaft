export const WATCHDOG_SLOW_MS = 200;
export const WATCHDOG_SLOW_FRAMES = 3;
export const WATCHDOG_QUERY_COUNT = 4;
export const WATCHDOG_RESTORE_WINDOW_MS = 60000;

interface TimerExtension { TIME_ELAPSED_EXT: number; GPU_DISJOINT_EXT: number }
interface Sample { query: WebGLQuery; pending: boolean; extra: number; budget: number; serial: number }
export interface WatchdogHooks {
  quarantine(reason: "slow-frames" | "context-loss"): void;
  measured(milliseconds: number, budget: number): void;
}

/** Four reusable queries, FIFO asynchronous result reads, no synchronous GPU
 * fences. Disjoint intervals discard every pending sample. Pool saturation
 * skips timing; the serial gap breaks the consecutive-frame slow streak.
 * Hook cost is retained with its query, never added again at result time. */
export function createFrameWatchdog(gl: WebGL2RenderingContext, now: () => number, hooks: WatchdogHooks) {
  let revision: string | null = null, lost = false, blocked = false, initialized = false;
  let extension: TimerExtension | null = null, active: Sample | null = null;
  const pool: Sample[] = [];
  let slow = 0, serial = 0, lastMeasured = 0, restoreAt: number | null = null;
  function counters() { slow = serial = lastMeasured = 0; restoreAt = null; }
  function discard() { for (const sample of pool) sample.pending = false; active = null; slow = 0; lastMeasured = serial; }
  function stop() {
    if (blocked) return;
    // Retire the bounded pool before publishing quarantine. The stopped host
    // then performs no query calls, including during teardown.
    if (!lost) for (const sample of pool) gl.deleteQuery(sample.query);
    pool.length = 0; active = null; extension = null; initialized = false; blocked = true;
  }
  function initialize() {
    if (initialized) return;
    initialized = true;
    extension = gl.getExtension("EXT_disjoint_timer_query_webgl2") as TimerExtension | null;
    if (!extension) return;
    for (let i = 0; i < WATCHDOG_QUERY_COUNT; i++) {
      const query = gl.createQuery();
      if (!query) break;
      pool.push({ query, pending: false, extra: 0, budget: 0, serial: 0 });
    }
    if (!pool.length) extension = null;
  }
  function measure(ms: number, budget: number, sequence: number) {
    if (sequence !== lastMeasured + 1) slow = 0;
    lastMeasured = sequence;
    slow = ms > WATCHDOG_SLOW_MS ? slow + 1 : 0;
    if (slow >= WATCHDOG_SLOW_FRAMES) {
      stop(); hooks.quarantine("slow-frames"); return;
    }
    hooks.measured(ms, budget);
  }
  function poll(): boolean {
    if (!extension) return true;
    if (gl.getParameter(extension.GPU_DISJOINT_EXT)) { discard(); return false; }
    for (;;) {
      let oldest: Sample | null = null;
      for (const sample of pool) if (sample.pending && (!oldest || sample.serial < oldest.serial)) oldest = sample;
      if (!oldest || !gl.getQueryParameter(oldest.query, gl.QUERY_RESULT_AVAILABLE)) return true;
      const ms = Number(gl.getQueryParameter(oldest.query, gl.QUERY_RESULT)) / 1e6 + oldest.extra;
      oldest.pending = false;
      measure(ms, oldest.budget, oldest.serial);
      if (blocked) return false;
    }
  }
  return {
    bind(identity: string | null) {
      if (identity === revision) return;
      revision = identity; counters(); discard();
      if (revision && !lost && !blocked) initialize();
    },
    begin(budget: number) {
      if (!revision || lost || blocked) return;
      initialize(); const valid = poll();
      if (blocked) return;
      serial++;
      if (!extension || !valid) return;
      active = null;
      for (const sample of pool) if (!sample.pending) { active = sample; break; }
      if (active) { active.serial = serial; active.budget = budget; gl.beginQuery(extension.TIME_ELAPSED_EXT, active.query); }
    },
    end(wallMilliseconds: number, extra: number, budget: number) {
      if (!revision || lost || blocked) return;
      if (extension) {
        if (active) {
          gl.endQuery(extension.TIME_ELAPSED_EXT);
          active.extra = extra; active.pending = true; active = null;
        }
      } else measure(wallMilliseconds, budget, serial);
    },
    quarantine: stop,
    contextLost() {
      if (lost) return;
      lost = true; active = null; pool.length = 0; extension = null; initialized = false; slow = 0;
      if (revision && restoreAt !== null && now() - restoreAt <= WATCHDOG_RESTORE_WINDOW_MS) {
        stop(); hooks.quarantine("context-loss");
      }
    },
    contextRestored() {
      if (!lost) return;
      lost = false;
      if (revision) { restoreAt = now(); if (!blocked) initialize(); }
    },
    reset() { blocked = false; counters(); discard(); if (revision && !lost) initialize(); },
    dispose() {
      if (!lost && !blocked) for (const sample of pool) gl.deleteQuery(sample.query);
      pool.length = 0; active = null; revision = null;
    },
  };
}
