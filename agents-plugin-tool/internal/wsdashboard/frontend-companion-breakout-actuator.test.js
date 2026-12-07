const assert = require("node:assert/strict");
const test = require("node:test");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");

function actuator() {
  const { C } = loadCompanion();
  return C.vrmActuators.createBreakoutActuator();
}
const edge = (seq, mode = "bleed") => ({ mode, target: "rail-alert", reason: "rail-alert", durationMs: 2600, seq });

test("declarations dedupe seq, consume blocked edges, abort docked and reset authority", () => {
  const a = actuator();
  assert.equal(a.consume(edge(1)), true);
  a.step(.2);
  assert.ok(a.frame.env > 0);
  const progress = a.frame.progress;
  assert.equal(a.consume(edge(1)), false);
  assert.equal(a.consume(edge(0)), false);
  assert.equal(a.frame.progress, progress);
  assert.equal(a.getState().starts, 1);
  assert.equal(a.consume(edge(2, "docked"), false), true);
  a.step(.016);
  assert.equal(a.active, false);
  assert.equal(a.frame.poseDelta, null);
  assert.equal(a.consume(edge(3), false), false);
  assert.equal(a.consume(edge(3), true), false, "hidden edge never replays");
  assert.equal(a.active, false);
  a.resetBreakoutDedupe();
  assert.equal(a.consume(edge(1)), true, "new authority may restart seq");
  assert.equal(a.target, "rail-alert");
  assert.equal(a.getState().starts, 2);
});

test("desk lock admits only desk IK or unowned arms and yields to full/non-desk ownership", () => {
  const a = actuator(), owned = { left: true, right: true };
  const check = (full, desk, left, right) => {
    const arms = a.deskLockArms({ full }, desk, owned);
    assert.equal(arms.hand_l, left); assert.equal(arms.hand_r, right);
    assert.equal(a.allowLockArm("hand_l"), left); assert.equal(a.allowLockArm("hand_r"), right);
  };
  check(false, { hand_l: true, hand_r: true }, true, true);
  check(true, { hand_l: true, hand_r: true }, false, false);
  check(false, { hand_l: false, hand_r: true }, false, true);
  check(false, {}, false, false);
  assert.equal(a.deskLockArms({}, {}, { left: false, right: true }).hand_l, true);
});

test("post-mixer additive lean runs once per frame through the avatar hook", async () => {
  const { C } = loadCompanion();
  const { runtime } = makeFakeVrmRuntime();
  const vrm = (await new runtime.GLTFLoader().parseAsync()).userData.vrm;
  const a = C.vrmActuators.createBreakoutActuator();
  let steps = 0, applications = 0;
  const step = a.step, apply = a.applyPose;
  a.step = (...args) => { steps++; return step(...args); };
  a.applyPose = (...args) => { applications++; return apply(...args); };
  C.createClipRig = () => {};
  const S = { vrm, runtime, breakout: a, elapsed: 0, gaze: { x: 0, y: 0 }, rawPose: "stand",
    exprCtrl: { setClipTargets() {} }, clipRt: { sync() {}, step() {}, suspend() {}, hasDirectedClip: () => false, mixerEngine: () => ({}) } };
  const avatar = C.vrmAvatar.create({ state: S });
  a.consume(edge(1));
  for (let i = 0; i < 3; i++) {
    avatar.updatePoseAndLook(.05, { x: 0, y: 0 });
    assert.equal(applications, i, "no lean before clip sample");
    const spine = vrm.humanoid.getNormalizedBoneNode("spine").quaternion;
    // The mixer writes its pose immediately before the presentation hook.
    spine.set(0, 0, 0, 1);
    S.clipBase.afterPose({ full: true });
    const d = a.frame.poseDelta.spine;
    assert.ok(Math.abs(spine.y - Math.sin(d[1] / 2) * Math.cos(d[2] / 2)) < 1e-12);
    assert.ok(Math.abs(spine.z - Math.cos(d[1] / 2) * Math.sin(d[2] / 2)) < 1e-12);
    assert.notEqual(spine.y, 0, "mixer sample cannot overwrite the later lean");
  }
  assert.equal(steps, 3); assert.equal(applications, 3);
});

test("declared roam reaches controller, viewport expansion and dynamic root projection without coLead", async () => {
  const doc = { hidden: false, addEventListener() {}, createElement: tag => makeFakeElement(tag, doc) };
  const { C } = loadCompanion({ document: doc,
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    fetch: async () => ({ ok: true, arrayBuffer: async () => new ArrayBuffer(8) }) });
  const { runtime } = makeFakeVrmRuntime();
  C.vrmRuntimeLoader = async () => runtime;
  C.createVrmCoLead = undefined;
  let projected = 0;
  const project = C.vrmOverlayMath.projectRootsToViewportRect;
  C.vrmOverlayMath.projectRootsToViewportRect = (...args) => { projected++; assert.ok(args[0].length > 0); return project(...args); };
  const rig = C.makeVrmRig({ id: "roam", rev: "1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, animations: {} });
  try {
    await rig.mount(doc.createElement("div"), { width: 280, height: 240, dpr: 1,
      viewport: { width: 1680, height: 960, dpr: 1 }, anchorRect: { left: 0, top: 694, width: 280, height: 240 } });
    rig.setMixerState({ breakout: edge(1, "roam") });
    const view = rig.view("stand", null, "idle", []);
    for (let i = 1; i <= 10; i++) view.render(i * .05, { x: 0, y: 0 }, null, {});
    assert.equal(rig.getCoLeadState(), null);
    assert.equal(rig.getRenderMode(), "roam");
    assert.ok(projected > 0, "roam keeps the dynamic scissor foundation reachable");
    rig.setMixerState({ breakout: edge(2, "docked") });
    assert.equal(rig.getRenderMode(), "docked");
  } finally { rig.dispose(); }
});

test("knock classifier preserves sleep precedence, counts and strict window boundary", () => {
  const classify = loadCompanion().C.vrmActuators.classifyKnock;
  for (const [history, nowMs, asleep, kind, count, remaining] of [
    [[0, 1], 2, true, "wakeup_jolt", 1, []],
    [[0, 1], 2, false, "annoyed_tap", 3, []],
    [[0], 4000, false, "knock_startle", 2, [0, 4000]],
    [[0], 4001, false, "knock_startle", 1, [4001]],
    [[], 10, false, "knock_startle", 1, [10]],
  ]) {
    const taps = [...history];
    assert.deepEqual(JSON.parse(JSON.stringify(classify({ nowMs, taps, asleep }))), { kind, count });
    assert.deepEqual(taps, remaining);
  }
});
