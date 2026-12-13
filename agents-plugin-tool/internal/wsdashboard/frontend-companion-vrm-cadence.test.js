const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-stage.js"), "utf8");
// Exercise the shipped scheduler and render gate, with the expensive pose/render
// work replaced by a counter. Timers run after their deadline; rAF runs only at
// the next display opportunity, never synchronously in the timer callback.
// schedule() closes over the stage's activity lease and its frame accounting;
// the slice runs without them, so the harness declares the no-lease fallback
// (`stageLease = null`) unless a test installs an always-active lease stub.
const scheduler = "let stageLease = typeof leaseStub === 'undefined' ? null : leaseStub, accounted = 0;\n" +
  "function accountFrames() { accounted++; }\n" +
  source.slice(source.indexOf("    function schedule() {"), source.indexOf("    const stopAway ="));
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
        leaseStub: { sync() {}, isActive: () => true },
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

const signalsSource = fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-stage-signals.js"), "utf8");
const rigSource = fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-vrm.js"), "utf8");
const governor = source.slice(source.indexOf("      const breakoutActive ="), source.indexOf("      const minInterval ="));
const loopMethod = rigSource.slice(rigSource.indexOf("      isClipLoopActive() {"), rigSource.indexOf("      isClipOneShotActive() {"));

test("typing edges and active loops preserve 30fps with a 90s true idle window", () => {
  let now = 0, clip = null, speaking = false;
  const S = { lastVrmActivityAt: 0, state: {}, posture: {}, knockFxLayer: { children: [] } };
  const context = vm.createContext({ S, C: {}, performance: { now: () => now },
    clipRt: { getState: () => clip }, markVrmActivity() { S.lastVrmActivityAt = now; },
    VRM_IDLE_AFTER_MS: Number(signalsSource.match(/VRM_IDLE_AFTER_MS = (\d+)/)[1]),
    VRM_BREAKOUT_FPS: 60, VRM_ACTIVE_FPS: 30, VRM_IDLE_FPS: 6 });
  vm.runInContext("S.rig = { " + loopMethod + " isSpeaking: () => false };", context);
  S.rig.isSpeaking = () => speaking;
  const tick = ms => { now = ms; vm.runInContext("{ " + governor + " }", context); return S.vrmTargetFps; };
  assert.equal(context.VRM_IDLE_AFTER_MS, 90000);
  for (const ms of [5000, 60000, 89999]) assert.equal(tick(ms), 30);
  assert.equal(tick(90000), 6);
  S.state.input = { typing: { active: true } };
  assert.equal(tick(100000), 30);
  assert.equal(tick(300000), 30);
  S.state.input.typing.active = false;
  assert.equal(tick(389999), 30);
  assert.equal(tick(390000), 6);
  for (const key of ["phone_browse", "phone_typing", "laptop_work", "laptop_thinking", "coffee_sip"]) {
    clip = { layers: [{ clip: "std:motion/" + key, loop: true, weight: 1 }] };
    assert.equal(tick(now + 100000), 30, key);
  }
  for (const key of ["idle", "idle_relaxed", "sleepy", "sleepy_deep"]) {
    clip = { layers: [{ clip: "std:motion/" + key, loop: true, weight: 1 }] };
    assert.equal(tick(now + 90000), 6, key);
  }
  clip = { layers: [{ clip: "phone_browse", loop: true, weight: 1, finished: true }] };
  assert.equal(tick(now + 100000), 6);
  clip = null;
  speaking = true;
  assert.equal(tick(now + 100), 30);
  speaking = false;
  assert.equal(tick(now + 100000), 30, "speech end refreshes activity");
  assert.equal(tick(now + 89999), 30);
  assert.equal(tick(now + 1), 6);
});

test("scheduler stops for invisible stages", () => {
  for (const reason of ["document", "rail", "context", "character"]) {
    const S = { lastVrmRenderAt: 0, doc: { hidden: reason === "document" },
      vrmRailVisible: reason !== "rail", characterHidden: reason === "character",
      rig: { isContextLost: () => reason === "context" } };
    const context = vm.createContext({ S, C: {}, cancel: { signal: {} }, isVrm: () => true,
      requestAnimationFrame() { assert.fail("unexpected frame"); },
      setTimeout() { assert.fail("unexpected timer"); } });
    vm.runInContext(scheduler + "\nschedule();", context);
  }
});

function resolvedInputCadence() {
  let now = 0;
  const snapshot = active => ({ activity: "idle", routeKind: "session", landmarks: {}, events: [],
    input: { typing: { active, source: "browser", surface: "main-composer", lastTypedMs: now } } });
  const S = { lastVrmActivityAt: 0, now: 0, state: snapshot(false), posture: { activity: "idle" },
    knockFxLayer: { children: [] }, marks: {}, guards: {}, pairs: { clear() {}, observe() { return false; } },
    runner: { fire() {}, reset() {} }, doc: {},
    railEvents: { posture: () => ({ activity: "idle" }) } };
  const C = { own: (o, k) => o?.[k], record: v => !!v && typeof v === "object",
    clamp: (v, a, b) => Math.min(b, Math.max(a, v)) };
  const context = vm.createContext({ S, C, window: { WsCompanion: C,
    WsShell: { companionContext: () => snapshot(false) } }, performance: { now: () => now },
    clipRt: { getState: () => ({ layers: [{ clip: "std:motion/idle", loop: true, weight: 1 }] }) },
    markVrmActivity() { S.lastVrmActivityAt = now; },
    VRM_IDLE_AFTER_MS: 90000, VRM_BREAKOUT_FPS: 60, VRM_ACTIVE_FPS: 30, VRM_IDLE_FPS: 6 });
  for (const name of ["state-machine-input", "state-machine", "stage-signals"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-" + name + ".js"), "utf8"), context);
  }
  vm.runInContext("S.rig = { " + loopMethod + " };", context);
  const signals = C.stageSignals.create(S, { isVrm: () => true,
    markVrmActivity: context.markVrmActivity, schedule() {}, requestPack() {}, invalidated() {}, reportFocus() {} });
  const tick = ms => { now = ms; vm.runInContext("{ " + governor + " }", context); return S.vrmTargetFps; };
  return { S, C, context, signals, tick, snapshot };
}

test("Messenger reportInput keeps resting clip active without repeated edges", () => {
  const { C, tick } = resolvedInputCadence();
  assert.equal(tick(90000), 6);
  C.stateMachine.reportInput({ typing: { active: true, source: "browser", surface: "companion-messenger" } }, { emit: true });
  assert.equal(tick(90001), 30);
  assert.equal(tick(300000), 30);
  C.stateMachine.reportInput({ typing: { active: false, source: "browser", surface: "companion-messenger" } }, { emit: true });
  assert.equal(tick(389999), 30);
  assert.equal(tick(390000), 6);
});

for (const reset of [false, true]) {
  test("inactive snapshot clears typing after " + (reset ? "route reset" : "frame reveal"), () => {
    const { S, signals, tick, snapshot } = resolvedInputCadence();
    signals.context(snapshot(true), {});
    assert.equal(tick(300000), 30);
    if (reset) signals.reset("r2", false);
    else signals.context(snapshot(false), {});
    assert.equal(tick(389999), 30);
    assert.equal(tick(390000), 6);
    assert.equal(S.vrmIdleMode, true);
  });
}

test("frame reset preserves active Messenger typing until its own inactive report", () => {
  const { C, signals, tick, snapshot } = resolvedInputCadence();
  signals.context(snapshot(true), {});
  tick(100000);
  C.stateMachine.reportInput({ typing: { active: true, source: "browser", surface: "companion-messenger" } });
  signals.reset("r2", false);
  signals.context(snapshot(false), {});
  assert.equal(tick(300000), 30);
  C.stateMachine.reportInput({ typing: { active: false, source: "browser", surface: "companion-messenger" } });
  assert.equal(tick(390000), 6);
});

test("detaching resets input ordering before the next direct report", () => {
  const { C, S, signals, tick, snapshot } = resolvedInputCadence();
  for (let i = 0; i < 8; i++) {
    signals.context(snapshot(i % 2 === 1), {});
    tick(i * 100);
  }
  C.stateMachine.detach();
  C.stateMachine.inputState(S);
  C.stateMachine.reportInput({ typing: { active: false, source: "browser", surface: "main-composer" } });
  assert.equal(tick(90700), 6);
});
