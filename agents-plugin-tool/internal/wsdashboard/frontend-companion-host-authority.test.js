const assert = require("node:assert/strict");
const test = require("node:test");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");

const source = name => fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8");
const moduleUrl = name => pathToFileURL(path.join(__dirname, "../../frontend/src", name + ".ts")).href;
const response = (status, body = "") => ({ status, ok: status === 200, text: async () => body });
const flush = () => new Promise(resolve => setImmediate(resolve));
const inputs = { anchor() {} };
const clipJson = (key, overrides = {}) => JSON.stringify({ schema: "ws-companion-clip/v2", key, dur: 2, loop: true,
  fade: [0.1, 0.1], steps: [["bone", "head", 5, 0, 0]], ...overrides });

// The sandbox transport is the boundary fake: runner, signals, ownership,
// avatar, props, choreography and the clip engine all execute their real code.
async function hostFixture(t, { mixerState = { base: { clip: "laptop_steady" } }, propsOptions = {} } = {}) {
  let wall = 1000, timerId = 0, started, mixerListener;
  const ready = new Promise(resolve => { started = resolve; });
  const timers = new Map(), requests = [], tapCalls = [], deskLocks = [];
  const doc = { hidden: false, addEventListener() {}, createElement: tag => makeFakeElement(tag, doc) };
  const { C, context } = loadCompanion({
    performance: { now: () => wall },
    setTimeout(fn) { const id = ++timerId; timers.set(id, fn); return id; },
    clearTimeout(id) { timers.delete(id); },
    fetch: async (url, opts) => { requests.push({ url, opts }); return response(200, "export function update() {}"); },
  });
  for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), context);
  const lib = await import(moduleUrl("companion-state-machine"));
  const queued = [];
  let loadedCtx;
  const sandbox = {
    onDiagnostic() {}, state: () => ({ status: "active" }), contract: () => "update", isUpdateActive: () => true,
    queueEvent(ev) { queued.push(ev); }, onMixerState(fn) { mixerListener = fn; return () => {}; },
    onSwapLaptop: () => () => {}, setPaused() {}, async load(opts) { loadedCtx = opts.ctx; return { status: "active" }; },
    startUpdateTicker() { started(); return () => {}; }, dispose() {},
  };
  context.testLib = { ...lib, createSandboxHost: () => sandbox, bindLiveProducers: () => () => {} };
  vm.runInContext(source("state-machine").replace('import("/s/companion-state-machine.mjs")', "Promise.resolve(testLib)"), context);

  // Observe the actual mutable state/props so weights absent from public
  // telemetry (annoyed tap and phone typing) are asserted too.
  let state, props;
  const createState = C.vrmCoLeadState.createState;
  C.vrmCoLeadState.createState = (...args) => (state = createState(...args));
  const createProps = C.vrmCoLeadProps.createCoLeadProps;
  C.vrmCoLeadProps.createCoLeadProps = opts => (props = createProps(opts));
  vm.runInContext(source("vrm-colead"), context);
  const breakout = C.vrmActuators.createBreakoutActuator({ idleRoamInterval: 6 });
  const co = C.createVrmCoLead({ idleRoamInterval: 6, ...propsOptions, breakoutActuator: breakout });
  const rig = { ...co, triggerBreakout: breakout.trigger, resetBreakoutDedupe: breakout.resetBreakoutDedupe,
    setMixerState: (state, allowed) => breakout.consume(state?.breakout, allowed) };
  const pack = { id: "host-authority", rev: "one", renderer: "vrm", stateMachine: { bytes: 1 }, manifest: { notifications: { auto_cues: false }, scenarios: { mailbox_bonk: { disabled: true } } } };
  const S = {
    model: pack, runner: C.scenarioRunner({}), rig, now: wall, doc, activeRid: "session-a",
    vrmRailVisible: true, state: { activity: "idle", routeKind: "session" }, posture: { activity: "idle" },
    guards: {}, lastBusy: wall, dozeWakeUntil: 0, knockTimers: new Set(), size: 160, vrmHeight: 240,
    hit: doc.createElement("div"), knockFxLayer: doc.createElement("div"),
  };
  t.after(() => { C.stateMachine.detach(); co.dispose(); timers.clear(); });
  C.stateMachine.attach(S, pack);
  await ready;
  assert.equal(C.stateMachine.isUpdateActive(), true);
  mixerListener(mixerState);
  const signals = C.stageSignals.create(S, { isVrm: () => true, isModalDimActive: () => false,
    markVrmActivity() {}, schedule() {} });

  const { runtime } = makeFakeVrmRuntime();
  const loaded = await new runtime.GLTFLoader().parseAsync();
  C.vrmPhoneTap = { createPhoneTapArm: () => ({ stats: {}, apply(_vrm, _palm, weight) { tapCalls.push(weight); return true; } }) };
  C.vrmDeskMotion = { createDeskArmLock: () => ({ apply(weight) { deskLocks.push(weight); }, capture() {}, reset() {} }) };
  const avatarState = {
    breakout, vrm: loaded.userData.vrm, runtime, coLead: co, pack, elapsed: 0, gaze: { x: 0, y: 0 },
    rawPose: "stand", activeExpression: "idle", exprCtrl: { setClipTargets() {} },
    vp: { applyBreakoutTransition() {} },
  };
  const avatar = C.vrmAvatar.create({ state: avatarState, readDocRid: () => "" });
  function frame(extra = {}, expression = "idle") {
    wall += 50; S.now = wall;
    avatarState.mixerState = S.mixerState;
    avatarState.activeExpression = expression;
    return avatar.updatePoseAndLook(0.05, { x: 0, y: 0 }, null,
      { playing: S.runner.tick(S.now), ...extra });
  }
  function advance(count = 80, extra, expression) {
    let result;
    for (let i = 0; i < count; i++) result = frame(extra, expression);
    return result;
  }
  return { queued, loadedCtx, C, S, co, state, props, signals, frame, advance, timers, requests, tapCalls, deskLocks,
    setState: next => mixerListener(next) };
}

function assertQuiet(f) {
  for (const key of ["workingWeight", "sleepyWeight", "typingWeight", "glanceWeight", "knockJoltWeight", "annoyedTapWeight",
    "phoneHoldWeight", "phoneTypingWeight", "phoneMerongWeight"]) {
    assert.ok(f.state[key] < 0.001, `${key} stays/damps to zero: ${f.state[key]}`);
  }
  assert.equal(f.state.phoneMode, "desk");
  assert.equal(f.state.breakoutActive, false);
  assert.notEqual(f.co.getCoLeadState().breakout.reason, "rail-alert");
  assert.equal(f.deskLocks.length, 0);
}

test("script base suppresses activity, phone drivers and every breakout while keeping desk reach", async t => {
  const f = await hostFixture(t);
  assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), true);
  for (const expression of ["focused", "idle_doze", "idle"]) {
    const result = f.advance(80, { sessionInactive: true, hover: true }, expression);
    assertQuiet(f);
    assert.ok(result.keyboardW > 0.99, "desk keyboard reach stays active");
    assert.equal(result.phoneHoldW, 0);
  }
  for (const snap of [
    { state: "phone_active", posture: "phone" },
    { state: "laptop_ambient", phoneFaceDown: true },
    { state: "laptop_ambient", unreadAgent: 3 },
  ]) {
    f.co.setPhoneState(snap);
    assert.equal(f.co.getCoLeadState().phoneMode, "desk");
    f.advance(80, { sessionInactive: true });
    assertQuiet(f);
  }
  for (const gesture of ["phone_pickup", "phone_typing", "phone_buzz", "phone_putdown", "phone_merong_facedown",
    "knock_startle", "wakeup_jolt", "annoyed_tap"]) {
    assert.equal(f.co.triggerGesture(gesture), false, gesture);
    f.frame();
    assertQuiet(f);
  }
  assert.equal(f.co.triggerKnock, undefined);
  f.frame();
  assertQuiet(f);
  for (const kind of ["ask.open", "session.error"]) {
    f.signals.fire(kind);
    assert.equal(f.co.getCoLeadState().breakoutActive, false, `${kind}: synchronous admission gate`);
    f.advance(20);
    assertQuiet(f);
  }
  // Six seconds is the configured idle-roam threshold; sample every frame well past it.
  for (let i = 0; i < 200; i++) {
    f.frame();
    assertQuiet(f);
  }
});

test("knock classification, rings, labels and POST survive script base ownership; phone-arm IK remains wired", async t => {
  const f = await hostFixture(t);
  f.advance();
  f.setState({ base: { clip: "laptop_steady" }, expression: "idle_doze" });
  f.signals.knockBody(80, 16);
  const posts = f.requests.filter(r => r.url === "/api/companion/knock");
  assert.equal(posts.length, 1);
  assert.equal(posts[0].opts.method, "POST");
  assert.deepEqual(JSON.parse(JSON.stringify(f.queued.filter(ev => ev.kind === "ui:pointer").at(-1).payload.knock)), JSON.parse(posts[0].opts.body));
  assert.deepEqual(JSON.parse(posts[0].opts.body), { kind: "wakeup_jolt", count: 1 });
  assert.deepEqual(f.S.knockFxLayer.children.map(el => el.className),
    ["ws-knock-ring is-wake", "ws-knock-ring ring-2 is-wake", "ws-knock-word is-wake"]);
  assert.equal(f.S.knockFxLayer.children[2].textContent, "화들짝!");
  assert.equal(f.timers.size, 1);
  // Execute the registered FX completion callback, with no wall-clock sleep.
  for (const callback of f.timers.values()) callback();
  assert.equal(f.S.knockTimers.size, 0);
  assert.ok(f.S.knockFxLayer.children.every(el => el.removed));
  f.setState({ base: { clip: "laptop_steady" }, expression: "idle" });
  const kinds = [];
  for (let i = 0; i < 3; i++) { f.signals.knockBody(80, 16); kinds.push(JSON.parse(f.requests.at(-1).opts.body).kind); }
  assert.deepEqual(kinds, ["knock_startle", "knock_startle", "annoyed_tap"]);
  f.advance();
  assertQuiet(f);
  assert.equal(f.state.phoneTypingWeight, 0, "all automatic drivers leave phone IK inactive");
  assert.ok(f.tapCalls.every(w => w === 0));
  f.co.setCoLeadBeat("phone-typing");
  f.frame();
  assert.ok(f.tapCalls.some(w => w > 0), "real avatar calls real applyArmIK and tapArm.apply with forced weight");
  f.co.setCoLeadBeat("auto");
  f.advance();
  assertQuiet(f);
});

test("an active breakout eases through return to docked when script base ownership begins", async t => {
  const f = await hostFixture(t, { mixerState: { expression: "focused" } });
  assert.equal(f.co.triggerBreakout("bleed", { reason: "directed-bleed", duration: 3 }), "bleed");
  const before = structuredClone(f.advance(12));
  assert.ok(before.breakout.env > 0.5);
  f.setState({ base: { clip: "laptop_steady" } });
  const first = f.frame();
  assert.equal(first.breakout.phase, "return");
  assert.ok(first.breakout.env > 0 && first.breakout.env < before.breakout.env,
    "first owned frame preserves a nonzero, shrinking breakout envelope");
  const final = f.advance(60);
  assert.equal(final.breakout.mode, "docked");
  assert.equal(final.breakout.env, 0);
  assertQuiet(f);
});

test("command admits a resolvable directed clip breakout synchronously and resumes choreography", async t => {
  const f = await hostFixture(t);
  f.advance();
  assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), true);
  assert.equal(f.signals.command({ sessionId: "*", gesture: "wave", breakout: "bleed", ttl_ms: 15000 }), true);
  assert.equal(f.S.runner.directedBeat(f.S.now).gesture, "wave");
  assert.equal(f.co.getCoLeadState().breakoutMode, "bleed", "same command call, before any avatar step");
  assert.equal(f.co.getCoLeadState().breakoutReason, "directed-bleed");
  assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), false);
  f.advance(20, {}, "focused");
  assert.ok(f.state.workingWeight > 0.9, "activity resumes while directed clip plays");
  assert.equal(f.co.triggerGesture("phone_typing"), true);
  f.frame();
  assert.ok(f.state.phoneTypingWeight > 0);
});

test("command keeps script ownership and refuses breakouts for clip-less directed beats", async t => {
  const f = await hostFixture(t);
  f.advance();
  for (const fields of [{ expression: "happy" }, { quip: "hello" }]) {
    assert.equal(f.signals.command({ sessionId: "*", ...fields, breakout: "bleed" }), true);
    assert.ok(f.S.runner.directedBeat(f.S.now), "command installed the directed beat before admission");
    assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), true);
    assert.equal(f.co.getCoLeadState().breakoutMode, "docked");
    f.frame();
    assertQuiet(f);
  }
});

test("omitting base retains legacy activity but update rail alerts require declarations", async t => {
  const f = await hostFixture(t, { mixerState: { expression: "focused" } });
  assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), false);
  f.advance(20, {}, "focused");
  assert.ok(f.state.workingWeight > 0.9);
  f.co.setPhoneState({ state: "phone_active", posture: "phone" });
  f.advance(20);
  assert.equal(f.co.getCoLeadState().phoneMode, "typing");
  assert.ok(f.state.phoneTypingWeight > 0.9);
  // Return to the desk before testing the inactive-session browse driver.
  f.co.setPhoneState({ state: "laptop_ambient" });
  f.advance(40);
  f.frame({ sessionInactive: true });
  assert.equal(f.co.getCoLeadState().phoneMode, "browse");
  f.frame({ sessionInactive: false });
  f.advance(40);
  for (const kind of ["ask.open", "session.error"]) {
    f.co.abortBreakout("fixture-reset");
    const prior = f.deskLocks.length;
    f.signals.fire(kind);
    assert.notEqual(f.co.getCoLeadState().breakoutReason, "rail-alert");
    f.setState({ breakout: { mode: "bleed", target: "rail-alert", seq: prior + 1 } });
    const result = f.advance(10);
    assert.ok(result.breakout.env > 0.5, "rail-alert envelope grows");
    assert.ok(result.keyboardW < 0.1, "reason-less directed lean suppresses legacy keyboardW, not the target-keyed lock");
    assert.ok(f.deskLocks.slice(prior).some(w => w > 0), "real avatar engages rail-alert desk lock");
  }
});

test("doze timer is gated only by script base ownership, including explicit base:null", async t => {
  const f = await hostFixture(t);
  for (const base of [{ clip: "laptop_steady" }, null]) {
    f.setState({ base });
    for (const idleMs of [46000, 61000]) {
      f.S.now = f.S.lastBusy + idleMs;
      assert.equal(f.signals.computeDozing(null, false, false, null), false);
      assert.equal(f.signals.computeDozing(null, false, true, null), false);
    }
  }
  f.setState({ expression: "focused" });
  assert.equal(f.C.stateMachine.scriptOwnsBase(f.S), false);
  assert.equal(f.signals.computeDozing(null, false, false, null), true);
  f.setState({ base: { clip: "laptop_steady" } });
  f.C.stateMachine.detach();
  assert.equal(f.signals.computeDozing(null, false, false, null), true, "outside update keeps passive doze");
});

test("unchanged script frames skip mixer.setState; stop(true) and resume restore the base once", async t => {
  const engine = await import(moduleUrl("companion-clip-v2"));
  const { C, context } = loadCompanion({ fetch: async url => response(200, clipJson(path.basename(url, ".clip2.json"))) });
  for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), context);
  const states = [], stops = [];
  C.loadClipEngine = async () => ({ ...engine, createLayeredClipMixer(...args) {
    const mixer = engine.createLayeredClipMixer(...args);
    return { ...mixer, setState(...values) { states.push(values); return mixer.setState(...values); },
      stop(...values) { stops.push(values); return mixer.stop(...values); } };
  } });
  const rt = C.clipV2.createRuntime({});
  t.after(() => rt.dispose());
  const desired = { base: { clip: "std:motion/wave" } };
  rt.setMixerState(desired);
  await rt.warm();
  await flush();
  rt.sync("", "", undefined, 1, false);
  rt.frame(0.2, inputs);
  assert.equal(rt.getState().key, "wave");
  assert.equal(states.length, 1);
  for (let i = 0; i < 60; i++) {
    rt.sync("", "", undefined, 1, false);
    rt.suspend(false); // The real avatar calls this even on clean frames.
    rt.frame(0.016, inputs);
  }
  assert.equal(states.length, 1, "clean script frames never push redundant state");
  rt.stop(true);
  assert.equal(stops.length, 1);
  assert.equal(rt.getState(), null);
  rt.sync("", "", undefined, 1, false);
  rt.frame(0.2, inputs);
  assert.equal(rt.getState().key, "wave");
  assert.equal(states.length, 2, "stop dirties unchanged script state");
  rt.suspend(true, "fixture.vrma");
  rt.suspend(false);
  rt.sync("", "", undefined, 1, false);
  assert.equal(states.length, 3, "a real suspension transition dirties script state once");
  rt.sync("", "", undefined, 1, false);
  rt.suspend(false);
  assert.equal(states.length, 3);
});

test("legacy adapter retains looping and finishing one-shot bases while an uncached replacement loads", async t => {
  const engine = await import(moduleUrl("companion-clip-v2"));
  for (const mode of [
    { name: "looping", wave: { dur: 2, loop: true, fade: [0.1, 0.1] }, scriptBase: false },
    { name: "one-shot legacy", wave: { dur: 0.2, loop: false, fade: [0, 0.1] }, scriptBase: false },
    { name: "one-shot script under directed clip", wave: { dur: 0.2, loop: false, fade: [0, 0] }, scriptBase: true },
  ]) {
    let finishDownload;
    const download = new Promise(resolve => { finishDownload = resolve; });
    let requested;
    const requestStarted = new Promise(resolve => { requested = resolve; });
    const { C, context } = loadCompanion({ fetch: async url => {
      if (url.endsWith("coffee.clip2.json")) { requested(); return download; }
      return response(200, clipJson("wave", mode.wave));
    } });
    for (const name of ["vrm-clip", "clip-v2"]) vm.runInContext(source(name), context);
    const states = [], stops = [];
    C.loadClipEngine = async () => ({ ...engine, createLayeredClipMixer(...args) {
      const mixer = engine.createLayeredClipMixer(...args);
      return { ...mixer, setState(...values) { states.push(values); return mixer.setState(...values); },
        stop(...values) { stops.push(values); return mixer.stop(...values); } };
    } });
    const rt = C.clipV2.createRuntime({});
    t.after(() => { finishDownload(response(200, clipJson("coffee"))); rt.dispose(); });
    await rt.warm();
    if (mode.scriptBase) {
      rt.setMixerState({ base: { clip: "wave" } });
      await flush();
      rt.sync("", "", undefined, 1, false);
      rt.frame(0.1, inputs);
    } else {
      rt.sync("wave", "", undefined, 1, false);
      await flush();
      rt.sync("wave", "", undefined, 1, false);
      rt.frame(0.1, inputs);
    }
    assert.equal(rt.getState().key, "wave", mode.name);
    const before = states.length, clock = rt.getState().time;
    const syncPending = () => mode.scriptBase
      ? rt.sync("coffee", "", undefined, 2, false, { directedBeat: { gesture: "coffee" } })
      : rt.sync("coffee", "", undefined, 2, false);
    syncPending();
    await requestStarted;
    // Advance 0.5s total: well past a 0.2s one-shot duration and 0.1s exit fade.
    for (let i = 0; i < 10; i++) {
      syncPending();
      const sources = rt.frame(0.05, inputs);
      assert.equal(sources.length, 1, `${mode.name} frame ${i}: nonempty base source`);
      assert.ok(sources[0].weight > 0.99, `${mode.name} frame ${i}: nonzero retained weight`);
      assert.equal(rt.getState().key, "wave", `${mode.name} frame ${i}: retained key`);
      assert.ok(rt.getState().layers[0].weight > 0.99, `${mode.name} frame ${i}: retained state weight`);
    }
    assert.ok(rt.getState().time > clock, `${mode.name}: retained base keeps advancing`);
    assert.equal(states.length, before + 1, `${mode.name}: pending target pushed once without per-frame spam`);
    assert.ok(states.slice(before).every(([state]) => state?.base?.clip === "std:motion/coffee"),
      `${mode.name}: never pushes base:null while downloading`);
    assert.equal(stops.length, 0, `${mode.name}: no mixer.stop(true) while loading`);
    finishDownload(response(200, clipJson("coffee")));
    await flush();
    syncPending();
    const after = rt.frame(0.05, inputs);
    assert.ok(after.length >= 1 && after.every(s => s.weight > 0), `${mode.name}: nonzero transition frame`);
    assert.equal(rt.getState().key, "coffee", `${mode.name}: replacement activates after download`);
    assert.equal(states.length, before + 2, `${mode.name}: one final push on activation`);
  }
});

test("ghost-phone gate clears grip and returns a released clip/palm phone to real props desk rest", async t => {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets/companion-vrm-runtime.mjs")).href);
  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(26, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.38, 1.85);
  camera.lookAt(0, 1.3, 0);
  camera.updateMatrixWorld(true);
  const f = await hostFixture(t, { propsOptions: { THREE, scene, camera } });
  f.co.layoutProp({ headY: 1.45, chestY: 1.18, bustSpan: 0.27, targetY: 1.38, headZ: 0, centerX: 0, cameraZ: 1.85 }, camera);
  f.co.setCalibration({ props: { smartphone: { offset: [0.03, 0.04, -0.02] } } });
  f.advance();
  const phone = scene.getObjectByName("ws-colead-phone");
  assert.ok(phone, "real props builds a phone object");
  // The transformed desk pose includes the calibration offset already.
  const rest = phone.position.clone();
  const cal = f.props.getPropCalibration().smartphone;
  const livePhonePose = rest.clone().sub(new THREE.Vector3(...cal.offset));
  let probes = 0;
  const palmProbe = () => { probes++; return { x: 8, y: 9, z: 10 }; };
  for (const prior of ["released-clip", "palm"]) {
    phone.userData.wsClipOwned = false;
    phone.position.set(8, 9, 10);
    const grip = f.props.getMetrics().palmGrip;
    grip.mode = prior === "palm" ? "palm" : "anchor";
    grip.weight = 1;
    f.co.syncPhoneToHand(palmProbe);
    assert.equal(grip.weight, 0);
    assert.equal(grip.mode, "none");
    assert.equal(probes, 0, "palm probe never runs under script base ownership");
    const expected = livePhonePose.clone().add(new THREE.Vector3(...cal.offset));
    assert.ok(phone.position.distanceTo(expected) < 1e-9, `${prior}: phone returns to calibrated desk pose`);
    assert.equal(f.co.getCoLeadState().palmGrip.weight, 0);
  }
});

test("update host queues mail received beside unread and exposes notification policy", async t => {
  const f = await hostFixture(t);
  assert.equal(f.loadedCtx.notifications.autoCues, false);
  assert.deepEqual(Array.from(f.loadedCtx.notifications.disabled), ["mail_new"]);
  f.signals.fire("mail.recv");
  assert.ok(f.queued.some(ev => ev.kind === "messenger:unread"));
  assert.ok(f.queued.some(ev => ev.kind === "mail:received" && Object.keys(ev.payload).length === 0));
});

test("face authority ignores posture and clip-less direction on update and legacy paths", async t => {
  const f = await hostFixture(t);
  const { ctrl, values } = faceController(f.C);
  ctrl.setBlinkPulse(0.6);
  for (const expression of ["happy", undefined]) {
    f.setState({ base: null, ...(expression ? { expression } : {}) });
    for (const activity of ["idle", "replying", "tool", "error", "thinking", "doze"]) {
      f.S.posture.activity = activity;
      f.S.dozing = activity === "doze";
      const passive = f.C.timing().passive[activity];
      assert.equal(passive.expression, undefined);
      assert.equal(passive.fx, undefined);
      const resolved = f.C.stateMachine.composeBeat(f.S, passive, null);
      assert.equal(resolved.expression, expression ?? "idle");
      ctrl.setState(resolved.expression);
      ctrl.update(1);
      assert.equal(values.get("blink"), 0.6, activity);
      assert.equal(f.C.stateMachine.composeBeat(f.S, passive, null), resolved);
      for (const clip of [false, true]) {
        const beat = { ...passive, expression: "cry", ...(clip ? { gesture: "wave" } : {}) };
        const playing = { entry: { priority: 62 }, beat };
        const result = f.C.stateMachine.composeBeat(f.S, beat, playing);
        assert.equal(result.expression, clip ? "cry" : expression ?? "idle");
        assert.equal(f.C.stateMachine.composeBeat(f.S, beat, playing), result);
      }
    }
  }
  f.C.stateMachine.detach();
  const beat = { pose: "stand", expression: "cry" };
  const playing = { entry: { priority: 62 }, beat };
  assert.equal(f.C.stateMachine.composeBeat(f.S, beat, playing).expression, "idle");
  const clipped = { ...beat, gesture: "wave" };
  assert.equal(f.C.stateMachine.composeBeat(f.S, clipped, { ...playing, beat: clipped }).expression, "cry");
});

test("stand head pitch, gaze follow and sway do not depend on expression names", async () => {
  const { C, context } = loadCompanion();
  const { runtime } = makeFakeVrmRuntime();
  async function pose(expression) {
    const loaded = await new runtime.GLTFLoader().parseAsync();
    const state = { vrm: loaded.userData.vrm, runtime, elapsed: 1, gaze: { x: 0, y: 0 },
      rawPose: "stand", activeExpression: expression, exprCtrl: { setClipTargets() {} } };
    state.breakout = C.vrmActuators.createBreakoutActuator();
    const avatar = C.vrmAvatar.create({ state, readDocRid: () => "" });
    avatar.updatePoseAndLook(0.05, { x: 0.4, y: 0.3 }, null, {});
    return loaded.userData.vrm.humanoid.getNormalizedBoneNode("head").quaternion;
  }
  const baseline = await pose("idle");
  for (const expression of ["idle_doze", "cry", "half_lid", "oo", "focused"]) {
    assert.deepEqual(await pose(expression), baseline, expression);
  }
});

function faceController(C) {
  const values = new Map();
  const ctrl = new C.VrmExpressionController();
  ctrl.attach({ expressionManager: {
    expressions: ["neutral", "blink", "angry", "relaxed", "sad", "happy", "blinkLeft"].map(expressionName => ({ expressionName })),
    setValue: (name, value) => values.set(name, value)
  } });
  return { ctrl, values };
}

test("reflex resolution is clip, MixerState, then on independently for each eye reflex", () => {
  const { C } = loadCompanion();
  const { ctrl } = faceController(C);
  for (const channel of ["blink", "saccade"]) {
    for (const clip of [undefined, "auto", "on", "off"]) {
      for (const state of [undefined, "auto", "on", "off"]) {
        ctrl.setClipReflexes(clip ? new Map([[channel, clip]]) : null);
        ctrl.setMixerReflex(state ? { [channel]: state } : undefined);
        const expected = clip === "on" || clip === "off" ? clip : state === "off" ? "off" : "on";
        assert.equal(ctrl.resolvedReflex(channel), expected, `${channel}: clip=${clip}, state=${state}`);
      }
    }
  }
});

test("preset lids survive blink off and a clip blink replaces both lid and pulse", () => {
  const { C } = loadCompanion();
  for (const [name, lid] of [["idle", 0], ["idle_doze", 1], ["half_lid", 0.5], ["focused", 0.15], ["cry", 0.22]]) {
    const { ctrl, values } = faceController(C);
    ctrl.setState(name);
    ctrl.setMixerReflex({ blink: "off" });
    ctrl.setBlinkPulse(0.9);
    ctrl.update(1);
    assert.equal(values.get("blink"), lid, name);
    if (name === "focused") assert.equal(values.get("angry"), 0.1);
    ctrl.setMixerReflex({ blink: "on" });
    ctrl.update(1);
    assert.equal(values.get("blink"), Math.max(lid, 0.9));
    for (const blink of [0, 0.3, 1]) {
      ctrl.setClipTargets({ blink });
      ctrl.update(1);
      assert.equal(values.get("blink"), blink, `${name}: authored ${blink}`);
    }
  }
});

test("an additive overlay's resolved reflex reaches the host controller", async () => {
  const engine = await import(moduleUrl("companion-clip-v2"));
  const { C } = loadCompanion();
  const { ctrl, values } = faceController(C);
  const doc = { schema: "ws-companion-clip/v2", key: "eye_gate", blend: "add", dur: 1,
    steps: [["reflex", "blink", "off"], ["reflex", "saccade", "on"]] };
  const checked = engine.validateClipV2(JSON.stringify(doc), doc.key);
  const program = engine.compileClosure({ root: doc.key, clips: new Map([[doc.key, { source: "v2", ...checked }]]) });
  const playback = engine.createPlayback(program);
  const mixer = engine.createMixer({ anchor: inputs.anchor, base: () => ({ bones: new Map() }), pose() {},
    expressions(amounts, reflexes) {
      ctrl.setClipTargets(Object.fromEntries(amounts));
      ctrl.setClipReflexes(reflexes);
    } });
  ctrl.setMixerReflex({ blink: "on", saccade: "off" });
  ctrl.setBlinkPulse(1);
  mixer.frame(playback.eval(0.2, inputs).sources, { total: 0.2, dt: 0.1 });
  assert.equal(ctrl.resolvedReflex("blink"), "off");
  assert.equal(ctrl.resolvedReflex("saccade"), "on");
  ctrl.update(1);
  assert.equal(values.get("blink"), 0);
});

test("speech blink uses the resolved gate and retains its target checks", () => {
  const { C } = loadCompanion();
  const { ctrl } = faceController(C);
  const targets = new Map();
  const keys = { blinkLeft: "blinkLeft", blinkRight: "blinkRight", happy: "happy", sad: "sad" };
  for (const state of ["idle", "idle_doze", "half_lid", "cry", "oo", "focused", "wink", "merong", "startled", "annoyed"]) {
    for (const mode of ["on", "off"]) {
      ctrl.setMixerReflex({ blink: mode });
      assert.equal(C.vrmSpeech.isSpeechBlinkAllowed(state, null, ctrl.resolvedReflex("blink") !== "off", targets, keys), mode !== "off");
    }
  }
  for (const [key, limit] of [["blinkLeft", 0.051], ["blinkRight", 0.051], ["happy", 0.55], ["sad", 0.55]]) {
    targets.set(key, limit);
    assert.equal(C.vrmSpeech.isSpeechBlinkAllowed("idle", null, true, targets, keys), false, key);
    targets.clear();
  }
});

test("one avatar actuator steps once per frame across clip and procedural paths", async () => {
  const { C } = loadCompanion();
  const { runtime } = makeFakeVrmRuntime();
  const loaded = await new runtime.GLTFLoader().parseAsync();
  const { ctrl } = faceController(C);
  const factory = C.vrmActuators.createEyeActuator;
  let instances = 0, steps = 0, actuator;
  C.vrmActuators.createEyeActuator = () => {
    instances++;
    actuator = factory();
    const step = actuator.step;
    actuator.step = (...args) => { steps++; return step(...args); };
    return actuator;
  };
  const lookTarget = { position: { set(x, y, z) { Object.assign(this, { x, y, z }); } } };
  const state = { vrm: loaded.userData.vrm, runtime, elapsed: 0, gaze: { x: 0, y: 0 },
    rawPose: "stand", exprCtrl: ctrl, lookTarget };
  state.vrm.lookAt = {};
  state.breakout = C.vrmActuators.createBreakoutActuator();
  const avatar = C.vrmAvatar.create({ state, readDocRid: () => "" });
  for (let i = 0; i < 80; i++) {
    avatar.updatePoseAndLook(0.016, { x: 0.2, y: 0.1 });
    avatar.stepEyeReflexes(0.016);
    avatar.applyEyeTarget(0.016);
  }
  const frozenYaw = actuator.state.saccadeYaw, frozenPitch = actuator.state.saccadePitch;
  assert.notEqual(frozenYaw, 0);
  ctrl.setMixerReflex({ blink: "off", saccade: "off" });
  C.createClipRig = () => {};
  state.clipRt = { sync() {}, step() {}, suspend() {}, mixerEngine: () => ({}) };
  const priorX = lookTarget.position.x;
  for (let i = 0; i < 80; i++) {
    avatar.updatePoseAndLook(0.016, { x: -0.5, y: -0.2 });
    assert.ok(state.clipBase);
    avatar.stepEyeReflexes(0.016);
    avatar.stepEyeReflexes(0.016); // A clip-error fallback cannot double-step the actuator.
    avatar.applyEyeTarget(0.016);
    assert.equal(actuator.state.saccadeYaw, frozenYaw);
    assert.equal(actuator.state.saccadePitch, frozenPitch);
    assert.equal(actuator.state.blink, 0);
  }
  assert.equal(instances, 1);
  assert.equal(steps, 160);
  assert.notEqual(lookTarget.position.x, priorX, "the target still follows gaze while micro-saccades freeze");
});


test("knock history resets on model replacement, including partially filled windows", async t => {
  const f = await hostFixture(t);
  const knock = () => {
    f.signals.knockBody(80, 16);
    return JSON.parse(f.requests.at(-1).opts.body);
  };
  assert.deepEqual([knock().count, knock().count, knock().count], [1, 2, 3]);
  f.S.model = { id: "pack-b" };
  assert.deepEqual(knock(), { kind: "knock_startle", count: 1 });
  assert.equal(knock().count, 2);
  f.S.model = { id: "pack-c" };
  assert.deepEqual(knock(), { kind: "knock_startle", count: 1 });
});
