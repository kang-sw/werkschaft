const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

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
// The shipped animate() guard, frame body, and schedule() between them,
// exercised below with fake rAF/timers (no real clock waits).
const animateLoop = source.slice(source.indexOf("    let compositeBase, compositePatch, compositeBeat, frameSlot = -Infinity;"),
  source.indexOf("    const stopAway ="));
const suspendSource = source.slice(source.indexOf("      onSuspend() {"), source.indexOf("      onActive({ suspendedMs })"));
const activeSource = source.slice(source.indexOf("      onActive({ suspendedMs })"),
  source.indexOf("    });\n    S.stageLease = stageLease;"));
const visibilityRegistration = 'doc.addEventListener("visibilitychange", onStageVisibilityChange, options);';
const visibilitySource = source.slice(source.indexOf("    function onStageVisibilityChange() {"),
  source.indexOf(visibilityRegistration) + visibilityRegistration.length);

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
    vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-" + name + ".js"), context);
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

function animateHarness() {
  let now = 1000, id = 0;
  const frames = new Map(), timers = new Map(), delays = [], logs = [], syncCalls = [];
  const behavior = { failPlace: false, abortDuringPlace: false, throwOnRaf: false, throwOnTimeout: false, placeAttempts: 0 };
  const S = { frame: 0, idleTimer: 0, lastVrmRenderAt: -Infinity, lastVrmActivityAt: 1000, doc: { hidden: false },
    vrmRailVisible: true, characterHidden: false, dirty: false, quipUntil: 0, now: 0, last: 0, viewStart: 0,
    posture: { activity: "idle" }, nextIdle: 45000, alertUntil: -Infinity, state: {}, marks: {}, gaze: { x: 0, y: 0 },
    home: { x: 0, y: 0 }, position: { x: 0, y: 0 }, vw: 800, vh: 600, sessionInactive: false, userAway: false,
    wasVrmSpeaking: false, lastVrmGazeX: 0, lastVrmGazeY: 0, vrmIdleMode: false, vrmBreakoutActive: true, vrmTargetFps: 60,
    knockFxLayer: { children: [] }, timing: { passive: { idle: { ms: 1000 } } }, runner: { tick: () => null },
    rig: { renderer: "vrm", isContextLost: () => false, getBreakoutState: () => ({ active: true }),
      isClipOneShotActive: () => false, isSpeaking: () => false, isClipLoopActive: () => false, getCoLeadState: () => ({}) },
    rafErrorStreak: 0, rafErrorLogged: false };
  const cancel = { signal: { aborted: false } };
  const context = vm.createContext({
    S, cancel, behavior,
    C: { stateMachine: { syncVisibility(s) { syncCalls.push(s); }, composeBeat(s, next) { return next; }, inputState: () => null } },
    performance: { now: () => now }, console: { warn(...args) { logs.push(args); } },
    isVrm: () => true, isModalDimActive: () => false, markVrmActivity() { S.lastVrmActivityAt = now; }, accountFrames() {},
    slowPhase() { return now; }, clamp: (v, a, b) => Math.min(b, Math.max(a, v)),
    reducedMotion: { matches: true }, resetScrollMotion() {}, settleScrollMotion() {}, railVelocity: 0, railAcceleration: 0,
    layoutCtrl: { layout() {}, measureCharacter() {},
      placeCharacter() { behavior.placeAttempts++; if (behavior.abortDuringPlace) cancel.signal.aborted = true; if (behavior.failPlace) throw new Error("place boom"); } },
    signals: { clearDialogue() {}, setBeat() {}, look() {}, effects() {} },
    leaseStub: { sync() {}, isActive: () => true, setResources() {} },
    VRM_BREAKOUT_FPS: 60, VRM_ACTIVE_FPS: 30, VRM_IDLE_FPS: 6, VRM_IDLE_AFTER_MS: 90000,
    requestAnimationFrame(fn) { if (behavior.throwOnRaf) throw new Error("raf boom"); frames.set(++id, fn); return id; },
    cancelAnimationFrame(frameId) { frames.delete(frameId); },
    setTimeout(fn, delay) { if (behavior.throwOnTimeout) throw new Error("timer boom"); delays.push(delay); timers.set(++id, { at: now + delay, fn }); return id; },
    clearTimeout(timerId) { timers.delete(timerId); },
  });
  assert.ok(animateLoop.includes("function noteAnimateError(err)"), "animateLoop slice anchor");
  vm.runInContext("let stageLease = leaseStub;\n" + animateLoop + "\nglobalThis.__animate = animate; globalThis.__schedule = schedule;", context);
  function pumpUntil(condition, maxSteps = 100) {
    for (let step = 0; step < maxSteps && !condition(); step++) {
      const nextTimer = [...timers.entries()].sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (nextTimer) { now = Math.max(now, nextTimer[1].at); timers.delete(nextTimer[0]); nextTimer[1].fn(); continue; }
      if (!frames.size) break;
      now += 20;
      const batch = [...frames.values()]; frames.clear();
      for (const fn of batch) fn(now);
    }
  }
  return { S, cancel, behavior, delays, logs, syncCalls, timers, frames, pumpUntil, animate: context.__animate, schedule: context.__schedule };
}

test("animate failures back off 0/50/250/1000 capped, log once per streak, and reset on a clean frame", () => {
  const h = animateHarness();
  h.behavior.failPlace = true;
  h.schedule();
  h.pumpUntil(() => h.behavior.placeAttempts >= 5);
  assert.equal(h.behavior.placeAttempts, 5);
  assert.deepEqual(h.delays, [0, 50, 250, 1000, 1000]);
  assert.equal(h.logs.length, 1, "one captured-console log per streak");
  assert.match(String(h.logs[0][0]), /companion stage/);
  assert.match(String(h.logs[0][1].message), /place boom/);
  assert.equal(h.S.rafErrorStreak, 5);
  h.behavior.failPlace = false;
  h.pumpUntil(() => h.S.rafErrorStreak === 0);
  assert.equal(h.S.rafErrorLogged, false, "clean frame resets the log latch");
  h.behavior.failPlace = true;
  const before = h.delays.length;
  h.pumpUntil(() => h.behavior.placeAttempts >= 7);
  assert.equal(h.logs.length, 2, "a new streak logs again");
  assert.deepEqual(h.delays.slice(before), [0], "backoff restarts at zero");
});

test("schedule failures inside animate are caught and retried with backoff", () => {
  const h = animateHarness();
  h.behavior.throwOnRaf = true;
  h.animate(1000);
  assert.deepEqual(h.delays, [0]);
  assert.equal(h.logs.length, 1);
  assert.equal(h.S.rafErrorStreak, 1);
  h.pumpUntil(() => h.S.rafErrorStreak >= 2);
  assert.deepEqual(h.delays, [0, 50], "the retry timer guards its own schedule() call");
  assert.equal(h.logs.length, 1);
  h.behavior.throwOnRaf = false;
  h.pumpUntil(() => h.S.rafErrorStreak === 0);
  assert.deepEqual(h.delays, [0, 50]);
});

test("a throwing retry timer is contained in the catch path", () => {
  const h = animateHarness();
  h.behavior.failPlace = true;
  h.behavior.throwOnTimeout = true;
  h.animate(1000);
  assert.equal(h.logs.length, 1);
  assert.equal(h.S.rafErrorStreak, 1);
  assert.equal(h.S.idleTimer, 0);
  assert.deepEqual(h.delays, []);
  h.behavior.throwOnTimeout = false;
  h.animate(1020);
  assert.deepEqual(h.delays, [50]);
  assert.equal(h.logs.length, 1);
  assert.equal(h.S.rafErrorStreak, 2);
});

test("animate failures after teardown schedule no retry", () => {
  const h = animateHarness();
  h.behavior.failPlace = true;
  // Teardown lands during the throwing call itself, so animateFrame reaches
  // placeCharacter (it would otherwise early-return on the aborted signal)
  // and noteAnimateError must then swallow the failure silently.
  h.behavior.abortDuringPlace = true;
  h.animate(1000);
  assert.equal(h.behavior.placeAttempts, 1, "the throwing placeCharacter call ran before teardown");
  assert.equal(h.cancel.signal.aborted, true);
  assert.deepEqual(h.logs, [], "no retry log after teardown");
  assert.equal(h.S.rafErrorStreak, 0);
  assert.deepEqual(h.delays, [], "no retry scheduled after teardown");
  assert.equal(h.timers.size, 0);
  assert.equal(h.frames.size, 0);
});

test("schedule notifies visibility before the inactive-lease return", () => {
  for (const active of [false, true]) {
    const syncCalls = [];
    let frameRequests = 0, timersSet = 0;
    const S = { frame: 0, idleTimer: 0, lastVrmRenderAt: -Infinity, doc: { hidden: false },
      vrmRailVisible: true, characterHidden: false, vrmBreakoutActive: true, vrmIdleMode: false,
      rig: { isContextLost: () => false } };
    const context = vm.createContext({ S, C: { stateMachine: { syncVisibility(s) { syncCalls.push(s); } } },
      performance: { now: () => 0 }, cancel: { signal: { aborted: false } }, isVrm: () => true, animate() {},
      VRM_BREAKOUT_FPS: 60, VRM_ACTIVE_FPS: 30, VRM_IDLE_FPS: 6,
      requestAnimationFrame() { frameRequests++; return 1; },
      setTimeout() { timersSet++; return 1; }, clearTimeout() {},
      leaseStub: { sync() {}, isActive: () => active } });
    vm.runInContext(scheduler + "\nschedule();", context);
    assert.deepEqual(syncCalls, [S]);
    assert.equal(frameRequests, active ? 1 : 0);
    assert.equal(timersSet, 0);
  }
});

test("stage lease suspension notifies visibility and clears pending frame work without waking the loop", () => {
  assert.ok(suspendSource.includes("syncVisibility(S)"), "suspend slice anchor");
  const calls = { sync: [], clearedTimers: [], cancelledFrames: [], resources: null, schedule: 0, railCancelled: 0 };
  let paused = false;
  const S = { frame: 7, idleTimer: 9, rig: { pause() { paused = true; } },
    quipCtrl: { setActive() {} }, alertCtrl: { setActive() {} }, rafErrorStreak: 3, rafErrorLogged: true };
  const context = vm.createContext({ S,
    C: { stateMachine: { syncVisibility(s) { calls.sync.push(s); } } },
    cancelAnimationFrame(frameId) { calls.cancelledFrames.push(frameId); },
    clearTimeout(timerId) { calls.clearedTimers.push(timerId); },
    bindScrollMotion() {}, signals: { setActive() {} }, layoutCtrl: { setActive() {} },
    schedule() { calls.schedule++; },
    railSyncStub: { cancel() { calls.railCancelled++; } },
    stageLease: { setResources(v) { calls.resources = v; } } });
  vm.runInContext("let railSyncFrame = railSyncStub;\nconst handlers = { " + suspendSource + " };\nglobalThis.__onSuspend = handlers.onSuspend;", context);
  context.__onSuspend();
  assert.deepEqual(calls.sync, [S]);
  assert.deepEqual(calls.cancelledFrames, [7]);
  assert.deepEqual(calls.clearedTimers, [9], "a pending backoff retry shares S.idleTimer and is cleared");
  assert.equal(S.frame, 0);
  assert.equal(S.idleTimer, 0);
  assert.equal(paused, true);
  assert.equal(calls.resources.raf, 0);
  assert.equal(calls.resources.timers, 0);
  assert.equal(S.rafErrorStreak, 0);
  assert.equal(S.rafErrorLogged, false);
  assert.equal(calls.schedule, 0, "suspension must not wake the frame loop");
});

test("stage lease resume notifies visibility before scheduling the first frame", () => {
  assert.ok(activeSource.includes("syncVisibility(S)"), "resume slice anchor");
  const calls = { sync: [], order: [], schedule: 0 };
  let resumed = false;
  const S = { quipUntil: 500, rig: { resume() { resumed = true; } }, quipCtrl: { setActive() {} }, alertCtrl: { setActive() {} } };
  const context = vm.createContext({ S,
    C: { stateMachine: { syncVisibility(s) { calls.sync.push(s); calls.order.push("syncVisibility"); } } },
    bindScrollMotion() {}, rail: { querySelector: () => null }, signals: { setActive() {} }, layoutCtrl: { setActive() {} },
    scheduleRailSync() {}, schedule() { calls.schedule++; calls.order.push("schedule"); } });
  vm.runInContext("let railBindDirty = false, railWindowDirty = false;\nconst handlers = { " + activeSource + " };\nglobalThis.__onActive = handlers.onActive;", context);
  context.__onActive({ suspendedMs: 120 });
  assert.deepEqual(calls.sync, [S]);
  assert.deepEqual(calls.order, ["syncVisibility", "schedule"]);
  assert.equal(resumed, true);
  assert.equal(S.quipUntil, 620, "speech deadline is preserved across suspension");
  assert.equal(S.last, 0);
});

test("visibilitychange notifies the state machine and syncs the lease", () => {
  assert.ok(visibilitySource.includes("onStageVisibilityChange"), "visibility slice anchor");
  const calls = { sync: [], resets: 0, leaseSyncs: 0 };
  const listeners = [];
  const S = { doc: { hidden: true } };
  const context = vm.createContext({ S,
    C: { stateMachine: { syncVisibility(s) { calls.sync.push(s); } } },
    resetScrollMotion() { calls.resets++; },
    stageLease: { sync() { calls.leaseSyncs++; } },
    doc: { addEventListener(name, fn) { listeners.push([name, fn]); } }, options: { signal: { aborted: false } } });
  vm.runInContext(visibilitySource, context);
  assert.equal(listeners.length, 1);
  assert.equal(listeners[0][0], "visibilitychange");
  listeners[0][1]();
  S.doc.hidden = false;
  listeners[0][1]();
  assert.equal(calls.resets, 2);
  assert.deepEqual(calls.sync, [S, S]);
  assert.equal(calls.leaseSyncs, 2);
});
