const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-stage.js"), "utf8");
// Exercise the shipped scheduler and render gate, with the expensive pose/render
// work replaced by a counter. Timers run after their deadline; rAF runs only at
// the next display opportunity, never synchronously in the timer callback.
const scheduler = source.slice(source.indexOf("    function schedule() {"), source.indexOf("    const stopAway ="));
const cadence = source.slice(source.indexOf("      const minInterval = 1000 / targetFps;"),
  source.indexOf("      S.lastVrmRenderAt = stamp;") + "      S.lastVrmRenderAt = stamp;".length);

for (const hz of [60, 120]) {
  for (const fps of [6, 30, 60]) {
    test(`VRM ${fps}fps cadence survives late timer delivery on a ${hz}Hz display`, () => {
      let now = 0, id = 0, renders = 0;
      const frames = new Map(), timers = new Map();
      const S = { frame: 0, idleTimer: 0, lastVrmRenderAt: -Infinity, doc: { hidden: false },
        vrmRailVisible: true, vrmBreakoutActive: fps === 60, vrmIdleMode: fps === 6 };
      const context = vm.createContext({
        S, C: { stateMachine: { syncVisibility() {} } }, performance: { now: () => now }, cancel: { signal: { aborted: false } },
        isVrm: () => true, VRM_BREAKOUT_FPS: 60, VRM_ACTIVE_FPS: 30, VRM_IDLE_FPS: 6,
        requestAnimationFrame(fn) { frames.set(++id, fn); return id; },
        setTimeout(fn, delay) { timers.set(++id, { at: now + delay + 0.1, fn }); return id; },
        clearTimeout(key) { timers.delete(key); },
        slowPhase() {}, rendered() { renders++; },
      });
      vm.runInContext(`let frameSlot = -Infinity;
        function animate(stamp) {
          S.frame = 0;
          const targetFps = ${fps}, phaseAt = 0;
          ${cadence}
          rendered();
          schedule();
        }
        ${scheduler}
        schedule();`, context);
      let refresh = 1;
      while (refresh <= hz * 10) {
        const displayAt = refresh * 1000 / hz;
        const next = [...timers].sort((a, b) => a[1].at - b[1].at)[0];
        if (next && next[1].at < displayAt) {
          now = next[1].at;
          timers.delete(next[0]);
          next[1].fn();
          continue;
        }
        now = displayAt;
        const batch = [...frames.values()];
        frames.clear();
        for (const fn of batch) fn(now);
        refresh++;
      }
      assert.ok(Math.abs(renders - fps * 10) <= 2, `rendered ${renders}, expected ~${fps * 10}`);
      assert.equal(fps === 60 ? timers.size : frames.size, 0, "only the selected scheduling phase remains pending");
    });
  }
}
